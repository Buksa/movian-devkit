package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func lspTestFile(t *testing.T, path, text string, mode os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func testLSPCore(t *testing.T) string {
	t.Helper()
	core := t.TempDir()
	lspTestFile(t, filepath.Join(core, "support", "configure.inc"), "", 0600)
	lspTestFile(t, filepath.Join(core, "src", "prop", "prop.h"), "", 0600)
	lspTestFile(t, filepath.Join(core, "glwskins", "flat", "stub.view"), "", 0600)
	return core
}

type lspTestPeer struct {
	t      *testing.T
	in     *io.PipeWriter
	out    <-chan string
	done   <-chan int
	stderr *bytes.Buffer
}

func startLSPTest(t *testing.T, args ...string) *lspTestPeer {
	t.Helper()
	return startLSPTestServer(t, func(ctx context.Context, in io.Reader, out, errs io.Writer) int {
		return run(ctx, args, in, out, errs)
	})
}

func startLSPTestServer(t *testing.T, serve func(context.Context, io.Reader, io.Writer, io.Writer) int) *lspTestPeer {
	t.Helper()
	req, input := io.Pipe()
	reply, output := io.Pipe()
	msgs := make(chan string, 128)
	done := make(chan int, 1)
	stderr := &bytes.Buffer{}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer output.Close()
		code := serve(ctx, req, output, stderr)
		done <- code
	}()
	go func() {
		defer close(msgs)
		r := bufio.NewReader(reply)
		for {
			b, e := lspRead(r)
			if e == io.EOF {
				return
			}
			if e != nil {
				msgs <- "BAD FRAME: " + e.Error()
				return
			}
			msgs <- string(b)
		}
	}()
	t.Cleanup(func() { cancel(); input.Close(); reply.Close() })
	p := &lspTestPeer{t, input, msgs, done, stderr}
	return p
}

func (p *lspTestPeer) send(method string, id int, params any) {
	p.t.Helper()
	req := lspObj{"jsonrpc": "2.0", "method": method}
	if id != 0 {
		req["id"] = id
	}
	if params != nil {
		req["params"] = params
	}
	if err := lspWrite(p.in, req); err != nil {
		p.t.Fatal(err)
	}
}

func (p *lspTestPeer) recv(timeout time.Duration) string {
	p.t.Helper()
	select {
	case raw, ok := <-p.out:
		if !ok || !json.Valid([]byte(raw)) {
			p.t.Fatalf("expected intact framed JSON, got %q", raw)
		}
		return raw
	case <-time.After(timeout):
		p.t.Fatal("timed out waiting for LSP frame")
		return ""
	}
}

func (p *lspTestPeer) until(timeout time.Duration, pred func(string) bool) string {
	p.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		raw := p.recv(time.Until(deadline))
		if pred(raw) {
			return raw
		}
	}
}

func (p *lspTestPeer) init(root string) {
	p.t.Helper()
	p.send("initialize", 1, lspObj{"rootUri": lspURI(root)})
	raw := p.recv(time.Second)
	if !strings.Contains(raw, `"change":1`) || !strings.Contains(raw, `"id":1`) {
		p.t.Fatalf("expected full sync initialize: %s", raw)
	}
}

func (p *lspTestPeer) finish() {
	p.t.Helper()
	p.finishWithin(time.Second)
}

func (p *lspTestPeer) finishWithin(exitTimeout time.Duration) {
	p.t.Helper()
	p.send("shutdown", 999, nil)
	p.until(time.Second, func(raw string) bool { return strings.Contains(raw, `"id":999`) })
	p.send("exit", 0, nil)
	select {
	case code := <-p.done:
		if code != 0 || p.stderr.Len() != 0 {
			p.t.Fatalf("server exited %d: %s", code, p.stderr)
		}
	case <-time.After(exitTimeout):
		p.t.Fatal("shutdown did not cancel analyzer")
	}
	for raw := range p.out {
		p.t.Fatalf("unexpected frame after shutdown: %s", raw)
	}
}

