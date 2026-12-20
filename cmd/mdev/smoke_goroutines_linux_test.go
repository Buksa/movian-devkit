//go:build linux

package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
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

func TestSmokeGoroutineRuntimeFixture(t *testing.T) {
	if os.Getenv("MDEV_GOROUTINE_TEST_RUNTIME") != "1" {
		return
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fmt.Printf("http-server: Listening on port %d\n", l.Addr().(*net.TCPAddr).Port)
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
		case navURLPath:
			fixtureValue(w, "url", "page:home")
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
