package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGDBScenarioRequiresFreshOrderedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, variant, problem string
	}{
		{"s3", "normal", ""},
		{"s4", "normal", ""},
		{"s3", "startup-reload-only", "missing ordered post-reload probes"},
		{"s3", "unordered-reload", "missing ordered post-reload probes"},
		{"s4", "startup-shutdown-only", "missing ordered shutdown/finalization"},
		{"s4", "wrong-session", "session/sequence mismatch"},
		{"s4", "unbound", "unbound"},
		{"s4", "wrong-pid", "same inferior"},
		{"s4", "inferior-signal", "observed clean exit"},
		{"s4", "debugger-failed", "debugger did not"},
		{"s4", "foreign-debugger-exit", "foreign debugger"},
		{"s4", "eject-fired", "forced eject"},
		{"s4", "missing-collector-final", "missing ordered shutdown/finalization"},
		{"s4", "debugger-still-owns", "waiting for natural"},
		{"s4", "replaced-evidence", "evidence file was replaced"},
		{"s4", "changed-before-action", "session changed before action"},
	} {
		t.Run(tc.name+"/"+tc.variant, func(t *testing.T) {
			const session = "this-run"
			dir := t.TempDir()
			path := filepath.Join(dir, "events.jsonl")
			type record = map[string]any
			var seq int
			appendEvents := func(rows ...record) {
				t.Helper()
				f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				for _, row := range rows {
					seq++
					row["seq"] = seq
					if row["sessionId"] == nil {
						row["sessionId"] = session
					}
					if err := json.NewEncoder(f).Encode(row); err != nil {
						t.Fatal(err)
					}
				}
			}
			enter := func(symbol string) record { return record{"event": "enter", "symbol": symbol} }
			all := append(append(append([]string{}, gdbScenarioStartup...), gdbScenarioReload...), "app_shutdown", "main_fini", "shutdown_eject", "arch_exit")
			armed := all
			if tc.variant == "unbound" {
				armed = armed[:len(armed)-3]
			}
			pid := 33
			if tc.variant == "wrong-pid" {
				pid++
			}
			appendEvents(record{"event": "collector-installed", "armed": armed, "unbound": []string{}, "mandatoryMissing": []string{}},
				record{"event": "inferior-started", "inferiorPid": pid, "gdbPid": 44})
			for _, symbol := range gdbScenarioStartup {
				appendEvents(enter(symbol))
			}
			// Even a complete sequence from before the action is not proof.
			if tc.variant == "startup-reload-only" || tc.variant == "unordered-reload" {
				for _, symbol := range gdbScenarioReload {
					appendEvents(enter(symbol))
				}
			}
			if tc.variant == "startup-shutdown-only" {
				appendEvents(enter("app_shutdown"), enter("main_fini"))
			}

			var trace []string
			exited, cleaned := false, false
			ctx, cancel := context.WithTimeout(context.Background(), 230*time.Millisecond)
			defer cancel()
			checks := 0
			r := gdbScenarioWorkflow(ctx, tc.name, "owned-test", gdbScenarioRun{
				session: session, directory: dir, pid: 33, gdbPID: 44,
				check: func() error {
					checks++
					if checks > 1 && tc.variant == "changed-before-action" {
						return errors.New("session changed before action")
					}
					return nil
				},
				reload: func(context.Context) error {
					trace = append(trace, "reload")
					switch tc.variant {
					case "startup-reload-only":
					case "unordered-reload":
						appendEvents(enter("plugins_reload_dev_plugin"), enter("ecmascript_plugin_load"), enter("ecmascript_plugin_unload"))
					default:
						for _, symbol := range gdbScenarioReload {
							appendEvents(enter(symbol))
						}
					}
					return nil
				},
				quit: func(context.Context) error {
					trace = append(trace, "quit")
					if tc.variant == "replaced-evidence" {
						if err := os.Rename(path, path+".old"); err != nil {
							t.Fatal(err)
						}
						old, err := os.ReadFile(path + ".old")
						if err != nil {
							t.Fatal(err)
						}
						lspTestFile(t, path, string(old), 0600)
					}
					if tc.variant != "startup-shutdown-only" {
						appendEvents(enter("app_shutdown"), enter("main_fini"))
					}
					e := record{"event": "inferior-exited", "exitCode": 0}
					if tc.variant == "wrong-session" {
						e["sessionId"] = "different-run"
					}
					if tc.variant == "inferior-signal" {
						e["exitCode"], e["signal"] = nil, "SIGSEGV"
					}
					appendEvents(e)
					if tc.variant != "missing-collector-final" {
						appendEvents(record{"event": "collector-final", "errors": []string{}, "emergencyEject": record{"fired": tc.variant == "eject-fired"}})
					}
					debuggerSession := session
					if tc.variant == "foreign-debugger-exit" {
						debuggerSession = "different-run"
					}
					rc := 0
					if tc.variant == "debugger-failed" {
						rc = 1
					}
					lspTestFile(t, filepath.Join(dir, "collector-exit.json"), fmt.Sprintf(`{"sessionId":%q,"exitCode":%d}`, debuggerSession, rc), 0600)
					exited = tc.variant != "debugger-still-owns"
					return nil
				},
				gone:    func() bool { return exited || cleaned },
				cleanup: func() error { trace = append(trace, "owned-cleanup"); cleaned = true; return nil },
			}, 0)

			if tc.problem == "" {
				want := "quit"
				if tc.name == "s3" {
					want = "reload,quit"
				}
				if !r.OK || !r.CleanExit || !r.OriginalGone || r.Reload != (tc.name == "s3") || strings.Join(trace, ",") != want {
					t.Fatalf("wanted successful natural lifecycle %s; got %+v trace=%v", want, r, trace)
				}
			} else if r.OK || r.CleanExit || !r.OriginalGone || !strings.Contains(r.Failure, tc.problem) ||
				len(trace) == 0 || trace[len(trace)-1] != "owned-cleanup" {
				t.Fatalf("wanted %q and cleanup with final ownership recheck; got %+v trace=%v", tc.problem, r, trace)
			} else if tc.variant == "changed-before-action" && strings.Join(trace, ",") != "owned-cleanup" {
				t.Fatalf("action went to a replacement: %v", trace)
			}
		})
	}
}

func TestGDBScenarioFixtureMarkerIsExact(t *testing.T) {
	if gdbScenarioHasFixtureMarker("lscen145: plugin loaded, resources created: 50\n") ||
		gdbScenarioHasFixtureMarker("lscen145: plugin loaded, resources created: 5 (stale)\n") ||
		!gdbScenarioHasFixtureMarker("17:05 es: lscen145: plugin loaded, resources created: 5\r\n") {
		t.Fatal("full marker didn't distinguish a complete five-resource fixture from near matches")
	}
}
