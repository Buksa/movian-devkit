package main

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLSPSnapshotPlacementAndReadOnlyJS(t *testing.T) {
	_, root, _, p := testLSPEnvironment(t, `
case "$1" in --tokens) printf '{"tokens":[]}'; exit;; esac
case "$(cat "$6")" in
 *relative-ro*) test "$(dirname "$6")" != "$LSP_FIX_ROOT/ro" || exit 6;;
 *relative-rw*) test "$(dirname "$6")" = "$LSP_FIX_ROOT" || exit 7;;
 *plain*) test "$(dirname "$6")" != "$LSP_FIX_ROOT" || exit 8;;
esac
printf '{"ok":true}'
`)
	for _, row := range []struct{ name, source string }{
		{"plain.view", "// plain, but no live #include \"fake.view\""},
		{"plain.js", "// plain, but no live require('./fake')"},
		{"relative.view", "#include \"fixture.view\" /* relative-rw */"},
		{"relative.js", "var x = require('./fixture'); // relative-rw"},
	} {
		uri := lspURI(filepath.Join(root, row.name))
		p.open(uri, 1, row.source)
		raw := p.diag(uri, `"version":1`, time.Second)
		if !strings.Contains(raw, `"diagnostics":[]`) {
			t.Fatalf("%s snapshot unexpectedly placed: %s", row.name, raw)
		}
		p.close(uri)
	}
	ro := filepath.Join(root, "ro")
	lspTestFile(t, filepath.Join(ro, "fixture.js"), "", 0600)
	if err := os.Chmod(ro, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0700) })
	uri := lspURI(filepath.Join(ro, "relative.js"))
	p.open(uri, 1, "var x = require('./fixture.js'); // relative-ro")
	raw := p.diag(uri, `"version":1`, time.Second)
	if !strings.Contains(raw, "does not preserve the relative require base") ||
		!strings.Contains(raw, `"severity":3`) || strings.Contains(raw, `"source":"duktape"`) {
		t.Fatalf("missing honest read-only fallback note: %s", raw)
	}
	p.finish()
}

func TestLSPSnapshotSweepAndWatchExclusion(t *testing.T) {
	core := testLSPCore(t)
	root := t.TempDir()
	staleTime := time.Now().Add(-15 * time.Minute)
	old := lspTestFile(t, filepath.Join(root, "src", ".movian-lsp-123.view"), "", 0600)
	fresh := lspTestFile(t, filepath.Join(root, ".movian-lsp-124.js"), "", 0600)
	manual := lspTestFile(t, filepath.Join(root, ".movian-lsp-not-a-generated-file.view"), "", 0600)
	other := lspTestFile(t, filepath.Join(t.TempDir(), ".movian-lsp-125.view"), "", 0600)
	ui := lspTestFile(t, filepath.Join(root, "valid.view"), "", 0600)
	for _, file := range []string{old, other, manual} {
		if err := os.Chtimes(file, staleTime, staleTime); err != nil {
			t.Fatal(err)
		}
	}
	for _, js := range []bool{false, true} {
		files, err := runtimeViewScan(root, js)
		if _, ok := files[ui]; err != nil || !ok || len(files) != 1 {
			t.Fatalf("a live LSP snapshot can trigger reload (js=%v): %v, %v", js, files, err)
		}
	}
	sym := filepath.Join(root, ".movian-lsp-126.view")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(other, sym); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("touch", "-h", "-t", staleTime.Format("200601021504.05"), sym).CombinedOutput(); err != nil {
			t.Fatalf("age snapshot symlink: %v: %s", err, out)
		}
		if info, err := os.Lstat(sym); err != nil || time.Since(info.ModTime()) < 10*time.Minute {
			t.Fatalf("fixture symlink not stale: %v %v", info, err)
		}
		if err := os.Symlink(filepath.Dir(other), filepath.Join(root, "linked-snapshot-dir")); err != nil {
			t.Fatal(err)
		}
	}
	md := lspTestFile(t, filepath.Join(core, "meta.json"), "{}", 0600)
	p := startLSPTest(t, "lsp", "--stdio", "--core", core, "--metadata", md)
	p.init(root)
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(old); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("server startup did not sweep an old generated snapshot")
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.finish()
	check := []string{fresh, manual, other, ui}
	if runtime.GOOS != "windows" {
		check = append(check, sym)
	}
	for _, path := range check {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("startup removed unrelated or recent file %s: %v", path, err)
		}
	}
}

func TestLSPUnconfinedDiagnosticDoesNotRepeatAnalyzerText(t *testing.T) {
	outside := lspTestFile(t, filepath.Join(t.TempDir(), "outside.view"), "not for the editor", 0600)
	t.Setenv("LSP_OUTSIDE", outside)
	_, root, _, p := testLSPEnvironment(t, `
if [ "$1" = '--tokens' ]; then printf '{"tokens":[]}'; exit; fi
printf '{"file":"%s","line":42,"error":"private analyzer text"}' "$LSP_OUTSIDE"
exit 1
`)
	uri := lspURI(filepath.Join(root, "main.view"))
	p.open(uri, 1, "test")
	raw := p.diag(uri, `"version":1`, time.Second)
	if strings.Contains(raw, "private analyzer text") || !strings.Contains(raw, "outside.view") ||
		!strings.Contains(raw, "unconfined") || !strings.Contains(raw, `"start":{"character":0,"line":0}`) {
		t.Fatalf("unsafe or unhelpful fallback diagnostic: %s", raw)
	}
	p.finish()
}

func TestLSPLengthUsesUnsignedDecimal(t *testing.T) {
	for _, line := range []string{"Content-Length: +2", "Content-Length:  2", "Content-Length: 2 ", " Content-Length: 2"} {
		_, err := lspRead(bufio.NewReader(strings.NewReader(line + "\r\n\r\n{}")))
		if err == nil {
			t.Fatalf("accepted malformed header %q", line)
		}
	}
	for _, line := range []string{"Content-Length: 2", "Content-Length:2"} {
		got, err := lspRead(bufio.NewReader(strings.NewReader(line + "\r\n\r\n{}")))
		if err != nil || string(got) != "{}" {
			t.Fatalf("invalid parsing of standard length %q: %s, %v", line, got, err)
		}
	}
}

func TestLSPInvocationKeepsSuccessAtDeadline(t *testing.T) {
	deadline := context.DeadlineExceeded
	exit := errors.New("failed process")
	if err := lspInvocationError(nil, deadline); err != nil {
		t.Fatalf("an analyzer that exited successfully became a timeout: %v", err)
	}
	if err := lspInvocationError(exit, deadline); !errors.Is(err, deadline) {
		t.Fatalf("failed analyzer did not preserve timeout: %v", err)
	}
	if err := lspInvocationError(exit, nil); err != exit {
		t.Fatalf("ordinary analyzer errors were reclassified: %v", err)
	}
}
