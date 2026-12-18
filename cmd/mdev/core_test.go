package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeCore(t *testing.T, kind string) string {
	t.Helper()
	root := t.TempDir()
	names := []string{"support/configure.inc", "src/prop/prop.h"}
	if kind == "go" {
		names = []string{"go.mod", "internal/ui/glw/glw.go"}
	}
	for _, name := range names {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestCorePrecedence(t *testing.T) {
	a, b := makeCore(t, "c"), makeCore(t, "go")
	config := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(map[string]string{"core": a})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MOVIAN_SDK_CONFIG", config)
	t.Setenv("MOVIAN_CORE", "")
	out, _ := cli(t, 0, "core")
	if want, _ := filepath.EvalSymlinks(a); strings.TrimSpace(out) != want {
		t.Fatal(out)
	}
	t.Setenv("MOVIAN_CORE", b)
	out, _ = cli(t, 0, "core")
	if want, _ := filepath.EvalSymlinks(b); strings.TrimSpace(out) != want {
		t.Fatal(out)
	}
	out, _ = cli(t, 0, "core-doctor", "--core", a)
	if !strings.Contains(out, `"resolved_via":"--core"`) || !strings.Contains(out, `"connection_attempted":false`) {
		t.Fatal(out)
	}
	cli(t, 1, "core", "--core", t.TempDir())
}
