package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGDBScenarioStartupDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"port", "HTTP port discovery: no port in runtime log or owned listener probe"},
		{"frame", "/ui/width: response has no positive frame width"},
		{"route", "HTTP startup navigation: response URL does not match the startup route"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, core, binary, debugger := makeCollectorSupervisorFixture(t, "readiness")
			ops := ctx.Value(runtimeCollectorFixtureKey{}).(runtimeCollectorFixtureOps)
			supervisor := ops.supervisor
			ops.supervisor = func(path string, args []string) *exec.Cmd {
				args = append([]string(nil), args...)
				for i := 0; i+1 < len(args); i++ {
					if args[i] == "--ready-timeout" {
						args[i+1] = "2s"
					}
				}
				return supervisor(path, args)
			}
			ctx = context.WithValue(ctx, runtimeCollectorFixtureKey{}, ops)
			gate := filepath.Join(t.TempDir(), "gate")
			t.Setenv("MDEV_TEST_FRAME_GATE", gate)
			switch tc.name {
			case "port":
				if err := os.WriteFile(binary, []byte("#!/bin/sh\nexec sleep 60\n"), 0700); err != nil {
					t.Fatal(err)
				}
			case "route":
				namedFixtureMarker(t, gate+".frame")
			}

			var probes []collectorProbe
			for _, symbol := range []string{"main_init", "app_shutdown", "shutdown_eject", "arch_exit"} {
				probes = append(probes, collectorProbe{Symbol: symbol, Category: "core-init"})
			}
			for i, category := range strings.Split(gdbScenarioCategories, ",") {
				probes = append(probes, collectorProbe{Symbol: fmt.Sprintf("fixture_%d", i), Category: category})
			}
			raw, err := json.Marshal(map[string]any{"schemaVersion": 2, "entries": probes})
			if err != nil {
				t.Fatal(err)
			}
			lifecycle := filepath.Join(core, "support", "devtools", "lifecycle")
			lspTestFile(t, filepath.Join(lifecycle, "inventory.json"), string(raw), 0600)
			lspTestFile(t, filepath.Join(lifecycle, "lifecycle_test_plugin", "plugin.json"), `{"id":"readiness-fixture","type":"javascript"}`, 0600)
			const name = "startup-diagnostics"
			var out, errs bytes.Buffer
			rc := runGDBScenario(ctx, []string{"s3", "--name", name, "--core", core, "--binary", binary, "--gdb", debugger, "--timeout", "12s"}, &out, &errs)
			dir, err := runtimeNamedDir(name, false)
			if err != nil {
				t.Fatal(err)
			}
			state, err := runtimeNamedRead(dir)
			if err != nil || state.Ready || !state.Started || state.CollectorDir == "" || (state.Port == 0) != (tc.name == "port") {
				t.Fatalf("unexpected startup fixture state: ready=%v started=%v port=%v: %v", state.Ready, state.Started, state.Port, err)
			}
			log := errs.String()
			match := regexp.MustCompile(`UI readiness was not verified after ([0-9.ms]+s)`).FindStringSubmatch(log)
			if len(match) != 2 {
				t.Fatalf("missing elapsed readiness diagnostic: %s", log)
			}
			elapsed, err := time.ParseDuration(match[1])
			if err != nil || elapsed < time.Second || elapsed > 4*time.Second {
				t.Fatalf("unexpected elapsed readiness time: %s (%v)", match[1], err)
			}
			for _, want := range []string{tc.want, fmt.Sprintf("(port=%d)", state.Port), "runtime log: " + strconv.Quote(state.Log),
				"collector log: " + strconv.Quote(filepath.Join(state.CollectorDir, "events.jsonl")), "collector-owned session did not reach verified UI readiness"} {
				if !strings.Contains(log, want) {
					t.Errorf("missing %q in %s", want, log)
				}
			}
			if rc != 2 || out.Len() != 0 || strings.Contains(log, state.Witness) {
				t.Fatalf("expected refusal without public receipt or witness: rc=%d, stdout=%q", rc, out.String())
			}
			if live, err := smokeNamedLive(name); err != nil || live {
				t.Fatalf("failed collector startup left a live session: %v %v", live, err)
			}
		})
	}
}
