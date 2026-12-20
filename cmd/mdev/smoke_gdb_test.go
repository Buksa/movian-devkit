package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func smokeReadFixtureBundle(t *testing.T, output string) smokeFailureBundle {
	t.Helper()
	const label = "mdev smoke: retained failure bundle: "
	_, rest, ok := strings.Cut(output, label)
	if !ok {
		t.Fatalf("no retained failure bundle in %s", output)
	}
	dir, _, _ := strings.Cut(rest, "\n")
	dir = strings.TrimSpace(dir)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	data, err := os.ReadFile(filepath.Join(dir, "failure.json"))
	if err != nil {
		t.Fatal(err)
	}
	var b smokeFailureBundle
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSmokeConfiguredFailureDoesNotLaunchDebugger(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/global/glw/width") || strings.HasSuffix(r.URL.Path, "/model/loading") {
			t.Error("unexpected diagnostic HTTP request after configured run failed")
		}
		fixture(w, r)
	}))
	defer s.Close()
	root := t.TempDir()
	t.Setenv("MOVIAN_CORE", "")
	t.Setenv("MOVIAN_SMOKES_PATH", "")
	t.Setenv("PATH", root)
	marker := filepath.Join(root, "debugger-started")
	lspTestFile(t, filepath.Join(root, "gdb"), "#!/bin/sh\n: > "+marker+"\nexit 99\n", 0700)
	lspTestFile(t, filepath.Join(root, "remotefail.json"), `{"name":"remotefail","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"assert_prop","path":"global/navigators/current/currentpage/model/type","equals":"not-home"}]}`, 0600)
	config := configFile(t, target{Runtime: "movian-go", URL: s.URL, ExpectedProperties: map[string]string{"global/navigators/current/currentpage/model/type": "home"}})
	var out, errs bytes.Buffer
	dest := t.TempDir()
	code, _ := runSmokeCommand(context.Background(), []string{"smoke", "run", "remotefail", "--dir", root, "--config", config, "--target", "tv", "--out-dir", dest, "--json"}, &out, &errs)
	if code != 1 || !json.Valid(out.Bytes()) {
		t.Fatalf("failure command contract changed: code=%d out=%s errs=%s", code, out.String(), errs.String())
	}
	b := smokeReadFixtureBundle(t, errs.String())
	if filepath.Dir(b.Dir) != dest || len(b.State) != 0 || b.Capture.Status != "skipped" || b.Capture.DumpPath != "" || b.OwnedByRun || b.FinalAlive != nil || len(b.Steps) != 1 || b.Steps[0].OK {
		t.Fatalf("configured targets must never acquire a debugger PID: %+v", b)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("configured target started GDB: %v", err)
	}
}

func TestSmokeExistingCollectorIsNotSignalled(t *testing.T) {
	var log bytes.Buffer
	called := false
	r := smokeCollectFailure(&log, attachedTarget{}, smokeDiagnosticTarget{
		gdb:    gdbWedgeTarget{Collector: true, PID: 31337},
		verify: func() error { return nil },
	}, false, t.TempDir(), "", nil, "existing named collector", func(context.Context, string, string, gdbWedgeTarget) gdbWedgeResult {
		called = true
		return gdbWedgeResult{Status: "would-signal"}
	})
	if r == nil || called || r.Capture.Status != "skipped" ||
		!strings.Contains(r.Capture.Detail, "existing session") {
		t.Fatalf("existing collector entered debugger capture: called=%t bundle=%+v errors=%s", called, r, log.String())
	}
}

func TestSmokePreflightRetainsBundleUnderOutDir(t *testing.T) {
	var out, errs bytes.Buffer
	root, dest := t.TempDir(), t.TempDir()
	lspTestFile(t, filepath.Join(root, "fixture.json"), `{"name":"fixture","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"sleep","seconds":0}]}`, 0600)
	code, _ := runSmokeCommand(context.Background(), []string{"smoke", "run", "missing-scenario",
		"--dir", root, "--name", "fixture", "--out-dir", dest}, &out, &errs)
	if code != 2 {
		t.Fatalf("expected configuration failure: %d %s", code, errs.String())
	}
	b := smokeReadFixtureBundle(t, errs.String())
	if filepath.Dir(b.Dir) != dest || b.OwnedByRun || len(b.Steps) != 0 || !strings.Contains(b.Reason, "unknown smoke") {
		t.Fatalf("preflight failure was not retained under --out-dir: %+v", b)
	}
}

func TestGDBCaptureCannotDisableCollector(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("capture launches only on Linux")
	}
	for _, flag := range []string{"--gdb-collector=false", "-gdb-collector=false"} {
		var out, errs bytes.Buffer
		code := runGDBCommand(context.Background(), []string{"capture", flag}, &out, &errs)
		if code != 2 || !strings.Contains(errs.String(), "capture always uses the GDB collector") {
			t.Fatalf("capture accepted an option that disables collection: %d %s", code, errs.String())
		}
	}
}
