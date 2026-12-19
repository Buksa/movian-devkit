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

func TestRuntimeCWorkingDirectory(t *testing.T) {
	cliBinary := buildTestMdev(t)
	core := makeCore(t, "c")
	for _, d := range []string{"build.debug", "res", "glwskins"} {
		if err := os.Mkdir(filepath.Join(core, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	canonical, err := filepath.EvalSymlinks(core)
	if err != nil {
		t.Fatal(err)
	}
	caller, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, binary, expected string
		args                   []string
	}{
		{"inferred", filepath.Join(core, "build.debug", "movian"), canonical, nil},
		{"explicit", filepath.Join(caller, "custom-c"), canonical, []string{"--core", core}},
		{"standalone", filepath.Join(caller, "movian-go"), caller, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			body := "#!/bin/sh\npwd -P\nprintf '%s\\n' \"$@\"\n"
			if err := os.WriteFile(tc.binary, []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"run", "--binary", tc.binary}, tc.args...)
			args = append(args, "settings:")
			cmd := exec.Command(cliBinary, args...)
			cmd.Dir = caller
			cmd.Env = append(os.Environ(), "TMPDIR="+tmp)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			var ino struct{ Log string }
			if err := json.Unmarshal(out, &ino); err != nil {
				t.Fatal(err)
			}
			log, err := os.ReadFile(ino.Log)
			if err != nil || !strings.HasPrefix(string(log), tc.expected+"\n") || !strings.HasSuffix(string(log), "\nsettings:\n") {
				t.Fatalf("wanted cwd %q and final route, got %q (%v)", tc.expected, log, err)
			}
		})
	}
	wrong := t.TempDir()
	if _, err := runtimeWorkDir(filepath.Join(caller, "movian-go"), wrong, nil); err == nil {
		t.Fatal("accepted invalid explicit C core")
	}
}
