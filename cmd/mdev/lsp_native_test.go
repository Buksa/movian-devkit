package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNativeLSPStdio(t *testing.T) {
	dir := t.TempDir()
	meta := filepath.Join(dir, "meta.json")
	if err := os.WriteFile(meta, []byte(`{"glw":{"widgets":[{"name":"label","registered":true},{"name":"aliasable","registered":true,"aliases":["alias"]},{"name":"unsupported"}],"functions":[{"name":"testFn","nargs":2}],"attributes":[{"name":"align","enumValues":["left","right"]}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	uri := lspURI(filepath.Join(dir, "main.view"))
	p := lspObj{"textDocument": lspObj{"uri": uri}, "position": lspObj{"line": 1, "character": 7}}
	var in, out, errs bytes.Buffer
	reqs := []lspObj{
		{"id": 1, "method": "initialize", "params": lspObj{"rootUri": lspURI(dir)}},
		{"method": "textDocument/didOpen", "params": lspObj{"textDocument": lspObj{"uri": uri, "version": 1, "text": "#define DEMO\nwidget(\ntestFn(1,\n"}}},
		{"id": 2, "method": "textDocument/completion", "params": p},
		{"id": 3, "method": "textDocument/documentSymbol", "params": p},
		{"id": 4, "method": "textDocument/signatureHelp", "params": lspObj{"textDocument": lspObj{"uri": uri}, "position": lspObj{"line": 2, "character": 9}}},
		{"method": "textDocument/didClose", "params": p},
		{"id": 5, "method": "shutdown"}, {"method": "exit"},
	}
	for _, req := range reqs {
		req["jsonrpc"] = "2.0"
		if e := lspWrite(&in, req); e != nil {
			t.Fatal(e)
		}
	}
	code, handled := runLSPCommand(context.Background(), []string{"lsp", "--stdio", "--core", dir, "--metadata", meta}, &in, &out, &errs)
	if !handled || code != 0 || errs.Len() != 0 {
		t.Fatalf("code=%d handled=%v stderr=%s", code, handled, errs.String())
	}
	r := bufio.NewReader(&out)
	for _, want := range []string{`"id":1`, `"diagnostics":[{`, `"label":"label"`, `"name":"DEMO"`, `"activeParameter":1`, `"diagnostics":[]`, `"result":null`} {
		b, e := lspRead(r)
		if e != nil || !json.Valid(b) || !strings.Contains(string(b), want) {
			t.Fatalf("want %s got %s (%v)", want, b, e)
		}
		if want == `"label":"label"` && (strings.Contains(string(b), "unsupported") || !strings.Contains(string(b), `"label":"alias"`)) {
			t.Fatal(string(b))
		}
	}
}

func TestNativeLSPAnalyzerInvocation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "fake-analyzer")
	script := `#!/bin/sh
test "$2" = "--root" && test "$4" = "--skin" && test -f "$6" || exit 5
case "$1:$6" in
  --check:*.view|--js:*.js) ;;
  *) exit 6;;
esac
if grep -q deliberate "$6"; then
  printf '{"ok":false,"file":"%s","line":2,"error":"Syntax error"}\n' "$6"
  exit 1
fi
printf '{"ok":true}\n'
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	s := lspServer{core: dir, root: dir, skin: dir, analyzer: binary}
	for _, ext := range []string{".view", ".js"} {
		d := lspDocument{URI: lspURI(filepath.Join(dir, "fixture"+ext)), Text: "valid"}
		if ds := s.diagnostics(context.Background(), d); len(ds) != 0 {
			t.Fatal(ds)
		}
		d.Text = "valid\ndeliberate"
		ds := s.diagnostics(context.Background(), d)
		if len(ds) != 1 || ds[0]["message"] != "Syntax error" || ds[0]["range"].(lspObj)["start"].(lspObj)["line"] != 1 {
			t.Fatal(ds)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("snapshot leak: %v, %v", files, err)
	}
}

func TestNativeLSPDoctorAcceptsCAnalyzerRejection(t *testing.T) {
	testNativeLSPDoctor(t, false)
}

func TestNativeLSPDoctorUsesTemporarySnapshot(t *testing.T) {
	testNativeLSPDoctor(t, true)
}

func testNativeLSPDoctor(t *testing.T, checkTemp bool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	root, tmp := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	bin := buildTestMdev(t)
	meta := filepath.Join(root, "meta.json")
	if err := os.WriteFile(meta, []byte(`{"glw":{"widgets":[{"name":"label","registered":true}],"functions":[{"name":"foo"}]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n"
	if checkTemp {
		script += `[ "$(dirname "$6")" = "$TMPDIR" ] || exit 42
`
	}
	script += `if grep -q @ "$6"; then
  if [ "$C_ANALYZER" = 1 ]; then
    printf '{"file":"%s","line":1,"error":"Invalid char @"}\n' "$6"
  else
    printf '{"ok":false,"file":"%s","line":1,"error":"Unexpected @"}\n' "$6"
  fi
  exit 1
fi
printf '{"ok":true}\n'
`
	if !checkTemp {
		t.Setenv("C_ANALYZER", "1")
	}
	analyzer := filepath.Join(root, "analyzer")
	if err := os.WriteFile(analyzer, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bin, "lsp", "doctor", "--core", root, "--metadata", meta, "--analyzer", analyzer).CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("OK lsp analyzer .view")) || !bytes.Contains(out, []byte("OK lsp analyzer .js")) {
		t.Fatalf("doctor status %v: %s", err, out)
	}
	files, err := filepath.Glob(filepath.Join(tmp, ".movian-lsp-*"))
	if err != nil || len(files) != 0 {
		t.Fatalf("snapshot leak %v: %v", files, err)
	}
}