func (p *lspTestPeer) open(uri string, v int, text string) {
	p.send("textDocument/didOpen", 0, lspObj{"textDocument": lspObj{"uri": uri, "version": v, "text": text}})
}

func (p *lspTestPeer) edit(uri string, v int, text string) {
	p.send("textDocument/didChange", 0, lspObj{"textDocument": lspObj{"uri": uri, "version": v}, "contentChanges": []lspObj{{"text": text}}})
}

func (p *lspTestPeer) close(uri string) {
	p.send("textDocument/didClose", 0, lspObj{"textDocument": lspObj{"uri": uri}})
}

func (p *lspTestPeer) diag(uri, fragment string, timeout time.Duration) string {
	p.t.Helper()
	return p.until(timeout, func(raw string) bool {
		return strings.Contains(raw, `"textDocument/publishDiagnostics"`) && strings.Contains(raw, fmt.Sprintf("%q", uri)) && strings.Contains(raw, fragment)
	})
}

func waitLSPMarker(t *testing.T, path string) {
	t.Helper()
	until := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(until) {
			t.Fatalf("analyzer never reached %s", filepath.Base(path))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func testLSPEnvironment(t *testing.T, script string) (core, root, analyzer string, peer *lspTestPeer) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX analyzer fixture")
	}
	core, root = testLSPCore(t), t.TempDir()
	t.Setenv("LSP_FIX_ROOT", root)
	t.Setenv("LSP_FIX_CORE", core)
	lspTestFile(t, filepath.Join(core, "generated", "movian-metadata.json"), `{"glw":{"widgets":[{"name":"label","registered":true}]}}`, 0600)
	analyzer = lspTestFile(t, filepath.Join(core, "analyzer"), "#!/bin/sh\n"+script, 0700)
	peer = startLSPTest(t, "lsp", "--stdio", "--core", core, "--analyzer", analyzer)
	peer.init(root)
	return
}

func TestLSPDebounceGenerationAndFraming(t *testing.T) {
	_, root, _, p := testLSPEnvironment(t, `
test "$PWD" = "$LSP_FIX_CORE" && test "$3" = "$LSP_FIX_ROOT" &&
  test "$5" = "$LSP_FIX_CORE/glwskins/flat" && test -f "$6" || exit 5
case "$1" in
 --tokens) printf '{"tokens":[]}'; exit;;
esac
text=$(cat "$6")
case "$text" in
 wait-*)
    touch "$LSP_FIX_ROOT/$text"
    while test ! -f "$LSP_FIX_ROOT/release"; do sleep 0.02; done ;;
esac
printf '{"file":"%s","line":1,"error":"%s"}' "$6" "$text"
exit 1
`)
	uri := lspURI(filepath.Join(root, "buffer.view"))
	p.open(uri, 1, "wait-first")
	waitLSPMarker(t, filepath.Join(root, "wait-first"))
	p.send("workspace/symbol", 2, lspObj{"query": "neverfound"})
	if raw := p.recv(500 * time.Millisecond); !strings.Contains(raw, `"id":2`) {
		t.Fatalf("a slow analyzer blocked the reader or published early: %s", raw)
	}
	p.edit(uri, 2, "wait-debounced")
	time.Sleep(55 * time.Millisecond) // longer than a scheduler tick, shorter than debounce
	p.edit(uri, 3, "latest")
	for id := 3; id < 45; id++ {
		p.send("workspace/symbol", id, lspObj{"query": "neverfound"})
	}
	sawDiag, replies := false, 0
	for !sawDiag || replies != 42 {
		raw := p.recv(time.Second)
		if strings.Contains(raw, "textDocument/publishDiagnostics") {
			if !strings.Contains(raw, `"version":3`) || !strings.Contains(raw, `"message":"latest"`) || !strings.Contains(raw, `"source":"movian-glw"`) {
				t.Fatalf("stale/wrong diagnostic: %s", raw)
			}
			sawDiag = true
		} else {
			replies++
		}
	}
	if _, err := os.Stat(filepath.Join(root, "wait-debounced")); !os.IsNotExist(err) {
		t.Fatal("superseded buffer reached analyzer")
	}
	p.edit(uri, 4, "wait-close")
	waitLSPMarker(t, filepath.Join(root, "wait-close"))
	p.close(uri)
	p.open(uri, 1, "reopened")
	raw := p.recv(time.Second)
	if !strings.Contains(raw, `"diagnostics":[]`) || strings.Contains(raw, "version") {
		t.Fatalf("expected an unversioned close clear: %s", raw)
	}
	raw = p.recv(time.Second)
	if !strings.Contains(raw, `"version":1`) || !strings.Contains(raw, `"message":"reopened"`) {
		t.Fatalf("expected only the new instance's diagnostics: %s", raw)
	}
	p.edit(uri, 2, "wait-shutdown")
	waitLSPMarker(t, filepath.Join(root, "wait-shutdown"))
	p.finish()
	files, _ := filepath.Glob(filepath.Join(root, ".movian-lsp-*"))
	if len(files) != 0 {
		t.Fatalf("snapshot leak after cancel: %v", files)
	}
}

