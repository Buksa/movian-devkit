package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLSPTransientAnalyzerRetries(t *testing.T) {
	_, root, _, p := testLSPEnvironment(t, `
if test ! -e "$LSP_FIX_ROOT/timed-out-before"; then
    touch "$LSP_FIX_ROOT/timed-out-before"
    exec sleep 10
fi
printf '{"ok":true}'
`)
	uri := lspURI(filepath.Join(root, "script.js"))
	p.open(uri, 7, "var works = true;")
	p.diag(uri, "timed out", 4*time.Second)
	raw := p.diag(uri, `"diagnostics":[]`, 4*time.Second)
	if !strings.Contains(raw, `"version":7`) {
		t.Fatalf("successful retry did not clear the same opened version: %s", raw)
	}
	p.finish()
}

func TestLSPInputCacheAcrossPolls(t *testing.T) {
	root := t.TempDir()
	an := lspTestFile(t, filepath.Join(root, "analyzer"), "analyzer v1", 0700)
	md := lspTestFile(t, filepath.Join(root, "metadata.json"), `{"glw":{"widgets":[{"name":"one","registered":true}]}}`, 0600)
	cfg := lspAnalysisConfig{analyzer: an, metadata: md}
	cache := new(lspInputCache)

	old, _, err := cache.shared(cfg)
	if err != nil || cache.digestReads != 2 || cache.metadataLoads != 1 {
		t.Fatalf("expected two file reads and one parse, got %d and %d (%v)", cache.digestReads, cache.metadataLoads, err)
	}
	for i := 0; i < 10; i++ {
		next, _, err := cache.shared(cfg)
		if err != nil || next != old || cache.digestReads != 2 || cache.metadataLoads != 1 {
			t.Fatalf("idle poll %d reread or redecoded data: %d/%d (%v)", i, cache.digestReads, cache.metadataLoads, err)
		}
	}

	// Keep size and mtime the same; replacement must be detected by file identity.
	replace := func(path, text string) {
		t.Helper()
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		tmp := lspTestFile(t, path+".replacement", text, fi.Mode().Perm())
		if err := os.Chtimes(tmp, fi.ModTime(), fi.ModTime()); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, path); err != nil {
			t.Fatal(err)
		}
	}
	replace(an, "analyzer v2")
	next, _, err := cache.shared(cfg)
	if err != nil || next.analyzer == old.analyzer || cache.digestReads != 3 || cache.metadataLoads != 1 {
		t.Fatalf("binary replacement should hash once, keeping parsed metadata: reads=%d loads=%d (%v)", cache.digestReads, cache.metadataLoads, err)
	}
	replace(md, `{"glw":{"widgets":[{"name":"one","registered":true}]}}`)
	same, _, err := cache.shared(cfg)
	if err != nil || same != next || cache.digestReads != 4 || cache.metadataLoads != 1 {
		t.Fatalf("same metadata bytes should not reparse on replacement: reads=%d loads=%d (%v)", cache.digestReads, cache.metadataLoads, err)
	}
	replace(md, `{"glw":{"widgets":[{"name":"two","registered":true}]}}`)
	latest, meta, err := cache.shared(cfg)
	if err != nil || latest.metadata == old.metadata || cache.digestReads != 5 || cache.metadataLoads != 2 ||
		len(meta.GLW.Widgets) != 1 || meta.GLW.Widgets[0].Name != "two" {
		t.Fatalf("metadata replacement should reread and reparse once: reads=%d loads=%d (%v)", cache.digestReads, cache.metadataLoads, err)
	}
}

func TestLSPNoStalePublishWithUncancelledAnalyzer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	for _, reopen := range []bool{false, true} {
		t.Run(fmt.Sprint("reopen=", reopen), func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("LSP_STALE_ROOT", root)
			an := lspTestFile(t, filepath.Join(root, "analyzer"), `#!/bin/sh
touch "$LSP_STALE_ROOT/entered"
while test ! -e "$LSP_STALE_ROOT/release"; do sleep 0.01; done
printf '{"file":"%s","line":1,"error":"obsolete"}' "$6"
exit 1
`, 0700)
			uri := lspURI(filepath.Join(root, "file.js"))
			v := 1
			old := lspDocument{URI: uri, Text: "old", Version: &v}
			// The fake analyzer is not cancelled: both digests remain stable,
			// so only the post-lock generation/instance guard can reject it.
			owner := &lspDocAnalysis{generation: 1, cancel: func() {}}
			s := &lspServer{docs: map[string]lspDocument{uri: old}, analysis: map[string]*lspDocAnalysis{uri: owner}, inputs: new(lspInputCache), running: 1}
			pubs := make(chan lspObj, 10)
			send := func(x lspObj) error { pubs <- x; return nil }
			done := make(chan struct{})
			s.workers.Add(1)
			go func() {
				defer close(done)
				s.analyzeDocument(context.Background(), func() {}, lspAnalysisConfig{core: root, root: root, skin: root, analyzer: an}, old, owner, 1, [32]byte{}, false, send)
			}()
			waitLSPMarker(t, filepath.Join(root, "entered"))
			s.mu.Lock()
			if reopen {
				delete(s.analysis, uri)
			}
			newVersion := 2
			s.docs[uri] = lspDocument{URI: uri, Text: "new", Version: &newVersion}
			s.enqueueAnalysis(uri)
			s.mu.Unlock()
			lspTestFile(t, filepath.Join(root, "release"), "", 0600)
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("analyzer did not return")
			}
			if len(pubs) != 0 {
				t.Fatalf("stale result escaped: %#v", <-pubs)
			}
		})
	}
}

