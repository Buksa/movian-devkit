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

func TestDev6BadConfiguredBinaryDoesNotFallback(t *testing.T) {
	cli := buildTestMdev(t)
	core, dir := makeCore(t, "c"), t.TempDir()
	for _, d := range []string{"build.debug", "res", "glwskins"} {
		if err := os.Mkdir(filepath.Join(core, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MOVIAN_CORE", core)
	t.Setenv("TMPDIR", t.TempDir())
	marker := filepath.Join(dir, "fallback-marker")
	t.Setenv("MDEV_TEST_FALLBACK", marker)
	if err := os.WriteFile(filepath.Join(core, "build.debug", "movian"), []byte("#!/bin/sh\ntouch \"$MDEV_TEST_FALLBACK\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	notExec := filepath.Join(dir, "not-executable")
	if err := os.WriteFile(notExec, []byte("no exec"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "missing"), notExec} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			config := configFile(t, target{Runtime: "m7", Binary: path})
			out, err := exec.Command(cli, "run", "--config", config, "--target", "tv").CombinedOutput()
			_, statErr := os.Stat(marker)
			if err == nil || !strings.Contains(string(out), path) || !os.IsNotExist(statErr) {
				t.Fatalf("bad target must fail without fallback: %s (%v), fallback marker: %v", out, err, statErr)
			}
		})
	}
}

func TestDev6ConfiguredGoLaunchUsesStandaloneWorkdir(t *testing.T) {
	cli := buildTestMdev(t)
	dir, core := t.TempDir(), makeCore(t, "unrelated-c-core")
	for _, d := range []string{"res", "glwskins"} {
		if err := os.Mkdir(filepath.Join(core, d), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("MOVIAN_CORE", core)
	t.Setenv("TMPDIR", t.TempDir())
	slot := filepath.Join(dir, "build.debug")
	if err := os.Mkdir(slot, 0700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(slot, "movian")
	script := "#!/bin/sh\npwd -P\nprintf '%s\\n' \"$@\"\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	config := configFile(t, target{Runtime: "movian-go", Binary: binary})
	args := []string{"run", "--config", config, "--target", "tv", "-p", ".", "--libav-log", "settings:"}
	cmd := exec.Command(cli, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("configured Movian Go launch failed: %s (%v)", out, err)
	}
	var receipt struct{ Log string }
	if err := json.Unmarshal(out, &receipt); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(receipt.Log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	cwd, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(receipt.Log)
	want := []string{cwd, "-d", "--disable-upgrades", "--persistent", filepath.Join(root, "persistent"), "--cache", filepath.Join(root, "cache"), "-p", dir, "--libav-log", "settings:"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("launch cwd/argv: got %q, want %q", lines, want)
	}
	out, err = exec.Command(cli, "run", "--config", config, "--target", "tv", "--core", core).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "does not use a C checkout") {
		t.Fatalf("explicit C core must refuse for configured Go target: %s (%v)", out, err)
	}
}