func TestLSPDependencyCacheAndSharedDiagnostics(t *testing.T) {
	core, root, analyzer, p := testLSPEnvironment(t, `
printf '%s\n' "$1" >> "$LSP_FIX_ROOT/calls"
case "$1" in --tokens) printf '{"tokens":[]}'; exit;; esac
if grep -q include "$6" && grep -q Broken "$LSP_FIX_ROOT/shared.view"; then
  printf '{"file":"shared.view","line":2,"error":"shared failure"}'
  exit 1
fi
printf '{"ok":true}'
`)
	a, b := lspURI(filepath.Join(root, "a.view")), lspURI(filepath.Join(root, "b.view"))
	dep := filepath.Join(root, "shared.view")
	uri := lspURI(dep)
	lspTestFile(t, dep, "fine\nBroken 🙂", 0600)
	buffer := "#include \"shared.view\"\nwidget("
	p.open(a, 10, buffer)
	raw := p.diag(uri, `"message":"shared failure"`, time.Second)
	if strings.Contains(raw, `"version"`) || !strings.Contains(raw, `"end":{"character":9,"line":1}`) {
		t.Fatalf("not the included file's UTF-16 range: %s", raw)
	}
	p.open(b, 20, buffer)
	p.diag(b, `"version":20`, time.Second)
	p.diag(uri, `"message":"shared failure"`, time.Second)
	p.close(a)
	p.diag(uri, `"message":"shared failure"`, time.Second)
	calls := func() int {
		data, err := os.ReadFile(filepath.Join(root, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(data), "\n")
	}
	prior := calls()
	time.Sleep(lspDependencyPoll + 100*time.Millisecond)
	if calls() != prior {
		t.Fatal("unchanged fingerprint re-ran analyzer")
	}
	lspTestFile(t, dep, "fine\nFixed! 🙂", 0600)
	p.diag(uri, `"diagnostics":[]`, 3*time.Second)
	if calls() != prior+2 {
		t.Fatalf("include edit should trigger one check/token pair: %d -> %d", prior, calls())
	}
	prior = calls()
	old, _ := os.ReadFile(analyzer)
	temp := lspTestFile(t, analyzer+".next", string(old)+"\n# replacement\n", 0700)
	if err := os.Rename(temp, analyzer); err != nil {
		t.Fatal(err)
	}
	p.diag(b, `"version":20`, 3*time.Second)
	if calls() != prior+2 {
		t.Fatal("analyzer replacement did not invalidate")
	}
	prior = calls()
	lspTestFile(t, filepath.Join(core, "generated", "movian-metadata.json"), `{"glw":{"widgets":[{"name":"newWidget","registered":true}]}}`, 0600)
	p.diag(b, `"version":20`, 3*time.Second)
	if calls() != prior+2 {
		t.Fatal("metadata replacement did not invalidate")
	}
	p.send("textDocument/completion", 50, lspObj{"textDocument": lspObj{"uri": b}, "position": lspObj{"line": 1, "character": 7}})
	raw = p.recv(time.Second)
	if !strings.Contains(raw, `"label":"newWidget"`) || strings.Contains(raw, `"label":"label"`) {
		t.Fatalf("replacement metadata not used: %s", raw)
	}
	p.finish()
}

func TestLSPAnalyzerFailuresAndReadOnlyFallback(t *testing.T) {
	_, root, analyzer, p := testLSPEnvironment(t, `
if [ "$1" = '--tokens' ]; then printf '{"tokens":[]}'; exit; fi
if grep -q timeout "$6"; then exec sleep 10; fi
if grep -q 'local.view' "$6"; then
  grep -q "#include \"$LSP_FIX_ROOT/ro/local.view\"" "$6" || exit 7
  test "$(dirname "$6")" != "$LSP_FIX_ROOT/ro" || exit 8
  printf '{"file":"%s","line":1,"error":"included"}' "$LSP_FIX_ROOT/ro/local.view"
  exit 1
fi
printf '{"ok":true}'
`)
	d := filepath.Join(root, "ro")
	dep := lspTestFile(t, filepath.Join(d, "local.view"), "🙂", 0600)
	if err := os.Chmod(d, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d, 0700) })
	p.open(lspURI(filepath.Join(d, "app.view")), 1, "#include \"local.view\"")
	raw := p.diag(lspURI(dep), `"message":"included"`, time.Second)
	if !strings.Contains(raw, `"end":{"character":2,"line":0}`) {
		t.Fatal(raw)
	}
	p.close(lspURI(filepath.Join(d, "app.view")))
	uri := lspURI(filepath.Join(root, "timeout.js"))
	p.open(uri, 1, "timeout")
	p.diag(uri, "timed out", 4*time.Second)
	if err := os.Remove(analyzer); err != nil {
		t.Fatal(err)
	}
	p.edit(uri, 2, "need analyzer")
	p.diag(uri, "movian-analyze not found", time.Second)
	p.finish()
}

