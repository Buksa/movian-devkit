package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSDKViewdoc(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	meta := write("metadata.json", `{"glw":{"attributes":[{"name":"foo","enumValues":["x","y"]}],"functions":[{"name":"run"}]}}`)
	write("glw-widget-catalog.md", "## Global attributes\n| category | `foo/bar` |\n## Other\n| category | `notHere` |\n")
	write("glw-view-language.md", "## 6. Expression-function table\n| `run` | example |\n")
	var out, errOut bytes.Buffer
	code, matched := runSDKCommand(context.Background(), []string{"viewdoc", "--metadata", meta, "--refs", dir, "--check", "--json"}, &out, &errOut)
	if !matched || code != 1 {
		t.Fatalf("code=%d out=%s err=%s", code, out.String(), errOut.String())
	}
	var result struct {
		Viewdoc string
		Result  map[string]sdkDiff
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if d := result.Result["attributes"]; len(d.Gone) != 1 || d.Gone[0] != "bar" || len(d.Missing) != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestSDKTypesCopy(t *testing.T) {
	dir := t.TempDir()
	src, dest := filepath.Join(dir, "source.d.ts"), filepath.Join(dir, "types", "movian-api.d.ts")
	if err := os.WriteFile(src, []byte("test declaration"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code, matched := runSDKCommand(context.Background(), []string{"types", "--dts", src, "--out", dest, "--copy", "--no-verify"}, &out, &errOut)
	if !matched || code != 0 {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, out.String(), errOut.String())
	}
	b, err := os.ReadFile(dest)
	if err != nil || string(b) != "test declaration" {
		t.Fatalf("output: %s (%v)", b, err)
	}
}
