package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func checkFixtureFile(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func checkFixtureDir(t *testing.T) (root, core string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX analyzer fixture")
	}
	dir := t.TempDir()
	root, core = filepath.Join(dir, "dev plugin"), filepath.Join(dir, "core")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(prev); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("MOVIAN_CORE", core)
	t.Setenv("CHECK_FIXTURE_ROOT", root)
	t.Setenv("CHECK_FIXTURE_CORE", core)
	t.Setenv("CHECK_FIXTURE_SKIN", filepath.Join(core, "glwskins", "flat"))
	return root, core
}

const checkAnalyzerFixture = `#!/bin/sh
test "$PWD" = "$CHECK_FIXTURE_CORE" || exit 4
case "$1" in
  --check)
    test "$#" = 6 && test "$2" = "--root" && test "$3" = "$CHECK_FIXTURE_ROOT" &&
    test "$4" = "--skin" && test "$5" = "$CHECK_FIXTURE_SKIN" || exit 5
    file="$6" ;;
  --js)
    test "$#" = 2 || exit 5
    file="$2" ;;
  *) exit 6;;
esac
case "$file" in
  /*) ;;
  *) exit 7;;
esac
if grep -q broken "$file"; then
  printf '{"file":"%s","line":2,"error":"Invalid token\\nnear input"}\n' "$file"
  exit 1
fi
test -f "$file" || exit 8
printf '{"ok":true,"file":"%s"}\n' "$file"
`

func TestCheckViewsCLI(t *testing.T) {
	root, core := checkFixtureDir(t)
	checkFixtureFile(t, filepath.Join(core, "build.debug", "movian-analyze"), checkAnalyzerFixture, 0700)
	for path, body := range map[string]string{
		"views/menu.view": "valid", "views/nested/view with spaces.view": "broken",
		"views/test/not checked.view": "broken", "views/node_modules/not checked.view": "broken",
		"top.view": "broken", "views/not js.js": "broken",
	} {
		checkFixtureFile(t, filepath.Join(root, path), body, 0600)
	}
	out, errs := cli(t, 1, "check", "views")
	want := filepath.Join(root, "views/menu.view") + ": OK\n" +
		filepath.Join(root, "views/nested/view with spaces.view") + `:2: Invalid token\nnear input` + "\n"
	if out != want || errs != "" {
		t.Fatalf("stdout=%q want=%q stderr=%q", out, want, errs)
	}
	t.Setenv("MOVIAN_CORE", filepath.Join(root, "not the core"))
	t.Setenv("CHECK_FIXTURE_SKIN", filepath.Join(root, "override"))
	out, errs = cli(t, 0, "check", "views", "--core", core, "--skin", "override", "views/menu.view")
	if out != filepath.Join(root, "views/menu.view")+": OK\n" || errs != "" {
		t.Fatalf("explicit view/skin: stdout=%q stderr=%q", out, errs)
	}
}

func TestCheckJSCLI(t *testing.T) {
	root, core := checkFixtureDir(t)
	alt := filepath.Join(root, "alternate analyzer")
	checkFixtureFile(t, alt, checkAnalyzerFixture, 0700)
	if err := os.MkdirAll(core, 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		"plugin.json": `{"file":"source/main.js"}`, "source/main.js": "valid",
		"boot.js": "valid", "lib/ok.js": "valid", "lib/sub/ok.js": "valid",
		"vendor/sub/bad.js": "broken", "vendor/test/skip.js": "broken",
		"lib/node_modules/skip.js": "broken", "test/skip.js": "broken",
		"other/ignore.js": "broken", "views/ignore.view": "broken",
	} {
		checkFixtureFile(t, filepath.Join(root, path), body, 0600)
	}
	out, errs := cli(t, 1, "check", "js", "--json", "--analyzer", "alternate analyzer")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	want := []string{"boot.js", "lib/ok.js", "lib/sub/ok.js", "source/main.js", "vendor/sub/bad.js"}
	if len(lines) != len(want) || errs != "" {
		t.Fatalf("stdout=%s stderr=%q", out, errs)
	}
	for i, line := range lines {
		var record checkRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		bad := i == len(want)-1
		if record.File != filepath.Join(root, want[i]) || record.OK == bad ||
			(bad && (record.Line != 2 || record.Error != "Invalid token\nnear input")) {
			t.Fatalf("unexpected record: %+v", record)
		}
	}
	// Manifest entry should not duplicate a matching root glob.
	checkFixtureFile(t, filepath.Join(root, "plugin.json"), `{"file":"./boot.js"}`, 0600)
	out, _ = cli(t, 1, "check", "js", "--analyzer", alt)
	if strings.Count(out, "boot.js: OK") != 1 {
		t.Fatal(out)
	}
}

func TestCheckUsageAndMissingAnalyzer(t *testing.T) {
	root, core := checkFixtureDir(t)
	cli(t, 0, "check", "--help")
	cli(t, 2, "check")
	cli(t, 2, "check", "all")
	out, errs := cli(t, 2, "check", "js", "a.js")
	if out != "" || !strings.Contains(errs, filepath.Join(core, "build.debug", "movian-analyze")) || !strings.Contains(errs, "--analyzer FILE") {
		t.Fatalf("stdout=%q stderr=%q", out, errs)
	}
	if err := os.MkdirAll(core, 0700); err != nil {
		t.Fatal(err)
	}
	alt := filepath.Join(root, "analyzer")
	checkFixtureFile(t, alt, checkAnalyzerFixture, 0700)
	_, errs = cli(t, 2, "check", "js", "--analyzer", alt, "oops.view")
	if !strings.Contains(errs, "expected a .js file") {
		t.Fatal(errs)
	}
	checkFixtureFile(t, filepath.Join(root, "plugin.json"), `{"file":"../not a plugin.js"}`, 0600)
	_, errs = cli(t, 2, "check", "js", "--analyzer", alt)
	if !strings.Contains(errs, "plugin.json file must be a relative .js path") {
		t.Fatal(errs)
	}
}