func TestLSPDirectSDKCoreResolution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX analyzer fixture")
	}
	bin := buildTestMdev(t)
	plugin := t.TempDir()
	config := filepath.Join(t.TempDir(), "sdk.json")
	t.Setenv("MOVIAN_SDK_CONFIG", config)
	t.Setenv("MOVIAN_CORE", "")
	makeCore := func(widget string) string {
		core := testLSPCore(t)
		lspTestFile(t, filepath.Join(core, "generated", "movian-metadata.json"), fmt.Sprintf(`{"glw":{"widgets":[{"name":%q,"registered":true}]}}`, widget), 0600)
		return core
	}
	sdk, env, override := makeCore("sdk"), makeCore("env"), makeCore("explicit")
	lspTestFile(t, config, fmt.Sprintf(`{"core":%q}`, sdk), 0600)
	uri := lspURI(filepath.Join(plugin, "view.view"))
	for _, row := range []struct{ want, env, explicit string }{{"sdk", "", ""}, {"env", env, ""}, {"explicit", env, override}} {
		t.Run(row.want, func(t *testing.T) {
			t.Setenv("MOVIAN_CORE", row.env)
			args := []string{"lsp", "--stdio"}
			if row.explicit != "" {
				args = append(args, "--core", row.explicit)
			}
			cmd := exec.Command(bin, args...)
			cmd.Dir = plugin
			var inp bytes.Buffer
			for _, msg := range []lspObj{
				{"id": 1, "method": "initialize"},
				{"method": "textDocument/didOpen", "params": lspObj{"textDocument": lspObj{"uri": uri, "text": "widget("}}},
				{"id": 2, "method": "textDocument/completion", "params": lspObj{"textDocument": lspObj{"uri": uri}, "position": lspObj{"line": 0, "character": 7}}},
				{"id": 3, "method": "shutdown"}, {"method": "exit"},
			} {
				msg["jsonrpc"] = "2.0"
				if err := lspWrite(&inp, msg); err != nil {
					t.Fatal(err)
				}
			}
			cmd.Stdin = &inp
			b, err := cmd.CombinedOutput()
			if err != nil || !bytes.Contains(b, []byte(fmt.Sprintf(`"label":%q`, row.want))) {
				t.Fatalf("direct launch selected wrong core (%v): %s", err, b)
			}
		})
	}
}

