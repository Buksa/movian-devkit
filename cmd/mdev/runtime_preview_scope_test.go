//go:build unix

package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestDev9NamedPreview(t *testing.T) {
	mdev := buildTestMdev(t)
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("XDG_CONFIG_HOME", d)
	t.Setenv("MDEV_TEST_PREVIEW", "1")
	worker := filepath.Join(d, "movian")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(worker, []byte("#!/bin/sh\nMDEV_TEST_ATTACHED=1 exec "+strconv.Quote(self)+" -test.run=^TestDev5NamedFixture$ -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	core := makeCore(t, "c")
	helper := filepath.Join(core, "support", "devtools", "viewpreview")
	plugin := filepath.Join(d, "plugin")
	plugin2 := filepath.Join(d, "other-project")
	for _, path := range []string{filepath.Join(plugin, "views"), plugin2, helper, filepath.Join(core, "res"), filepath.Join(core, "glwskins")} {
		if err = os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(helper, "plugin.json"), `{"id":"devtools_viewpreview","type":"ecmascript","file":"viewpreview.js"}`)
	write(filepath.Join(helper, "viewpreview.js"), "// Fixture stand-in")
	view := filepath.Join(plugin2, `a "quoted".view`)
	write(view, "fixture view")
	outside := filepath.Join(d, "outside.view")
	write(outside, "outside")
	escape := filepath.Join(plugin2, "escape.view")
	if err = os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(plugin, "data.json")
	write(fixture, `{"metadata":{"title":"Scoped preview"}}`)

	run := func(args ...string) string {
		t.Helper()
		out, err := execNamedFixture(t, mdev, args...)
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	fail := func(want string, args ...string) {
		t.Helper()
		out, err := execNamedFixture(t, mdev, args...)
		if err == nil || !strings.Contains(string(out), want) {
			t.Fatalf("%v: want %q: %v %s", args, want, err, out)
		}
	}
	cfg := configFile(t, target{Runtime: "movian-go", Binary: worker})
	for _, test := range []struct {
		name      string
		args      []string
		hasHelper bool
	}{
		{"automatic", []string{"--binary", worker, "--core", core}, true},
		{"no-duplicate", []string{"--binary", worker, "--core", core, "-p", helper}, true},
		{"opt-out", []string{"--binary", worker, "--core", core, "--no-preview-helper"}, false},
		{"go", []string{"--config", cfg, "--target", "tv"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			defer func() { _, _ = execNamedFixture(t, mdev, "stop", "--name", test.name) }()
			args := append([]string{"run", "--name", test.name, "-p", plugin, "-p", plugin2}, test.args...)
			receipt := run(args...)
			var state runtimeNamedState
			if err := json.Unmarshal([]byte(receipt), &state); err != nil || !state.Ready {
				t.Fatalf("startup: %s %v", receipt, err)
			}
			log, err := os.ReadFile(state.Log)
			if err != nil {
				t.Fatal(err)
			}
			helper, _ := filepath.EvalSymlinks(helper)
			want := 0
			if test.hasHelper {
				want = 1
			}
			if count := strings.Count(string(log), "fixture loaded -p "+helper+"\n"); count != want {
				t.Fatalf("helper launch count %d, want %d:\n%s", count, want, log)
			}
			if test.name == "go" {
				fail("unavailable on Movian Go", "preview", "--name", test.name, view)
			}
			if test.name == "opt-out" {
				fail("no viewpreview helper", "preview", "--name", test.name, view)
			}
			if test.name == "automatic" {
				for _, p := range []string{outside, escape} {
					fail("outside this session's dev plugin directories", "preview", "--name", test.name, p)
				}
				fail("outside this session's dev plugin directories", "preview", "--name", test.name, "--fixture", outside, view)
				run("preview", "--name", test.name, "--fixture", fixture, view)
				staged, err := filepath.Glob(filepath.Join(state.Profile, "plugins", previewStorageID, "mdev-preview-*"))
				if err != nil || len(staged) != 1 {
					t.Fatalf("staging not isolated: %v %v", staged, err)
				}
				run("stop", "--name", test.name)
				if _, err := os.Stat(staged[0]); !os.IsNotExist(err) {
					t.Fatalf("did not clean staging: %v", err)
				}
			}
		})
	}
}

// A socket-level fixture, not a substitute for a live M7 run. Enforces
// the C helper's raw storage prefix and checks the real wrapper payload.
func dev9FixtureRender(t *testing.T, w http.ResponseWriter, route, profile string) string {
	t.Helper()
	fail := func(err any) string {
		t.Error(err)
		http.Error(w, "invalid preview request", http.StatusBadRequest)
		return ""
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(route, "viewpreview:show:"))
	if err != nil {
		return fail(err)
	}
	var cfg map[string]string
	if err := json.Unmarshal(b, &cfg); err != nil {
		return fail(err)
	}
	storage := filepath.Join(profile, "plugins", previewStorageID) + string(os.PathSeparator)
	for _, key := range []string{"view", "fixture"} {
		if !strings.HasPrefix(cfg[key], storage) {
			return fail("not inside helper ACL: " + cfg[key])
		}
	}
	wrapper, err := os.ReadFile(cfg["view"])
	if err != nil {
		return fail(err)
	}
	url, err := strconv.Unquote(strings.TrimSpace(strings.TrimPrefix(string(wrapper), "#include ")))
	if err != nil || !strings.HasSuffix(url, `/other-project/a "quoted".view`) ||
		!strings.HasPrefix(url, "file://") {
		return fail("unexpected wrapper: " + string(wrapper))
	}
	data, err := os.ReadFile(cfg["fixture"])
	if err != nil || !json.Valid(data) {
		return fail("fixture unreadable in helper storage")
	}
	fmt.Println("viewpreview: showing " + cfg["view"] + " fixture=" + cfg["fixture"])
	w.WriteHeader(http.StatusFound)
	return cfg["view"]
}
