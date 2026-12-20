//go:build unix

package main

import (
	"context"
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

func TestRunGoAndStandaloneACLArgv(t *testing.T) {
	mdev := buildTestMdev(t)
	dir := t.TempDir()
	binary := lspTestFile(t, filepath.Join(dir, "fixture"), "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$MDEV_TEST_LAUNCH_ARGV\"\n", 0700)
	cfg := configFile(t, target{Runtime: "movian-go", Binary: binary})
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"configured-go", []string{"--config", cfg, "--target", "tv"}},
		{"standalone", []string{"--binary", binary, "--core", "none"}},
		{"explicit-go", []string{"--binary", binary, "--runtime", "movian-go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, opt := range []bool{false, true} {
				snapshot := filepath.Join(t.TempDir(), "argv")
				t.Setenv("MDEV_TEST_LAUNCH_ARGV", snapshot)
				args := append([]string{"run"}, tc.args...)
				want := []string{"introspect:page"}
				if opt {
					args = append(args, "--bypass-ecmascript-acl")
					want = append([]string{"--bypass-ecmascript-acl"}, want...)
				}
				out, err := execNamedFixture(t, mdev, append(args, "introspect:page")...)
				if err != nil {
					t.Fatalf("run opt-in=%t: %v: %s", opt, err, out)
				}
				raw, err := os.ReadFile(snapshot)
				if err != nil {
					t.Fatal(err)
				}
				argv := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
				n := len(argv) - len(want)
				if n < 0 || !slices.Equal(argv[n:], want) || slices.Contains(argv[:n], "--bypass-ecmascript-acl") {
					t.Fatalf("opt-in=%t: argv=%q; want tail %q and no other ACL flag", opt, argv, want)
				}
			}
		})
	}
}
