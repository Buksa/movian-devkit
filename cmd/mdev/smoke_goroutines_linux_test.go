//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSmokeGoroutineOwnedRuntimeCLI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("MOVIAN_CORE", "")
	t.Setenv("MOVIAN_SMOKES_PATH", "")
	requests := filepath.Join(root, "goroutine-requests")
	t.Setenv("MDEV_GOROUTINE_TEST_REQUESTS", requests)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary := lspTestFile(t, filepath.Join(root, "fixture-runtime"), fmt.Sprintf("#!/bin/sh\nMDEV_GOROUTINE_TEST_RUNTIME=1 exec %s -test.run='^TestSmokeGoroutineRuntimeFixture$' -- \"$@\"\n", strconv.Quote(self)), 0700)
	gdb := lspTestFile(t, filepath.Join(root, "fixture-debugger"), "#!/bin/sh\nexit 77\n", 0700)
	lspTestFile(t, filepath.Join(root, "gofail.json"),
		`{"name":"gofail","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"sleep","seconds":0},{"do":"assert_log","must_match":"fixture must fail this assertion"}]}`, 0600)
	cfg := configFile(t, target{Runtime: "movian-go", Binary: binary})

	mdev := buildTestMdev(t)
	t.Cleanup(func() {
		for _, name := range []string{"gofresh", "goreused", "cfresh"} {
			_, _ = execNamedFixture(t, mdev, "stop", "--name", name)
		}
	})
	smokefail := func(name string, extra ...string) smokeFailureBundle {
		t.Helper()
		args := append([]string{"smoke", "run", "gofail", "--name", name, "--dir", root, "--gdb", gdb}, extra...)
		out, err := execNamedFixture(t, mdev, args...)
		if err == nil {
			t.Fatalf("smoke should fail: %s", out)
		}
		b := smokeReadFixtureBundle(t, string(out))
		if b.ExitCode != 1 || len(b.Steps) != 2 || b.Steps[1].Verb != "assert_log" || b.Steps[1].OK {
			t.Fatalf("smoke failed outside expected assertion: %+v, %s", b, out)
		}
		return b
	}
	b := smokefail("gofresh", "--launch-config", cfg, "--launch-target", "tv")
	raw, err := os.ReadFile(b.Goroutines.DumpPath)
	if !b.OwnedByRun || b.Goroutines.Status != "captured" || err != nil || !strings.Contains(string(raw), "goroutine fixture") ||
		b.Cleanup != "owned cleanup completed" || b.FinalAlive == nil || *b.FinalAlive || b.Capture.Status == "skipped" {
		t.Fatalf("expected separate Go evidence and owned cleanup: %+v, dump = %q (%v)", b, raw, err)
	}

	out, err := execNamedFixture(t, mdev, "run", "--name", "goreused", "--target", "tv", "--config", cfg)
	if err != nil {
		t.Fatalf("start reused fixture: %v, %s", err, out)
	}
	b = smokefail("goreused")
	if b.OwnedByRun || b.Goroutines.Status != "not-applicable" || b.Goroutines.DumpPath != "" || b.FinalAlive == nil || !*b.FinalAlive {
		t.Fatalf("reused Go session got goroutine evidence or was stopped: %+v", b)
	}

	b = smokefail("cfresh", "--binary", binary)
	if !b.OwnedByRun || b.Goroutines.Status != "not-applicable" || b.Goroutines.DumpPath != "" || b.FinalAlive == nil || *b.FinalAlive {
		t.Fatalf("unclassified C-style launch got Go evidence or cleanup failed: %+v", b)
	}
	data, err := os.ReadFile(requests)
	if err != nil || string(data) != "request\n" {
		t.Fatalf("expected exactly one fresh Go diagnostic request: got %q, %v", data, err)
	}
}