func TestLSPKeepsLastGoodTokens(t *testing.T) {
	_, root, _, p := testLSPEnvironment(t, `
if grep -q 'new-invalid' "$6"; then
  printf '{"file":"%s","line":1,"error":"invalid new buffer"}' "$6"
  exit 1
fi
if [ "$1" = '--tokens' ]; then
  printf '{"tokens":[{"type":"IDENTIFIER","file":"%s","line":2,"value":"fromAnalyzer"},{"type":"COLON","file":"%s","line":2}]}' "$(basename "$6")" "$(basename "$6")"
else
  printf '{"ok":true}'
fi
`)
	uri := lspURI(filepath.Join(root, "app.view"))
	p.open(uri, 1, "\ntext with 🙂")
	p.diag(uri, `"diagnostics":[]`, time.Second)
	symbols := func(id int) string {
		p.send("textDocument/documentSymbol", id, lspObj{"textDocument": lspObj{"uri": uri}})
		return p.recv(time.Second)
	}
	if raw := symbols(3); !strings.Contains(raw, "fromAnalyzer") || !strings.Contains(raw, `"end":{"character":12,"line":1}`) {
		t.Fatalf("not using analyzer token coordinates: %s", raw)
	}
	p.edit(uri, 2, "new-invalid")
	p.diag(uri, `"message":"invalid new buffer"`, time.Second)
	if raw := symbols(4); !strings.Contains(raw, "fromAnalyzer") || !strings.Contains(raw, `"end":{"character":12,"line":1}`) {
		t.Fatalf("last good token text was lost or remapped to the new buffer: %s", raw)
	}
	p.finish()
}

func TestLSPRealAnalyzer(t *testing.T) {
	core, analyzer := os.Getenv("MDEV_TEST_C_CORE"), os.Getenv("MDEV_TEST_C_ANALYZER")
	if core == "" || analyzer == "" {
		t.Skip("set MDEV_TEST_C_CORE and MDEV_TEST_C_ANALYZER to test the real C analyzer")
	}
	root := t.TempDir()
	uri := lspURI(filepath.Join(root, "parent.view"))
	part := lspTestFile(t, filepath.Join(root, "relative.view"), "/* 🙂 */\n@\n", 0600)
	part, err := filepath.EvalSymlinks(part)
	if err != nil {
		t.Fatal(err)
	}
	p := startLSPTest(t, "lsp", "--stdio", "--core", core, "--analyzer", analyzer)
	p.init(root)
	p.open(uri, 1, "#include 'relative.view'\n")
	raw := p.diag(lspURI(part), "Invalid char", 4*time.Second)
	if !strings.Contains(raw, `"line":1`) || !strings.Contains(raw, `"source":"movian-glw"`) || strings.Contains(raw, `"version"`) {
		t.Fatalf("real included-file diagnostic at wrong source or line: %s", raw)
	}
	p.send("textDocument/documentSymbol", 15, lspObj{"textDocument": lspObj{"uri": uri}})
	p.until(time.Second, func(raw string) bool { return strings.Contains(raw, "#include relative.view") })
	lspTestFile(t, part, "/* fixed */\n", 0600)
	p.diag(lspURI(part), `"diagnostics":[]`, 5*time.Second)
	js := lspURI(filepath.Join(root, "app.js"))
	p.open(js, 1, "var f = (x) => x;\n")
	p.diag(js, `"source":"duktape"`, 4*time.Second)
	p.send("textDocument/didSave", 0, lspObj{"textDocument": lspObj{"uri": js}, "text": "var f = function(x) { return x; };"})
	p.diag(js, `"diagnostics":[]`, 4*time.Second)
	p.finish()
}

