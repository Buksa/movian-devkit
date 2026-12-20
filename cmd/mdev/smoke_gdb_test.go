package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	s := httptest.NewServer(http.HandlerFunc(fixture))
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
	code, _ := runSmokeCommand(context.Background(), []string{"smoke", "run", "remotefail", "--dir", root, "--config", config, "--target", "tv", "--json"}, &out, &errs)
	if code != 1 || !json.Valid(out.Bytes()) {
		t.Fatalf("failure command contract changed: code=%d out=%s errs=%s", code, out.String(), errs.String())
	}
	b := smokeReadFixtureBundle(t, errs.String())
	if b.Capture.Status != "skipped" || b.Capture.DumpPath != "" || b.OwnedByRun || b.FinalAlive != nil || len(b.Steps) != 1 || b.Steps[0].OK {
		t.Fatalf("configured targets must never acquire a debugger PID: %+v", b)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("configured target started GDB: %v", err)
	}
}