func TestSmokeExplicitRuntimeCLI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	binary := smokeDev21Fixture(t, root)
	lspTestFile(t, filepath.Join(root, "routefail.json"), `{"name":"routefail","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"open","url":"page:new"},{"do":"assert_log","must_match":"intentional fixture mismatch"}]}`, 0600)
	debugger := lspTestFile(t, filepath.Join(root, "fake-gdb"), "#!/bin/sh\nexit 77\n", 0700)
	mdev := buildTestMdev(t)
	t.Cleanup(func() { _, _ = execNamedFixture(t, mdev, "stop", "--name", "explicit-go") })
	// Give the negative C trace check time to report its actual failure.
	ctx, cancel := context.WithTimeout(context.Background(), 26*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mdev, "smoke", "run", "routefail", "--name", "explicit-go", "--dir", root,
		"--allow-ui-actions", "--out-dir", root, "--gdb", debugger,
		"--binary", binary, "--runtime", "movian-go", "--core", "none")
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("want only intentional assertion failure, got %v: %s", err, out)
	}
	b := smokeReadFixtureBundle(t, string(out))
	if len(b.Steps) != 2 || !b.Steps[0].OK || b.Steps[0].Detail != "route, title and loading verified" ||
		b.Steps[1].OK || b.Goroutines.Status != "captured" || b.Cleanup != "owned cleanup completed" {
		t.Fatalf("Go transition, failure capture, or cleanup was not verified: %+v", b)
	}
	s, err := runtimeNamedLookup("explicit-go")
	if err != nil || !s.MovianGo || s.LeaseHeld {
		t.Fatalf("saved session should be Go and no longer owned: %+v (%v)", s, err)
	}
}

func TestSmokeRuntimeSelectionGuards(t *testing.T) {
	root := t.TempDir()
	binary := smokeDev21Fixture(t, root)
	cfg := configFile(t, target{Runtime: "movian-go", Binary: binary})
	lspTestFile(t, filepath.Join(root, "guard.json"), `{"name":"guard","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"sleep","seconds":0}]}`, 0600)
	for _, tc := range []struct {
		name, diagnostic string
		args             []string
	}{
		{"empty", "--runtime must be c or movian-go", []string{"--binary", binary, "--runtime="}},
		{"invalid", "--runtime must be c or movian-go", []string{"--binary", binary, "--runtime", "unknown"}},
		{"missing-source", "--runtime requires --binary or --launch-target", []string{"--runtime", "c"}},
		{"conflict", "--runtime conflicts with selected target runtime", []string{"--runtime", "c", "--launch-config", cfg, "--launch-target", "tv"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, diagnostic := cli(t, 2, append([]string{"smoke", "run", "guard", "--name", tc.name, "--dir", root, "--out-dir", root}, tc.args...)...)
			if !strings.HasPrefix(diagnostic, "mdev smoke: "+tc.diagnostic+"\n") {
				t.Fatalf("want %q, got %s", tc.diagnostic, diagnostic)
			}
		})
	}
}

