//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimePlatformBuildWorkingDirectory(t *testing.T) {
	cli := buildTestMdev(t)
	core := makeCore(t, "c")
	for _, directory := range []string{"build.linux", "res", "glwskins"} {
		if err := os.Mkdir(filepath.Join(core, directory), 0700); err != nil {
			t.Fatal(err)
		}
	}
	caller := t.TempDir()
	copied := filepath.Join(caller, "build.linux")
	if err := os.Mkdir(copied, 0700); err != nil {
		t.Fatal(err)
	}
	canonical := func(path string) string {
		t.Helper()
		path, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	config := filepath.Join(caller, "config.json")
	contents, err := json.Marshal(map[string]string{"core": core})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, contents, 0600); err != nil {
		t.Fatal(err)
	}
	goCore := makeCore(t, "go")
	for _, tc := range []struct {
		name, binary, expected, envCore, sdkConfig, wantError string
	}{
		{name: "platform-build", binary: filepath.Join(core, "build.linux", "movian"), expected: canonical(core), envCore: goCore},
		{name: "configured-env", binary: filepath.Join(copied, "movian"), expected: canonical(core), envCore: core},
		{name: "configured-sdk", binary: filepath.Join(copied, "movian"), expected: canonical(core), sdkConfig: config},
		{name: "missing-core-markers", binary: filepath.Join(copied, "movian"), wantError: "needs a verified checkout"},
		{name: "wrong-configured-core-kind", binary: filepath.Join(copied, "movian"), envCore: goCore, wantError: "is not a C Movian core"},
		{name: "standalone-ignores-sdk-core", binary: filepath.Join(caller, "movian-go"), expected: canonical(caller), sdkConfig: config},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(tc.binary, []byte("#!/bin/sh\npwd -P\n"), 0700); err != nil {
				t.Fatal(err)
			}
			config := tc.sdkConfig
			if config == "" {
				config = filepath.Join(caller, "missing-config.json")
			}
			cmd := exec.Command(cli, "run", "--binary", tc.binary)
			cmd.Dir = caller
			cmd.Env = append(os.Environ(), "MOVIAN_CORE="+tc.envCore, "MOVIAN_SDK_CONFIG="+config, "TMPDIR="+t.TempDir())
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if tc.wantError != "" {
				if err == nil || !strings.Contains(stderr.String(), tc.wantError) {
					t.Fatalf("expected %q with failure, got %s (%v)", tc.wantError, stderr.String(), err)
				}
				return
			}
			if err != nil {
				t.Fatalf("%v: %s", err, stderr.String())
			}
			var receipt struct{ Log string }
			if err := json.Unmarshal(out, &receipt); err != nil {
				t.Fatal(err)
			}
			log, err := os.ReadFile(receipt.Log)
			if err != nil || string(log) != tc.expected+"\n" {
				t.Fatalf("wanted cwd %q, got %q (%v)", tc.expected, log, err)
			}
		})
	}
}
