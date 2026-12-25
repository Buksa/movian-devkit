package main

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLSPMacroSymbolsLinear(t *testing.T) {
	_, root, _, p := testLSPEnvironment(t, `
if [ "$1" = '--tokens' ]; then printf '{"tokens":[]}'; else printf '{"ok":true}'; fi
`)
	uri := lspURI(filepath.Join(root, "macros.view"))
	var source strings.Builder
	// CRLF, multiline comments/strings, escaped line breaks. Only actual
	// declarations belong in the response.
	source.WriteString("/*\r\n#define COMMENT_HIDDEN\r\n*/\r\n\"x\\\r\n#define STRING_HIDDEN\r\n\"\r\n")
	source.WriteString("// line comment\r\n")
	// Bound wire output, not the number of lexical candidates. The old
	// implementation rescanned the prefix for both real and hidden macros.
	for i := 0; i < 400; i++ {
		fmt.Fprintf(&source, "#define macro%05d\n", i)
	}
	source.WriteString("/*\n")
	for i := 0; i < 19600; i++ {
		fmt.Fprintf(&source, "#define HiddenMacro%05d\n", i)
	}
	source.WriteString("*/\n")
	p.open(uri, 1, source.String())
	// The race-instrumented dependency scan traverses the entire large
	// buffer (including comments) more than once. Its time is not part
	// of the outline/hover performance budget below.
	p.diag(uri, `"diagnostics":[]`, 40*time.Second)
	start := time.Now()
	secondSent := make(chan error, 1)
	p.send("textDocument/documentSymbol", 2, lspObj{"textDocument": lspObj{"uri": uri}})
	go func() {
		secondSent <- lspWrite(p.in, lspObj{"jsonrpc": "2.0", "id": 3, "method": "textDocument/hover", "params": lspObj{"textDocument": lspObj{"uri": uri}}})
	}()
	doc := p.until(1500*time.Millisecond, func(raw string) bool { return strings.Contains(raw, `"id":2`) })
	docElapsed := time.Since(start)
	reply := p.until(1500*time.Millisecond-docElapsed, func(raw string) bool { return strings.Contains(raw, `"id":3`) })
	if reply != `{"id":3,"jsonrpc":"2.0","result":null}` {
		t.Fatal(reply)
	}
	if err := <-secondSent; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(doc, "COMMENT_HIDDEN") || strings.Contains(doc, "STRING_HIDDEN") ||
		strings.Contains(doc, "HiddenMacro") || strings.Count(doc, `"name":"macro`) != 400 {
		t.Fatal("large symbol response lost or fabricated outline entries")
	}
	t.Logf("20k lines: framed outline %s; concurrent hover %s", docElapsed, time.Since(start))
	// A dependency poll may already be scanning the large buffer on
	// shutdown. Allow that bounded scan to finish; keep the regular
	// one-second cancellation guard for tests with small documents.
	p.finishWithin(15 * time.Second)
}

func TestLSPWorkspaceSymbolsSkipsGeneratedTrees(t *testing.T) {
	core, root := testLSPCore(t), t.TempDir()
	md := lspTestFile(t, filepath.Join(core, "meta.json"), "{}", 0600)
	for _, file := range []string{"node_modules/dep/xGenerated.view", "build-generated/xBuild.view", "views/.cache/xHidden.view", "views/xGood.view"} {
		lspTestFile(t, filepath.Join(root, filepath.FromSlash(file)), "", 0600)
	}
	p := startLSPTest(t, "lsp", "--stdio", "--core", core, "--metadata", md)
	p.init(root)
	p.open(lspURI(filepath.Join(root, "open.view")), 1, "#define xOpen")
	p.send("workspace/symbol", 2, lspObj{"query": "x"})
	raw := p.until(time.Second, func(raw string) bool { return strings.Contains(raw, `"id":2`) })
	if !strings.Contains(raw, "xGood.view") || !strings.Contains(raw, "xOpen") ||
		strings.Contains(raw, "xGenerated") || strings.Contains(raw, "xBuild") || strings.Contains(raw, "xHidden") {
		t.Fatal(raw)
	}
	p.finish()
}

func TestLSPPathCompletionCapsDirectoryScan(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("large directory fixture is only exercised on POSIX")
	}
	core, root := testLSPCore(t), t.TempDir()
	md := lspTestFile(t, filepath.Join(core, "meta.json"), "{}", 0600)
	for i := 0; i < lspPathEntryLimit+10; i++ {
		lspTestFile(t, filepath.Join(root, fmt.Sprintf("cand%04d.view", i)), "", 0600)
	}
	p := startLSPTest(t, "lsp", "--stdio", "--core", core, "--metadata", md)
	p.init(root)
	uri := lspURI(filepath.Join(root, "app.view"))
	text := "#include \"cand"
	p.open(uri, 1, text)
	p.send("textDocument/completion", 2, lspObj{"textDocument": lspObj{"uri": uri}, "position": lspPosition{Line: 0, Character: len(text)}})
	raw := p.until(1500*time.Millisecond, func(raw string) bool { return strings.Contains(raw, `"id":2`) })
	if n := strings.Count(raw, `"label":"cand`); n != lspPathEntryLimit {
		t.Fatalf("completion returned %d labels, expected %d", n, lspPathEntryLimit)
	}
	p.finish()
}

func TestLSPWorkspaceWalkDoesNotBlockAnalysis(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX analyzer fixture")
	}
	root := t.TempDir()
	analyzer := lspTestFile(t, filepath.Join(root, "analyzer"), "#!/bin/sh\nif [ \"$1\" = '--tokens' ]; then printf '{\"tokens\":[]}'; else printf '{\"ok\":true}'; fi\n", 0700)
	lspTestFile(t, filepath.Join(root, "visible.view"), "", 0600)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	s := lspServer{
		core: root, root: root, skin: root, analyzer: analyzer,
		workspaceWalk: func(path string, fn fs.WalkDirFunc) error {
			close(started)
			<-release
			return filepath.WalkDir(path, fn)
		},
	}
	p := startLSPTestServer(t, s.serve)
	p.init(root)
	uri := lspURI(filepath.Join(root, "opened.view"))
	p.open(uri, 1, "label;")
	p.send("workspace/symbol", 2, lspObj{"query": "visible"})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("workspace walk never started")
	}
	p.diag(uri, `"version":1`, 1500*time.Millisecond)
	unblock()
	raw := p.until(time.Second, func(raw string) bool { return strings.Contains(raw, `"id":2`) })
	if !strings.Contains(raw, "visible.view") {
		t.Fatal(raw)
	}
	p.finish()
}
