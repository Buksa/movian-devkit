//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRunCMetadataOracleRecipeArgv(t *testing.T) {
	mdev := buildTestMdev(t)
	for _, mode := range []string{"opt-in", "default"} {
		t.Run(mode, func(t *testing.T) {
			core := t.TempDir()
			t.Setenv("MOVIAN_CORE", core)
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			lspTestFile(t, filepath.Join(core, "support", "configure.inc"), "", 0600)
			lspTestFile(t, filepath.Join(core, "src", "prop", "prop.h"), "", 0600)
			lspTestFile(t, filepath.Join(core, "res", "fixture"), "", 0600)
			lspTestFile(t, filepath.Join(core, "glwskins", "fixture"), "", 0600)
			lspTestFile(t, filepath.Join(core, "support", "devtools", "api-introspector", "plugin.json"), `{"id":"api-introspector","type":"javascript"}`, 0600)
			lspTestFile(t, filepath.Join(core, "build.debug", "movian"), "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$MDEV_TEST_LAUNCH_ARGV\"\n", 0700)
			snapshot := filepath.Join(t.TempDir(), "argv")
			t.Setenv("MDEV_TEST_LAUNCH_ARGV", snapshot)
			args := []string{"run", "-p", "support/devtools/api-introspector", "--name", "introspect"}
			if mode == "opt-in" {
				args = append(args, "--bypass-ecmascript-acl")
			}
			args = append(args, "introspect:page")
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, mdev, args...)
			cmd.Dir = core
			out, runErr := cmd.CombinedOutput()
			raw, err := os.ReadFile(snapshot)
			if err != nil {
				t.Fatalf("fixture did not receive argv: %v; mdev: %v, %s", err, runErr, out)
			}
			argv := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
			i := slices.Index(argv, "-p")
			if i < 0 || i+1 >= len(argv) || !strings.HasSuffix(filepath.ToSlash(argv[i+1]), "/support/devtools/api-introspector") {
				t.Fatalf("missing introspector plugin in fixture argv: %q", argv)
			}
			wantTail := []string{"introspect:page"}
			if mode == "opt-in" {
				wantTail = []string{"--bypass-ecmascript-acl", "introspect:page"}
			}
			n := len(argv) - len(wantTail)
			if n < 0 || !slices.Equal(argv[n:], wantTail) || slices.Contains(argv[:n], "--bypass-ecmascript-acl") {
				t.Fatalf("fixture argv = %q; want tail %q and no other ACL flag", argv, wantTail)
			}
		})
	}
}

func TestRunRejectsMetadataACLFlagForNonC(t *testing.T) {
	dir := t.TempDir()
	binary := lspTestFile(t, filepath.Join(dir, "fake"), "#!/bin/sh\nexit 91\n", 0700)
	config := filepath.Join(dir, "mdev.json")
	data, err := json.Marshal(registry{Version: 1, Targets: map[string]target{"go": {Runtime: "movian-go", URL: "http://127.0.0.1:42000", Binary: binary}}})
	if err != nil {
		t.Fatal(err)
	}
	lspTestFile(t, config, string(data), 0600)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"go-target", []string{"--config", config, "--target", "go"}},
		{"go-target-with-binary-override", []string{"--config", config, "--target", "go", "--binary", binary}},
		{"core-none", []string{"--binary", binary, "--core", "none"}},
		{"core-none-before-discovery", []string{"--core", "none"}},
		{"unclassified-binary", []string{"--binary", binary}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errs bytes.Buffer
			code := run(context.Background(), append([]string{"run", "--bypass-ecmascript-acl"}, tc.args...), nil, &out, &errs)
			if code != 2 || out.Len() != 0 || !strings.Contains(errs.String(), "requires a C Movian target") {
				t.Fatalf("non-C launch: exit %d, out %q, stderr %q", code, &out, &errs)
			}
		})
	}
}