func TestLSPUncacheableAnalysisBacksOff(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	root := t.TempDir()
	t.Setenv("LSP_BUDGET_ROOT", root)
	an := lspTestFile(t, filepath.Join(root, "analyzer"), `#!/bin/sh
if test "$1" = --tokens; then printf '{"tokens":[]}'; exit 0; fi
echo check >> "$LSP_BUDGET_ROOT/calls"
printf '{"file":"%s","line":1,"error":"same error"}' "$6"
exit 1
`, 0700)
	for i := 0; i < 35; i++ {
		lspTestFile(t, filepath.Join(root, fmt.Sprintf("inc%d.view", i)), fmt.Sprintf("#include %q", fmt.Sprintf("inc%d.view", i+1)), 0600)
	}
	cfg := lspAnalysisConfig{core: root, root: root, skin: root, analyzer: an}
	d := lspDocument{URI: lspURI(filepath.Join(root, "root.view")), Text: "#include \"inc0.view\""}
	owner := &lspDocAnalysis{generation: 1}
	s := &lspServer{docs: map[string]lspDocument{d.URI: d}, analysis: map[string]*lspDocAnalysis{d.URI: owner}, inputs: new(lspInputCache)}
	pubs := 0
	send := func(x lspObj) error { pubs++; return nil }
	for i := 1; i <= 2; i++ {
		s.running++
		s.workers.Add(1)
		s.analyzeDocument(context.Background(), func() {}, cfg, d, owner, 1, owner.digest, owner.cached, send)
		if owner.cached || owner.backoff != time.Duration(i)*lspDependencyPoll || pubs != 1 {
			t.Fatalf("attempt %d: cache=%t backoff=%s publications=%d", i, owner.cached, owner.backoff, pubs)
		}
	}
}

func TestLSPPendingOwnerKeepsSharedDiagnostic(t *testing.T) {
	uri := "file:///workspace/shared.view"
	one, two := "file:///workspace/one.view", "file:///workspace/two.view"
	claim := map[string][]lspObj{uri: {{"message": "Shared diagnostic"}}}
	s := &lspServer{
		docs: map[string]lspDocument{one: {URI: one}, two: {URI: two}},
		analysis: map[string]*lspDocAnalysis{
			one: {generation: 1, published: 1, claims: claim},
			two: {generation: 2, published: 1, claims: claim},
		},
	}
	found := false
	s.closeAnalysis(one, func(x lspObj) error {
		payload := x["params"].(lspObj)
		if payload["uri"] == uri {
			found = true
			if len(payload["diagnostics"].([]lspObj)) != 1 {
				t.Fatalf("closing one owner cleared pending owner's shared claim: %+v", payload)
			}
		}
		return nil
	})
	if !found {
		t.Fatal("shared URI not considered after closing owner")
	}
}

func TestLSPSkipsUnsupportedBuffers(t *testing.T) {
	_, root, _, p := testLSPEnvironment(t, `
printf '%s\n' "$1" >> "$LSP_FIX_ROOT/modes"
printf '{"ok":true}'
`)
	unsupported := lspURI(filepath.Join(root, "notes.md"))
	supported := lspURI(filepath.Join(root, "script.js"))
	p.open(unsupported, 1, "# Not a Movian source")
	p.open(supported, 1, "var x = 1;")
	raw := p.recv(time.Second)
	if !strings.Contains(raw, supported) || strings.Contains(raw, unsupported) {
		t.Fatalf("unsupported buffers must not be analyzed or publish diagnostics: %s", raw)
	}
	p.close(unsupported)
	p.send("workspace/symbol", 42, lspObj{})
	raw = p.recv(time.Second)
	if !strings.Contains(raw, `"id":42`) || strings.Contains(raw, unsupported) {
		t.Fatalf("closing an untracked buffer generated a diagnostic: %s", raw)
	}
	modes, err := os.ReadFile(filepath.Join(root, "modes"))
	if err != nil || string(modes) != "--js\n" {
		t.Fatalf("only JS should have invoked the analyzer: %q (%v)", modes, err)
	}
	p.finish()
}