func TestOwnedRuntimeGDBEnvironment(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("MOVIAN_MDEV_ALLOW_GDB", "0")
	binary := smokeDev21Fixture(t, root)
	lspTestFile(t, filepath.Join(root, "ptrace.json"), `{"name":"ptrace","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"assert_prop","path":"global/app/fixtureptrace","equals":1}]}`, 0600)
	lspTestFile(t, filepath.Join(root, "foreign.json"), `{"name":"foreign","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"assert_prop","path":"global/app/fixtureptrace","equals":0}]}`, 0600)
	mdev := buildTestMdev(t)
	t.Cleanup(func() {
		for _, name := range []string{"named-c", "fresh-c", "named-go"} {
			_, _ = execNamedFixture(t, mdev, "stop", "--name", name)
		}
	})
	for _, tc := range []struct{ name, kind, want string }{
		{"named-c", "c", "1"},
		{"named-go", "movian-go", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := execNamedFixture(t, mdev, "run", "--name", tc.name, "--binary", binary, "--runtime", tc.kind, "--core", "none")
			if err != nil {
				t.Fatalf("named launch: %v: %s", err, out)
			}
			out, err = execNamedFixture(t, mdev, "props", "--name", tc.name, "global/app/fixtureptrace")
			var got property
			if err != nil || json.Unmarshal(out, &got) != nil || got.Value != tc.want {
				t.Fatalf("child flag should be %s: %s (%v)", tc.want, out, err)
			}
		})
	}
	t.Run("fresh-c-smoke", func(t *testing.T) {
		debugger := lspTestFile(t, filepath.Join(root, "fake-gdb"), "#!/bin/sh\nexit 77\n", 0700)
		out, err := execNamedFixture(t, mdev, "smoke", "run", "ptrace", "--name", "fresh-c",
			"--dir", root, "--out-dir", root, "--gdb", debugger, "--binary", binary, "--core", "none")
		if err != nil || !strings.Contains(string(out), "property assertion matched") {
			t.Fatalf("owned smoke child must get flag=1: %s (%v)", out, err)
		}
	})
	for _, kind := range []string{"m7", "movian-go"} {
		t.Run("external-attach-"+kind, func(t *testing.T) {
			portFile := filepath.Join(root, "foreign-"+kind+".port")
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			cmd := exec.CommandContext(ctx, binary)
			cmd.Env = append(os.Environ(), "MDEV_DEV21_PORT_FILE="+portFile)
			if err := cmd.Start(); err != nil {
				cancel()
				t.Fatal(err)
			}
			defer func() { cancel(); _ = cmd.Wait() }()
			port := waitForNamedPortFile(t, portFile)
			cfg := configFile(t, target{Runtime: kind, URL: "http://127.0.0.1:" + strconv.Itoa(port), ExpectedProperties: map[string]string{"global/app/fixtureptrace": "0"}})
			out, err := execNamedFixture(t, mdev, "smoke", "run", "foreign", "--dir", root, "--out-dir", root, "--config", cfg, "--target", "tv")
			if err != nil || !strings.Contains(string(out), "property assertion matched") {
				t.Fatalf("independently launched child must keep flag=0: %s (%v)", out, err)
			}
		})
	}
}

func smokeDev21Fixture(t *testing.T, root string) string {
	t.Helper()
	t.Setenv("MOVIAN_CORE", "")
	t.Setenv("MOVIAN_SMOKES_PATH", "")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return lspTestFile(t, filepath.Join(root, "fixture-runtime"), fmt.Sprintf("#!/bin/sh\nMDEV_GOROUTINE_TEST_RUNTIME=1 exec %s -test.run='^TestSmokeGoroutineRuntimeFixture$' -- \"$@\"\n", strconv.Quote(self)), 0700)
}

func TestSmokeGoroutineRuntimeFixture(t *testing.T) {
	if os.Getenv("MDEV_GOROUTINE_TEST_RUNTIME") != "1" {
		return
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	fmt.Printf("http-server: Listening on port %d\n", port)
	if file := os.Getenv("MDEV_DEV21_PORT_FILE"); file != "" {
		if err := os.WriteFile(file, []byte(strconv.Itoa(port)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var opened atomic.Bool
	t.Fatal(http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case smokeGoroutineDumpPath:
			if file := os.Getenv("MDEV_GOROUTINE_TEST_REQUESTS"); file != "" {
				f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if err == nil {
					_, _ = fmt.Fprintln(f, "request")
					_ = f.Close()
				}
			}
			_, _ = io.WriteString(w, "goroutine fixture [running]:\nfixture.stack()\n")
		case "/api/open":
			// Direct Go navigation: transition without C's Opening log.
			opened.Store(true)
			w.WriteHeader(http.StatusFound)
		case navURLPath:
			if opened.Load() {
				fixtureValue(w, "url", "page:new")
			} else {
				fixtureValue(w, "url", "page:home")
			}
		case "/api/prop/" + currentPagePath + "model/loading":
			fixtureValue(w, "loading", "0")
		case "/api/prop/" + currentPagePath + "model/metadata/title":
			fixtureValue(w, "title", "Fixture")
		case "/api/prop/global/app/fixtureptrace":
			fixtureValue(w, "fixtureptrace", os.Getenv("MOVIAN_MDEV_ALLOW_GDB"))
		case "/api/prop/global/userinterfaces":
			fixtureValue(w, "userinterfaces", "directory\n  ui")
		case "/api/prop/global/userinterfaces/ui":
			fixtureValue(w, "ui", "directory\n  width")
		case "/api/prop/global/userinterfaces/ui/width":
			fixtureValue(w, "width", "1280")
		default:
			fixture(w, r)
		}
	})))
}
