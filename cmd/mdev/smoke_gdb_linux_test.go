//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestSmokeOwnedFailureCapturesBeforeCleanup(t *testing.T) {
	root, core := t.TempDir(), makeCore(t, "c")
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("MOVIAN_CORE", "")
	t.Setenv("MOVIAN_SMOKES_PATH", "")
	t.Setenv("MDEV_TEST_PREVIEW", "1")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"glwskins", "res"} {
		if err := os.MkdirAll(filepath.Join(core, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	worker := lspTestFile(t, filepath.Join(core, "build.debug", "movian"),
		"#!/bin/sh\nMDEV_TEST_ATTACHED=1 exec "+strconv.Quote(self)+" -test.run=^TestDev5NamedFixture$ -- \"$@\"\n", 0700)
	lspTestFile(t, filepath.Join(core, "support", "devtools", "smokes", "ownedfail.json"),
		`{"name":"ownedfail","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"sleep","seconds":0},{"do":"assert_log","must_match":"impossible fixture log line"}]}`, 0600)
	marker := filepath.Join(root, "debugger-started")
	t.Setenv("MDEV_SMOKE_GDB_MARKER", marker)
	gdb := lspTestFile(t, filepath.Join(root, "gdb"), `#!/bin/sh
for arg do
  case "$arg" in
    'python exec('*p=*)
      pid=${arg#*p=}
      pid=${pid%%\\n*}
      kill -0 "$pid" || exit 41
      echo "$pid" >> "$MDEV_SMOKE_GDB_MARKER"
      printf '%s\n' 'Thread 1 (mock)' '#0  fixture_frame ()'
      exit 0;;
  esac
done
exit 42
`, 0700)
	mdev := buildTestMdev(t)
	t.Cleanup(func() {
		for _, name := range []string{"ownedfail", "existing"} {
			_, _ = execNamedFixture(t, mdev, "stop", "--name", name)
		}
	})
	out, err := execNamedFixture(t, mdev, "smoke", "run", "ownedfail", "--name", "ownedfail", "--core", core, "--gdb", gdb)
	if err == nil {
		t.Fatalf("failing smoke returned success: %s", out)
	}
	b := smokeReadFixtureBundle(t, string(out))
	trace, traceErr := os.ReadFile(b.Capture.DumpPath)
	if b.ExitCode != 1 || !b.OwnedByRun || b.FinalAlive == nil || *b.FinalAlive ||
		b.Capture.Status != "success" || traceErr != nil || !strings.Contains(string(trace), "fixture_frame") ||
		b.Capture.FrameCount != 1 || b.RuntimeLog == "" || b.Cleanup != "owned cleanup completed" {
		t.Fatalf("did not retain real stack evidence before authorized cleanup: %+v, stderr=%s, trace=%s (%v)", b, out, trace, traceErr)
	}
	mark, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(mark)) != strconv.Itoa(b.Capture.PID) {
		t.Fatalf("fake debugger did not observe the exact live owned PID: %q, %v", mark, err)
	}

	if out, err := execNamedFixture(t, mdev, "run", "--name", "existing", "--binary", worker); err != nil {
		t.Fatalf("start fixture: %v: %s", err, out)
	}
	out, err = execNamedFixture(t, mdev, "smoke", "run", "ownedfail", "--name", "existing", "--core", core, "--gdb", gdb)
	if err == nil {
		t.Fatalf("existing failing smoke returned success: %s", out)
	}
	b = smokeReadFixtureBundle(t, string(out))
	if b.Capture.Status != "skipped" || b.OwnedByRun || b.FinalAlive == nil || !*b.FinalAlive {
		t.Fatalf("existing session was attached or stopped: %+v", b)
	}
	got, err := os.ReadFile(marker)
	if err != nil || string(got) != string(mark) {
		t.Fatalf("existing session unexpectedly triggered reactive GDB: %q, %v", got, err)
	}
}

func TestGDBCaptureMissingDebuggerDoesNotStartInferior(t *testing.T) {
	root, core := t.TempDir(), makeCore(t, "c")
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	marker := filepath.Join(root, "inferior-started")
	t.Setenv("MDEV_GDB_TEST_MARKER", marker)
	for _, path := range []string{"glwskins", "res"} {
		if err := os.MkdirAll(filepath.Join(core, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	worker := lspTestFile(t, filepath.Join(core, "build.debug", "movian"),
		"#!/bin/sh\n: > \"$MDEV_GDB_TEST_MARKER\"\nexit 41\n", 0700)
	lspTestFile(t, filepath.Join(core, "support", "devtools", "gdb", "inventory.json"), "{}", 0600)
	mdev := buildTestMdev(t)
	out, err := execNamedFixture(t, mdev, "gdb", "capture", "--name", "gdbmissing", "--core", core, "--binary", worker,
		"--gdb", filepath.Join(root, "missing-debugger"))
	if err == nil || !strings.Contains(string(out), "install gdb or pass --gdb") {
		t.Fatalf("missing debugger failed without actionable dependency error: %v, %s", err, out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("inferior was started without GDB: %v", err)
	}
	if live, err := smokeNamedLive("gdbmissing"); err != nil || live {
		t.Fatalf("failed collector left a live lease: %v %v", live, err)
	}
}
