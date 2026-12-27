package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGDBOwnedDisplayEnvironment(t *testing.T) {
	for _, command := range []string{"capture", "s3", "s4"} {
		t.Run(command, func(t *testing.T) {
			for _, mode := range []string{"explicit", "ambient", "agent", "allowed", "agent-explicit", "agent-inherited"} {
				explicit := mode == "explicit"
				t.Run(mode, func(t *testing.T) {
					ctx, core, binary, debugger := makeCollectorSupervisorFixture(t, "display")
					want := setAmbientDisplay(t, ":0")
					if explicit {
						want = isolatedDisplay(":194")
					}
					if mode != "explicit" && mode != "ambient" {
						t.Setenv("AI_AGENT", "fixture")
					}
					private := ""
					switch mode {
					case "agent":
						t.Setenv("DISPLAY", fakeDesktop(t))
					case "agent-explicit", "agent-inherited":
						private = fakeXvfb(t)
						want = isolatedDisplay(private)
					}
					if mode == "agent-inherited" {
						t.Setenv("DISPLAY", private)
					}
					script, err := os.ReadFile(binary)
					if err != nil {
						t.Fatal(err)
					}
					t.Setenv("MDEV_TEST_DISPLAY_REPORT", filepath.Join(os.Getenv("MDEV_COLLECTOR_FIXTURE"), "child-display"))
					lspTestFile(t, binary, strings.Replace(string(script), "#!/bin/sh\n", "#!/bin/sh\n"+runtimeFixtureDisplayReport, 1), 0700)

					args := []string{"capture"}
					if command != "capture" {
						args = []string{"scenario", command, "--timeout", "12s"}
						// A synthetic inventory exercises the real scenario launch.
						probes := []collectorProbe{
							{Symbol: "main_init", Category: "core-init"},
							{Symbol: "app_shutdown", Category: "core-init"},
							{Symbol: "shutdown_eject", Category: "core-init"},
							{Symbol: "arch_exit", Category: "core-init"},
						}
						for _, cat := range strings.Split(gdbScenarioCategories, ",") {
							probes = append(probes, collectorProbe{Symbol: "fixture_" + strings.ReplaceAll(cat, "-", "_"), Category: cat})
						}
						raw, err := json.Marshal(map[string]any{"schemaVersion": 2, "entries": probes})
						if err != nil {
							t.Fatal(err)
						}
						dir := filepath.Join(core, "support", "devtools", "gdb")
						lspTestFile(t, filepath.Join(dir, "inventory.json"), string(raw), 0600)
						lspTestFile(t, filepath.Join(dir, "lifecycle_test_plugin", "plugin.json"), `{"id":"display-fixture","type":"javascript"}`, 0600)
					} else {
						args = append(args, "--no-preview-helper", "--ready-timeout", "12s")
					}
					args = append(args, "--name", "display-test", "--core", core, "--binary", binary, "--gdb", debugger)
					if explicit {
						// This also exercises new-only inventory lookup through
						// the run guard and the collector, and the S3 plugin lookup.
						devtools := filepath.Join(core, "support", "devtools")
						if err := os.Rename(filepath.Join(devtools, "gdb"), filepath.Join(devtools, "lifecycle")); err != nil {
							t.Fatal(err)
						}
						args = append(args, "--display", ":194")
					}
					switch mode {
					case "allowed":
						args = append(args, "--allow-desktop")
					case "agent-explicit":
						args = append(args, "--display", private)
					}
					t.Cleanup(func() {
						if live, _ := smokeNamedLive("display-test"); live {
							stop, cancel := context.WithTimeout(context.Background(), 3*time.Second)
							defer cancel()
							_ = runRuntimeSessionWithReceipt(stop, []string{"stop", "--name", "display-test"}, io.Discard, io.Discard, nil)
						}
					})
					var out, errs bytes.Buffer
					rc := runGDBCommand(ctx, args, &out, &errs)
					if mode == "agent" {
						child := filepath.Join(os.Getenv("MDEV_COLLECTOR_FIXTURE"), "child-display")
						if _, err := os.Stat(child); rc == 0 || !os.IsNotExist(err) || !strings.Contains(errs.String(), "refusing to start a player on the desktop") {
							t.Fatalf("not refused: %d %v: %s", rc, err, errs.String())
						}
						return
					}
					if command == "capture" {
						if rc != 0 {
							t.Fatalf("fixture capture failed: %d: %s", rc, errs.String())
						}
					} else if rc != 1 || !strings.Contains(errs.String(), "exact debugger/inferior/tracer relationship") {
						t.Fatalf("scenario should reach its real tracer guard, then reject the fake debugger: %d: %s / %s", rc, errs.String(), out.String())
					}
					if got := string(collectorSupervisorFixtureFile(t, "child-display")); got != want {
						t.Fatalf("inferior child display = %q; want %q", got, want)
					}
				})
			}
		})
	}
}
