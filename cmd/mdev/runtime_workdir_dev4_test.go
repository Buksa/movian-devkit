//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRuntimeCoreOverrideAndFallbackWarning(t *testing.T) {
	cli := buildTestMdev(t)
	core := makeCore(t, "c")
	for _, dir := range []string{"res", "glwskins"} {
		if err := os.Mkdir(filepath.Join(core, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	canonical := func(path string) string {
		t.Helper()
		path, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	caller := canonical(t.TempDir())
	layout := canonical(t.TempDir())
	t.Setenv("HOME", caller)
	t.Setenv("XDG_CONFIG_HOME", caller)
	t.Setenv("TMPDIR", caller)
	t.Setenv("MOVIAN_CORE", core)
	binary := filepath.Join(layout, "build.test", "movian")
	if err := os.Mkdir(filepath.Dir(binary), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, cwd, warning string
		named, override    bool
	}{
		{name: "standalone-override", cwd: caller, override: true},
		{name: "foreground-warning", cwd: canonical(core), warning: "mdev: using configured core " + canonical(core) + " for binary in " + layout + "\n"},
		{name: "named-warning", cwd: canonical(core), warning: "mdev: using configured core " + canonical(core) + " for binary in " + layout + "\n", named: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := "#!/bin/sh\npwd -P\n"
			args := []string{"run", "--binary", binary}
			if tc.named {
				script += "trap 'exit 0' INT\necho 'http-server: Listening on port 42317'\nwhile :; do :; done\n"
				args = append(args, "--name", "fallback", "--ready-timeout", "500ms")
				tc.warning += "mdev: session \"fallback\" started but UI readiness was not verified; check the log or retry after startup.\n"
			}
			if tc.override {
				args = append(args, "--core", "none")
			}
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 16*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, cli, args...)
			cmd.Dir = caller
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if tc.named {
				t.Cleanup(func() {
					stopCtx, stopCancel := context.WithTimeout(context.Background(), 12*time.Second)
					defer stopCancel()
					_ = exec.CommandContext(stopCtx, cli, "stop", "--name", "fallback").Run()
				})
			}
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("run: %v: %s", err, stderr.String())
			}
			if stderr.String() != tc.warning {
				t.Errorf("stderr %q, want %q", stderr.String(), tc.warning)
			}
			var receipt struct{ Log string }
			if err := json.Unmarshal(out, &receipt); err != nil {
				t.Fatalf("stdout is not a clean receipt: %s: %v", out, err)
			}
			log, err := os.ReadFile(receipt.Log)
			if err != nil || !bytes.HasPrefix(log, []byte(tc.cwd+"\n")) {
				t.Fatalf("cwd: got log %q (%v), want %q", log, err, tc.cwd)
			}
		})
	}
}