func TestLSPFullSyncAndLifecycle(t *testing.T) {
	core, root := testLSPCore(t), t.TempDir()
	md := lspTestFile(t, filepath.Join(core, "meta.json"), "{}", 0600)
	p := startLSPTest(t, "lsp", "--stdio", "--core", core, "--metadata", md)
	p.send("workspace/symbol", 42, lspObj{})
	if raw := p.recv(time.Second); !strings.Contains(raw, `"code":-32002`) {
		t.Fatal(raw)
	}
	p.init(root)
	p.send("initialize", 43, lspObj{})
	if raw := p.recv(time.Second); !strings.Contains(raw, `"code":-32600`) {
		t.Fatal(raw)
	}
	uri := lspURI(filepath.Join(root, "main.view"))
	p.open(uri, 7, "#define ORIGINAL")
	p.send("textDocument/didChange", 5, lspObj{
		"textDocument":   lspObj{"uri": uri, "version": 8},
		"contentChanges": []lspObj{{"range": lspRange(0, 0, 1), "text": "RANGED"}},
	})
	reply := p.until(time.Second, func(raw string) bool { return strings.Contains(raw, `"id":5`) })
	if !strings.Contains(reply, `"code":-32602`) {
		t.Fatalf("accepted an incremental edit while advertising full sync: %s", reply)
	}
	p.edit(uri, 6, "#define STALE")
	p.send("textDocument/documentSymbol", 6, lspObj{"textDocument": lspObj{"uri": uri}})
	reply = p.until(time.Second, func(raw string) bool { return strings.Contains(raw, `"id":6`) })
	if !strings.Contains(reply, "ORIGINAL") || strings.Contains(reply, "STALE") || strings.Contains(reply, "RANGED") {
		t.Fatal(reply)
	}
	p.finish()

	for _, frame := range []string{"Content-Length: 16777217\r\n\r\n", "Content-Length: 3\r\nContent-Length: 4\r\n\r\n", "Content-Length: 5\r\n\r\n{}"} {
		var out, errs bytes.Buffer
		code := run(context.Background(), []string{"lsp", "--stdio", "--core", core, "--metadata", md}, strings.NewReader(frame), &out, &errs)
		if code != 1 || errs.Len() == 0 {
			t.Fatalf("accepted malformed frame %q", frame)
		}
	}
}

func TestLSPMovesIncludeClaim(t *testing.T) {
	_, root, _, p := testLSPEnvironment(t, `
if [ "$1" = '--tokens' ]; then printf '{"tokens":[]}'; exit; fi
case "$(cat "$6")" in
 *a.view*) leaf=a ;;
 *b.view*) leaf=b ;;
 *) printf '{"ok":true}'; exit ;;
esac
printf '{"file":"%s/%s.view","line":1,"error":"%s failure"}' "$LSP_FIX_ROOT" "$leaf" "$leaf"
exit 1
`)
	m := lspURI(filepath.Join(root, "main.view"))
	a := lspURI(lspTestFile(t, filepath.Join(root, "a.view"), "@", 0600))
	b := lspURI(lspTestFile(t, filepath.Join(root, "b.view"), "@", 0600))
	p.open(m, 1, "#include \"a.view\"")
	p.diag(a, `"message":"a failure"`, time.Second)
	p.edit(m, 2, "#include \"b.view\"")
	p.diag(a, `"diagnostics":[]`, time.Second)
	raw := p.diag(b, `"message":"b failure"`, time.Second)
	if strings.Contains(raw, `"version"`) {
		t.Fatalf("version was copied to included URI: %s", raw)
	}
	p.close(m)
	p.diag(b, `"diagnostics":[]`, time.Second)
	p.finish()
}
