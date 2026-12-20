package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
)

func TestGDBScenarioLeavesExistingSessionUntouched(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	core := testLSPCore(t)
	dir, err := runtimeNamedDir("existing", true)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := runtimeNamedAcquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := runtimeNamedSave(dir, runtimeNamedState{Name: "existing", Started: true, Witness: "original"}); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := runGDBScenario(context.Background(), []string{"s4", "--name", "existing", "--core", core}, &out, &errs); code != 2 || !strings.Contains(errs.String(), "existing session left untouched") {
		t.Fatalf("unexpected status %d: %s %s", code, out.String(), errs.String())
	}
	if state, err := runtimeNamedRead(dir); err != nil || state.Witness != "original" {
		t.Fatalf("preexisting session overwritten: %+v %v", state, err)
	}
	if held, err := runtimeNamedLeaseHeld(dir); err != nil || !held {
		t.Fatalf("preexisting session lease disturbed: %v %v", held, err)
	}
}

func TestGDBScenarioPIDWitnessDistinguishesReuse(t *testing.T) {
	pid := os.Getpid()
	birth := namedProcessStart(pid)
	if birth == "" {
		t.Skip("procfs start identity unavailable")
	}
	if gdbScenarioOriginalGone(pid, birth) || !gdbScenarioOriginalGone(pid, "different-birth") || gdbScenarioOriginalGone(pid, "") {
		t.Fatal("missing/reused/exact PID cases not distinguished")
	}
}
