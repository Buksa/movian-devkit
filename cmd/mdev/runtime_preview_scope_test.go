//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDev10NamedPreview(t *testing.T) {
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

	cfg := configFile(t, target{Runtime: "movian-go", Binary: worker})
	// An unusable configured path must not be selected when --binary overrides it.
	override := configFile(t, target{Runtime: "movian-go", Binary: filepath.Join(d, "not-the-fixture")})
	smokes := filepath.Join(d, "smokes")
	lspTestFile(t, filepath.Join(smokes, "navigation.json"), `{"name":"navigation","describe":"Go direct route without a C trace","needs":{"plugin":null,"binary":"build.debug/movian"},"steps":[{"do":"open","url":"page:go-fixture"}]}`, 0600)
	for _, test := range []struct {
		name       string
		args       []string
		helperMode string
	}{
		{"automatic", []string{"--binary", worker, "--core", "none"}, "embedded"},
		{"no-duplicate", []string{"--binary", worker, "--core", core, "-p", helper}, "explicit"},
		{"explicit-opt-out", []string{"--binary", worker, "--core", core, "--no-preview-helper", "-p", helper}, "explicit"},
		{"opt-out", []string{"--binary", worker, "--core", core, "--no-preview-helper"}, ""},
		{"go", []string{"--config", cfg, "--target", "tv"}, "embedded"},
		{"go-explicit", []string{"--config", cfg, "--target", "tv", "-p", helper}, "explicit"},
		{"go-binary-runtime", []string{"--binary", worker, "--runtime", "movian-go"}, "embedded"},
		{"go-binary-target", []string{"--config", override, "--target", "tv", "--binary", worker}, "embedded"},
	} {
		t.Run(test.name, func(t *testing.T) {
			runCLI := func(args ...string) string {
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
			goRuntime := strings.HasPrefix(test.name, "go")
			goBinary := strings.HasPrefix(test.name, "go-binary")
			t.Setenv("MDEV_TEST_PREVIEW_GO", strconv.FormatBool(goRuntime && test.helperMode == "embedded"))
			t.Setenv("MDEV_TEST_SMOKE_GO_ROUTE", strconv.FormatBool(goBinary))
			t.Cleanup(func() { _, _ = execNamedFixture(t, mdev, "stop", "--name", test.name) })
			args := append([]string{"run", "--name", test.name, "-p", plugin, "-p", plugin2}, test.args...)
			receipt := runCLI(args...)
			var state runtimeNamedState
			if err := json.Unmarshal([]byte(receipt), &state); err != nil || !state.Ready {
				t.Fatalf("startup: %s %v", receipt, err)
			}
			if state.MovianGo != goRuntime {
				t.Errorf("run identity: MovianGo=%t, want %t", state.MovianGo, goRuntime)
			}
			persisted := runCLI("session", "--name", test.name)
			if err := json.Unmarshal([]byte(persisted), &state); err != nil || state.MovianGo != goRuntime {
				t.Errorf("saved session identity: %s (%v)", persisted, err)
			}
			if goBinary {
				t.Run("smoke-direct-transition", func(t *testing.T) {
					// The fixture changes URL without emitting C's Opening line.
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					var out, errs bytes.Buffer
					args := []string{"smoke", "run", "navigation", "--name", test.name, "--dir", smokes, "--allow-ui-actions"}
					if code := run(ctx, args, nil, &out, &errs); code != 0 || !strings.Contains(out.String(), "route, title and loading verified") {
						t.Fatalf("Go smoke transition exited %d: %s (%s)", code, &out, &errs)
					}
				})
			}
			log, err := os.ReadFile(state.Log)
			if err != nil {
				t.Fatal(err)
			}
			embedded := filepath.Join(filepath.Dir(state.Profile), "cache", "viewpreview")
			paths := map[string]string{"explicit": helper, "embedded": embedded}
			for mode, path := range paths {
				want := 0
				if mode == test.helperMode {
					want = 1
				}
				if count := strings.Count(string(log), "fixture loaded -p "+path+"\n"); count != want {
					t.Fatalf("%s helper launch count %d, want %d:\n%s", mode, count, want, log)
				}
			}
			if test.helperMode == "embedded" {
				for _, path := range []string{"plugin.json", "viewpreview.js", "views/error.view"} {
					got, err := os.ReadFile(filepath.Join(embedded, path))
					want, embedErr := embeddedPreviewHelper.ReadFile("viewpreview/" + path)
					if err != nil || embedErr != nil || string(got) != string(want) {
						t.Fatalf("embedded asset %s not extracted: %v %v", path, err, embedErr)
					}
				}
			}
			if test.name == "opt-out" {
				fail("no viewpreview helper", "preview", "--name", test.name, view)
			}
			if test.name == "automatic" || strings.HasPrefix(test.name, "go") {
				for _, p := range []string{outside, escape} {
					fail("outside this session's dev plugin directories", "preview", "--name", test.name, p)
				}
				fail("outside this session's dev plugin directories", "preview", "--name", test.name, "--fixture", outside, view)
				runCLI("preview", "--name", test.name, "--fixture", fixture, view)
				staged, err := filepath.Glob(filepath.Join(state.Profile, "plugins", previewStorageID, "mdev-preview-*"))
				if err != nil || len(staged) != 1 {
					t.Fatalf("staging not isolated: %v %v", staged, err)
				}
				renders := func() []string {
					t.Helper()
					dirs, err := filepath.Glob(filepath.Join(staged[0], "render-*"))
					if err != nil || len(dirs) != 1 {
						t.Fatalf("expected one active render: %v %v", dirs, err)
					}
					return dirs
				}
				first := renders()[0]
				lock, err := runtimeLockPreviewStage(staged[0])
				if err != nil {
					t.Fatal(err)
				}
				fail("another preview is running", "preview", "--name", test.name, "--fixture", fixture, view)
				lock.Close()
				fail("outside this session's dev plugin directories", "preview", "--name", test.name, "--fixture", outside, view)
				if latest := renders()[0]; latest != first {
					t.Fatalf("failed preview replaced the active render")
				}
				runCLI("preview", "--name", test.name, "--fixture", fixture, view)
				if latest := renders()[0]; latest == first {
					t.Fatalf("render not replaced")
				}
				runCLI("stop", "--name", test.name)
				if _, err := os.Stat(staged[0]); !os.IsNotExist(err) {
					t.Fatalf("did not clean staging: %v", err)
				}
			}
		})
	}
}

