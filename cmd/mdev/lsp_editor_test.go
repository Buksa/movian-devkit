package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeLSPEditorContract(t *testing.T) {
	dir := t.TempDir()
	meta := filepath.Join(dir, "meta.json")
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("support/configure.inc", "")
	put("src/prop/prop.h", "")
	put("meta.json", `{"glw":{"widgets":[{"name":"label","registered":true,"aliases":["text"]},{"name":"unsupported"}],"scopes":[{"name":"self"}],"functions":[{"name":"outer","nargs":3},{"name":"inner","nargs":2}],"attributes":[{"name":"align","valueType":"string","enumValues":["left","right"]}]},"js":{"modules":[{"name":"movian/test","source":{"file":"local.js","line":3}}]}}`)
	put("unopened.view", "widget(label)")
	put("local.js", "// module")
	view := lspURI(filepath.Join(dir, "main.view"))
	js := lspURI(filepath.Join(dir, "main.js"))
	lines := []string{
		"#define EARLY() {}", "EA", "LA", "#define LATER() {}",
		"#include \"unopened.view\"", "#import \"uno",
	}
	// Use a separate document for the deliberately incomplete path so that
	// its unterminated quote doesn't affect following lexical states.
	pathURI := lspURI(filepath.Join(dir, "path.view"))
	mainLines := append(lines[:5:5], []string{
		"widget(label, {", "  ", " align: ", " foo = ou",
		" // widget(", " \"widget(\"", " $", " $self.",
		" outer(\"😀, ignored\", inner(1, 2),",
		"   inner(1,", "  ), 3)",
		"});", "widget(", "x + nothing", "/*", "#define HIDDEN", "*/",
		"widget(label, { /* attr */ ", " mystery: ou", " align: left; al",
	}...)
	jsLines := []string{
		"require('./local');", "require('./local.js');", "require('movian/test');",
		"// require('./local');", "require('./lo\\\\cal');", "obj.require('./local');",
		"`require('./local')`",
		"obj. /* comment */ require('./local');", "$require('./local');",
		"require(", "  './local.js');",
	}
	var in, out, errs bytes.Buffer
	send := func(req lspObj) {
		t.Helper()
		req["jsonrpc"] = "2.0"
		if e := lspWrite(&in, req); e != nil {
			t.Fatal(e)
		}
	}
	send(lspObj{"id": 1, "method": "initialize", "params": lspObj{"rootUri": lspURI(dir)}})
	for uri, src := range map[string][]string{view: mainLines, js: jsLines, pathURI: {lines[5]}} {
		send(lspObj{"method": "textDocument/didOpen", "params": lspObj{"textDocument": lspObj{"uri": uri, "version": 1, "text": strings.Join(src, "\n")}}})
	}
	type check struct {
		method, uri string
		line        int
		prefix      string
		yes, no     []string
	}
	checks := []check{
		{"completion", view, 1, "EA", []string{`"label":"EARLY"`}, []string{`"label":"LATER"`}},
		{"completion", view, 2, "LA", []string{`"result":[]`}, nil},
		{"completion", view, 6, "  ", []string{`"label":"align"`}, []string{`"label":"inner"`}},
		{"completion", view, 7, " align: ", []string{`"label":"left"`, `"label":"right"`}, nil},
		{"completion", view, 8, " foo = ou", []string{`"label":"outer"`}, []string{`"label":"align"`}},
		{"completion", view, 9, " // widget(", []string{`"result":[]`}, nil},
		{"completion", view, 10, " \"widget(", []string{`"result":[]`}, nil},
		{"completion", view, 11, " $", []string{`"label":"self"`}, nil},
		{"completion", view, 12, " $self.", []string{`"result":[]`}, nil},
		{"signatureHelp", view, 13, mainLines[13], []string{`"activeParameter":2`, `"label":"outer(arg1, arg2, arg3)"`}, nil},
		{"signatureHelp", view, 14, mainLines[14], []string{`"activeParameter":1`, `"label":"inner(arg1, arg2)"`}, nil},
		{"completion", view, 17, "widget(", []string{`"label":"label"`, `"label":"text"`}, []string{"unsupported"}},
		{"completion", view, 18, "x + nothing", []string{`"result":[]`}, nil},
		{"completion", pathURI, 0, lines[5], []string{`"newText":"unopened.view"`, `"character":9`}, nil},
		{"definition", view, 4, "#include \"unop", []string{"unopened.view"}, nil},
		{"hover", view, 5, "widget(lab", []string{"Registered: yes", "Aliases:", "GLW widget"}, nil},
		{"definition", js, 0, "require('./lo", []string{"local.js"}, nil},
		{"definition", js, 1, "require('./lo", []string{"local.js"}, nil},
		{"definition", js, 2, "require('movian/te", []string{"local.js", `"line":2`}, nil},
		{"definition", js, 3, "// require('./lo", []string{`"result":null`}, nil},
		{"definition", js, 4, "require('./lo", []string{`"result":null`}, nil},
		{"definition", js, 5, "obj.require('./lo", []string{`"result":null`}, nil},
		{"definition", js, 6, "`require('./lo", []string{`"result":null`}, nil},
		{"completion", view, 22, mainLines[22], []string{`"label":"align"`}, []string{`"label":"inner"`}},
		{"completion", view, 23, mainLines[23], []string{`"label":"outer"`}, []string{`"label":"align"`}},
		{"completion", view, 24, mainLines[24], []string{`"label":"align"`}, []string{`"label":"inner"`}},
		{"definition", js, 7, "obj. /* comment */ require('./lo", []string{`"result":null`}, nil},
		{"definition", js, 8, "$require('./lo", []string{`"result":null`}, nil},
		{"definition", js, 10, "  './lo", []string{"local.js"}, nil},
		{"documentSymbol", view, 0, "", []string{"#include unopened.view", `"name":"label"`, `"name":"align"`, `"name":"outer"`, `"name":"EARLY"`}, []string{"HIDDEN"}},
	}
	for i, c := range checks {
		send(lspObj{"id": i + 2, "method": "textDocument/" + c.method, "params": lspObj{"textDocument": lspObj{"uri": c.uri}, "position": lspPosition{Line: c.line, Character: lspLen(c.prefix)}}})
	}
	send(lspObj{"id": 100, "method": "workspace/symbol", "params": lspObj{"query": "OPENED"}})
	send(lspObj{"id": 101, "method": "shutdown"})
	send(lspObj{"method": "exit"})
	if code, handled := runLSPCommand(context.Background(), []string{"lsp", "--stdio", "--core", dir, "--metadata", meta}, &in, &out, &errs); code != 0 || !handled {
		t.Fatalf("code=%d stderr=%s", code, errs.String())
	}
	replies := map[int]string{}
	reader := bufio.NewReader(&out)
	for {
		raw, e := lspRead(reader)
		if e == io.EOF {
			break
		}
		if e != nil {
			t.Fatal(e)
		}
		var frame struct{ ID *int }
		if e = json.Unmarshal(raw, &frame); e != nil {
			t.Fatal(e)
		}
		if frame.ID != nil {
			replies[*frame.ID] = string(raw)
		}
	}
	for i, c := range checks {
		t.Run(fmt.Sprintf("%s-%d", c.method, i), func(t *testing.T) {
			raw := replies[i+2]
			for _, want := range c.yes {
				if !strings.Contains(raw, want) {
					t.Errorf("missing %q: %s", want, raw)
				}
			}
			for _, want := range c.no {
				if strings.Contains(raw, want) {
					t.Errorf("unexpected %q: %s", want, raw)
				}
			}
		})
	}
	if !strings.Contains(replies[100], `"name":"unopened.view"`) {
		t.Fatalf("unopened workspace view: %s", replies[100])
	}
}

func TestNativeLSPSymbolTokenProvenance(t *testing.T) {
	p := filepath.Join(t.TempDir(), "main.view")
	d := lspDocument{URI: lspURI(p), Text: "local: \"😀\";"}
	s := lspServer{}
	result := s.symbolsFromTokens(d, []lspToken{
		{Type: "IDENTIFIER", File: p, Line: 1, Value: "local"},
		{Type: "COLON", File: p, Line: 1},
		{Type: "IDENTIFIER", File: filepath.Join(filepath.Dir(p), "included.view"), Line: 1, Value: "included"},
		{Type: "COLON", File: filepath.Join(filepath.Dir(p), "included.view"), Line: 1},
	}, nil)
	if len(result) != 1 || result[0]["name"] != "local" {
		t.Fatalf("provenance: %v", result)
	}
	end := result[0]["range"].(lspObj)["end"].(lspObj)
	if end["character"] != 12 {
		t.Fatalf("UTF-16 range: %v", end)
	}
}
