//go:build unix

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRuntimeSelectionGuards(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "binary-must-not-run")
	cfg := configFile(t, target{Runtime: "movian-go", Binary: filepath.Join(dir, "not-the-fixture")})
	for _, tc := range []struct {
		name, diagnostic string
		code             int
		args             []string
	}{
		{"empty", "--runtime must be c or movian-go", 2, []string{"--runtime=", "--binary", binary}},
		{"invalid", "--runtime must be c or movian-go", 2, []string{"--runtime", "unknown", "--binary", binary}},
		{"no-binary-or-target", "--runtime requires --binary or --target", 2, []string{"--runtime", "movian-go"}},
		{"conflict", "--runtime conflicts with selected target runtime", 2, []string{"--runtime", "c", "--target", "tv", "--config", cfg, "--binary", binary}},
		{"c-core-for-go", "does not use a C checkout", 1, []string{"--runtime", "movian-go", "--core", dir, "--binary", binary}},
		{"collector-for-go", "requires Linux and a named, owned C Movian session", 1, []string{"--runtime", "movian-go", "--gdb-collector", "--name", "should-not-launch", "--binary", binary}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, diagnostic := cli(t, tc.code, append([]string{"run"}, tc.args...)...)
			if out != "" || !strings.Contains(diagnostic, tc.diagnostic) {
				t.Fatalf("out=%q diagnostic=%q; want %q", out, diagnostic, tc.diagnostic)
			}
		})
	}
}

func TestRunLangDirHelpValidationOnly(t *testing.T) {
	_, diagnostic := cli(t, 0, "run", "--help")
	if !strings.Contains(diagnostic, "directory used only to validate --language; not passed to the runtime") {
		t.Fatalf("run help misstates --lang-dir: %s", diagnostic)
	}
}