// A socket-level fixture, not a substitute for a live M7 run. Enforces
// the raw C or file:// Go storage prefix and checks the wrapper payload.
func dev10FixtureRender(t *testing.T, w http.ResponseWriter, route, profile string) string {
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
	urlStorage := os.Getenv("MDEV_TEST_PREVIEW_GO") == "true"
	if urlStorage {
		storage = runtimePreviewPath(storage)
	}
	localPath := func(p string) string {
		if urlStorage {
			return strings.TrimPrefix(p, "file://")
		}
		return p
	}
	for _, key := range []string{"view", "fixture"} {
		if !strings.HasPrefix(cfg[key], storage) {
			return fail("not inside helper ACL: " + cfg[key])
		}
	}
	wrapper, err := os.ReadFile(localPath(cfg["view"]))
	if err != nil {
		return fail(err)
	}
	url, err := strconv.Unquote(strings.TrimSpace(strings.TrimPrefix(string(wrapper), "#include ")))
	if err != nil || !strings.HasSuffix(url, `/other-project/a "quoted".view`) ||
		!strings.HasPrefix(url, "file://") {
		return fail("unexpected wrapper: " + string(wrapper))
	}
	data, err := os.ReadFile(localPath(cfg["fixture"]))
	if err != nil || !json.Valid(data) {
		return fail("fixture unreadable in helper storage")
	}
	fmt.Println("viewpreview: showing " + cfg["view"] + " fixture=" + cfg["fixture"])
	w.WriteHeader(http.StatusFound)
	return cfg["view"]
}

func TestDev10PreviewFlagUsage(t *testing.T) {
	out, err := exec.Command(buildTestMdev(t), "preview", "--name", "dev", "views/test.view", "--fixture", "test.json").CombinedOutput()
	var status *exec.ExitError
	if !errors.As(err, &status) || status.ExitCode() != 2 || !strings.Contains(string(out), "put flags before VIEW") {
		t.Fatalf("expected exit 2 with usage, got %v: %s", err, out)
	}
}
