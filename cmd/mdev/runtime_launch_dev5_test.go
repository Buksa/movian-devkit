//go:build unix

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDev5LaunchBinaryDiscovery(t *testing.T) {
	cli := buildTestMdev(t)
	dir, core := t.TempDir(), makeCore(t, "c")
	for _, d := range []string{"build.debug", "res", "glwskins"} {
		if err := os.Mkdir(filepath.Join(core, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MOVIAN_CORE", core)
	t.Setenv("TMPDIR", t.TempDir())
	configured := filepath.Join(dir, "configured")
	explicit := filepath.Join(dir, "explicit")
	for path, text := range map[string]string{configured: "configured", explicit: "explicit", filepath.Join(core, "build.debug", "movian"): "core"} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+text+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(map[string]any{"version": 1, "targets": map[string]any{"local": map[string]string{"runtime": "movian-go", "binary": configured}, "without-binary": map[string]string{"runtime": "m7", "url": "http://127.0.0.1:42000"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mdev.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"explicit", []string{"--target", "local", "--binary", explicit}},
		{"configured", []string{"--target", "local"}},
		{"core", nil},
		{"core", []string{"--target", "without-binary"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(cli, append([]string{"run"}, tc.args...)...)
			cmd.Dir = dir
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("run %v: %v", tc.args, err)
			}
			var receipt struct{ Log string }
			if err := json.Unmarshal(out, &receipt); err != nil {
				t.Fatal(err)
			}
			log, err := os.ReadFile(receipt.Log)
			if err != nil || string(log) != tc.name+"\n" {
				t.Fatalf("log %q, wanted %s: %v", log, tc.name, err)
			}
		})
	}
	t.Setenv("MOVIAN_CORE", "")
	t.Setenv("MOVIAN_SDK_CONFIG", filepath.Join(dir, "missing-sdk.json"))
	cmd := exec.Command(cli, "run")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "tried --binary, selected target binary in mdev.json or --config, then $core/build.debug/movian") {
		t.Fatalf("missing binary: %s (%v)", out, err)
	}
}

func TestDev5ArtifactDefaultsAreRuntimeOnly(t *testing.T) {
	cli := buildTestMdev(t)
	core := makeCore(t, "c")
	t.Setenv("MOVIAN_CORE", core)
	t.Setenv("MOVIAN_SDK_ROOT", core)
	gen := filepath.Join(core, "generated")
	if err := os.Mkdir(gen, 0700); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"types", "viewdoc"} {
		b, err := exec.Command(cli, command, "--help").CombinedOutput()
		if err != nil || strings.Contains(string(b), core) {
			t.Errorf("help leaked local default: %s (%v)", b, err)
		}
	}
	if err := os.WriteFile(filepath.Join(gen, "movian-api.d.ts"), []byte("declare const probe: string;\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gen, "movian-metadata.json"), []byte(`{"glw":{"attributes":[],"functions":[]}}`), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "types.d.ts")
	for _, args := range [][]string{{"types", "--copy", "--no-verify", "--out", out}, {"viewdoc", "--json"}} {
		if b, err := exec.Command(cli, args...).CombinedOutput(); err != nil {
			t.Fatalf("runtime default for %s: %s (%v)", args[0], b, err)
		}
	}
}
