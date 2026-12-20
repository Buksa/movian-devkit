package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type gdbAnalysisFixture struct {
	rows    []map[string]any
	symbols []string
}

func (f *gdbAnalysisFixture) add(event, cat, sym string, args map[string]any, fn string, tid int) map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	var stack []map[string]any
	if fn != "" {
		stack = append(stack, map[string]any{"function": fn})
	}
	row := map[string]any{"seq": len(f.rows) + 1, "monotonicNs": int64(len(f.rows)+1) * 1000,
		"event": event, "category": cat, "symbol": sym, "thread": map[string]any{"gdbId": tid, "name": "fixture", "osTid": tid},
		"arguments": args, "objects": map[string]any{}, "stack": stack}
	f.rows = append(f.rows, row)
	return row
}
func newGDBAnalysisFixture(addExtra bool) *gdbAnalysisFixture {
	f := &gdbAnalysisFixture{}
	f.symbols = []string{"es_resource_link", "es_resource_unlink", "es_context_create", "es_context_begin", "es_context_end", "service_create", "service_destroy", "ecmascript_plugin_load", "ecmascript_plugin_unload", "plugin_load", "plugin_unload", "hts_thread_create_joinable", "hts_thread_join"}
	begin := f.add("collector-installed", "collector", "", nil, "", 1)
	begin["armed"] = f.symbols
	begin["unbound"] = []string{"fini_unseen"}
	f.add("enter", "init-helper", "init_a", nil, "", 1)
	f.add("enter", "init-helper", "init_b", nil, "", 1)
	f.add("enter", "unclassified", "mystery", nil, "", 1)
	f.add("enter", "unclassified", "extra_unknown", nil, "", 1)
	f.add("enter", "thread-create", "hts_thread_create_joinable", map[string]any{"title": "worker\x00surplus", "func": "f"}, "", 1)
	f.add("enter", "thread-join", "hts_thread_join", map[string]any{"id": 5}, "", 1)
	f.add("thread-started", "collector", "", nil, "", 5)
	f.add("thread-exited", "collector", "", nil, "", 5)
	// This ownership mapping predates the reload; the unlink carries only er.
	f.add("enter", "es-resource", "es_resource_link", map[string]any{"ec": "0x10", "er": "0x60"}, "", 1)
	f.add("enter", "plugin", "plugins_reload_dev_plugin", nil, "", 1)
	f.add("enter", "plugin", "plugin_load", map[string]any{"path": "/fixture"}, "plugins_reload_dev_plugin", 1)
	f.add("enter", "plugin", "plugin_unload", nil, "plugin_load", 1)
	f.add("enter", "es-plugin", "ecmascript_plugin_unload", map[string]any{"id": "fixture@dev"}, "plugin_unload", 1)
	f.add("enter", "es-context", "es_context_begin", map[string]any{"ec": "0x10"}, "ecmascript_plugin_unload", 1)
	f.add("enter", "es-resource", "es_resource_unlink", map[string]any{"er": "0x60"}, "ecmascript_plugin_unload", 1)
	f.add("enter", "service", "service_destroy", map[string]any{"ec": "0x10"}, "es_service_destroy", 1)
	f.add("enter", "es-context", "es_context_end", map[string]any{"ec": "0x10"}, "ecmascript_plugin_unload", 1)
	f.add("enter", "es-plugin", "ecmascript_plugin_load", map[string]any{"id": "fixture@dev"}, "plugin_load", 1)
	f.add("enter", "es-context", "es_context_create", map[string]any{"id": "fixture@dev"}, "ecmascript_plugin_load", 1)
	f.add("enter", "es-context", "es_context_begin", map[string]any{"ec": "0x20"}, "ecmascript_plugin_load", 1)
	f.add("enter", "es-resource", "es_resource_link", map[string]any{"ec": "0x20", "er": "0x70"}, "", 1)
	// Not the target's old or new context; never count even on the same thread.
	f.add("enter", "es-resource", "es_resource_link", map[string]any{"ec": "0x99", "er": "0x71"}, "", 1)
	if addExtra {
		f.add("enter", "es-resource", "es_resource_link", map[string]any{"ec": "0x20", "er": "0x80"}, "", 1)
	}
	f.add("enter", "service", "service_create", map[string]any{"ec": "0x20"}, "es_service_create", 1)
	f.add("enter", "es-context", "es_context_end", map[string]any{"ec": "0x20"}, "ecmascript_plugin_load", 1)
	f.add("enter", "init-helper", "fini_b", nil, "", 1)
	f.add("enter", "init-helper", "fini_a", nil, "", 1)
	f.add("inferior-exited", "collector", "", nil, "", 1)["exitCode"] = 0
	f.add("collector-final", "collector", "", nil, "", 1)
	return f
}
func (f *gdbAnalysisFixture) bytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	for _, r := range f.rows {
		if err := enc.Encode(r); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

func invokeGDBAnalysisFixture(t *testing.T, f *gdbAnalysisFixture) (map[string]any, int, string) {
	t.Helper()
	root := t.TempDir()
	inventory := lspTestFile(t, filepath.Join(root, "inventory.json"), `{"initmeUseCount":3,"entries":[{"initFn":"init_a","finiFn":"fini_a","group":"G"},{"initFn":"init_b","finiFn":"fini_b","group":"G"},{"initFn":"init_c","finiFn":"fini_c","group":"G"},{"symbol":"seen_static","pairedWith":"mystery","confidence":"source-confirmed","phase":"startup"}]}`, 0600)
	p := lspTestFile(t, filepath.Join(root, "events.jsonl"), string(f.bytes(t)), 0600)
	var out, errs bytes.Buffer
	rc := runGDBAnalyze(context.Background(), []string{"--inventory", inventory, "--plugin-id", "fixture", p}, &out, &errs)
	var report map[string]any
	if rc == 0 {
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatal(err)
		}
	}
	return report, rc, errs.String()
}

func TestGDBAnalyzeOrderedLifecycleAndBalance(t *testing.T) {
	f := newGDBAnalysisFixture(false)
	r, code, errs := invokeGDBAnalysisFixture(t, f)
	if code != 0 {
		t.Fatal(errs)
	}
	init := r["initOrder"].(map[string]any)["order"].([]any)
	fini := r["finiOrder"].(map[string]any)
	if init[0].(map[string]any)["symbol"] != "init_a" || fini["comparisonPerGroup"].(map[string]any)["G"].(map[string]any)["verdict"] != "reverse-order" {
		t.Fatalf("init/fini ordering mismatch: %v %v", init, fini)
	}
	threads := r["threadLifecycle"].(map[string]any)
	if threads["createEvents"].([]any)[0].(map[string]any)["name"] != "worker" || threads["joinProbeAvailable"] != true || len(threads["joinEvents"].([]any)) != 1 || len(threads["debuggerThreadEvents"].([]any)) != 2 {
		t.Fatalf("thread observations not preserved: %v", threads)
	}
	tags := map[string]bool{}
	for _, edge := range r["lifecycleGraph"].([]any) {
		tags[edge.(map[string]any)["evidence"].(string)] = true
	}
	for _, want := range []string{"confirmed-static", "confirmed-dynamic", "inferred", "unknown"} {
		if !tags[want] {
			t.Fatalf("graph is missing %s: %v", want, tags)
		}
	}
	b := r["resourceBalance"].(map[string]any)
	if b["status"] != "reload-parity" || b["reloadParity"] != "equal" {
		t.Fatalf("covered resource balance not proven: %#v", b)
	}
	win := b["reloadWindows"].([]any)[0].(map[string]any)
	counts := win["balance"].(map[string]any)
	if _, ok := win["balanced"]; ok {
		t.Fatalf("cross-context counts are not matched lifetimes: %#v", win)
	}
	for _, kind := range []string{"plugin", "es-plugin"} {
		row := counts[kind].(map[string]any)
		if row["status"] != "structural" || row["reloadParity"] != nil {
			t.Fatalf("cycle markers are structural only: %#v", row)
		}
	}
	res := counts["es-resource"].(map[string]any)
	if res["created"] != float64(1) || res["destroyed"] != float64(1) || res["reloadParity"] != "equal" {
		t.Fatalf("wrong context-correlated resource count: %#v", res)
	}
}

func TestGDBAnalyzeNonVacuousBalance(t *testing.T) {
	for _, tc := range []struct {
		name, want, issue string
		change            func(*gdbAnalysisFixture)
	}{
		{"unequal", "reload-parity", "", func(f *gdbAnalysisFixture) {}},
		{"unbound", "indeterminate", "create-probe-not-bound", func(f *gdbAnalysisFixture) {
			f.rows[0]["armed"] = slices.DeleteFunc(slices.Clone(f.symbols), func(name string) bool { return name == "es_resource_link" })
		}},
		{"destroy-unbound", "indeterminate", "destroy-probe-not-bound", func(f *gdbAnalysisFixture) {
			f.rows[0]["armed"] = slices.DeleteFunc(slices.Clone(f.symbols), func(name string) bool { return name == "es_resource_unlink" })
		}},
		{"structural-unbound", "reload-parity", "", func(f *gdbAnalysisFixture) {
			f.rows[0]["armed"] = slices.DeleteFunc(slices.Clone(f.symbols), func(name string) bool { return name == "plugin_unload" })
		}},
		{"partial", "indeterminate", "collector-stream-incomplete", func(f *gdbAnalysisFixture) { f.rows = f.rows[:len(f.rows)-1] }},
		{"rate-limited", "indeterminate", "collector-evidence-incomplete:es-resource", func(f *gdbAnalysisFixture) {
			f.rows[3]["event"], f.rows[3]["category"] = "rate-limited", "es-resource"
		}},
		{"suppressed", "indeterminate", "collector-evidence-incomplete:es-resource", func(f *gdbAnalysisFixture) {
			f.rows[len(f.rows)-1]["suppressed"] = map[string]int{"es-resource": 2}
		}},
		{"truncated", "indeterminate", "collector-evidence-incomplete:*", func(f *gdbAnalysisFixture) {
			f.rows[3]["event"], f.rows[3]["category"] = "capture-truncated", "collector"
		}},
		{"unattributed-other-thread", "indeterminate", "unattributed-resource-operation", func(f *gdbAnalysisFixture) {
			for _, row := range f.rows {
				if args := row["arguments"].(map[string]any); args["er"] == "0x71" {
					delete(args, "ec")
					row["thread"] = map[string]any{"gdbId": 5, "osTid": 5, "name": "worker"}
				}
			}
		}},
		{"zero-events", "indeterminate", "", func(f *gdbAnalysisFixture) {
			for _, r := range f.rows {
				if r["category"] == "service" {
					r["category"] = "unclassified"
					r["symbol"] = "unknown"
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGDBAnalysisFixture(tc.name == "unequal")
			tc.change(f)
			r, code, errs := invokeGDBAnalysisFixture(t, f)
			if code != 0 {
				t.Fatal(errs)
			}
			b := r["resourceBalance"].(map[string]any)
			if b["status"] != tc.want {
				t.Fatalf("expected %s, got %#v", tc.want, b)
			}
			res := b["reloadWindows"].([]any)[0].(map[string]any)["balance"].(map[string]any)["es-resource"].(map[string]any)
			if tc.name == "unequal" && (res["delta"] != float64(1) || b["reloadParity"] != "different") {
				t.Fatalf("different reload counts not reported as parity: %v", res)
			}
			if tc.name == "unattributed-other-thread" && (res["created"] != float64(1) || res["destroyed"] != float64(1)) {
				t.Fatalf("context-less operation should not alter correlated counts: %v", res)
			}
			if tc.name == "truncated" && r["streamComplete"] != false {
				t.Fatalf("truncated stream presented as complete: %#v", r["streamComplete"])
			}
			if tc.issue != "" && !slices.Contains(res["coverageIssues"].([]any), any(tc.issue)) {
				t.Fatalf("expected coverage issue %s, got %v", tc.issue, res)
			}
		})
	}
}

func TestGDBAnalyzeRejectsInvalidOrMixedRuns(t *testing.T) {
	for _, tc := range []struct {
		name string
		fix  func(*gdbAnalysisFixture)
	}{
		{"duplicate", func(f *gdbAnalysisFixture) { f.rows[1]["seq"] = 1 }},
		{"mixed", func(f *gdbAnalysisFixture) { f.rows[0]["runId"] = "first"; f.rows[1]["runId"] = "second" }},
		{"mixed-session", func(f *gdbAnalysisFixture) { f.rows[0]["sessionId"] = "first"; f.rows[1]["sessionId"] = "second" }},
		{"missing", func(f *gdbAnalysisFixture) { delete(f.rows[0], "stack") }},
		{"after-final", func(f *gdbAnalysisFixture) { f.add("enter", "core-init", "main_init", nil, "", 1) }},
		{"thread-shape", func(f *gdbAnalysisFixture) { delete(f.rows[0]["thread"].(map[string]any), "osTid") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGDBAnalysisFixture(false)
			tc.fix(f)
			_, code, errs := invokeGDBAnalysisFixture(t, f)
			if code != 1 || !strings.Contains(errs, "line ") {
				t.Fatalf("invalid stream accepted: %d; %s", code, errs)
			}
		})
	}
	if _, _, err := readGDBAnalysisEvents(context.Background(), strings.NewReader("{bad}\n")); err == nil {
		t.Fatal("malformed record accepted")
	}
}

func TestGDBAnalyzePreservesInferiorSignalNumber(t *testing.T) {
	f := newGDBAnalysisFixture(false)
	exit := f.rows[len(f.rows)-2]
	delete(exit, "exitCode")
	exit["signal"], exit["signalNumber"] = "SIGABRT", 6
	report, code, stderr := invokeGDBAnalysisFixture(t, f)
	if code != 0 {
		t.Fatal(stderr)
	}
	got := report["inferiorExits"].([]any)[0].(map[string]any)
	if got["signal"] != "SIGABRT" || got["signalNumber"] != float64(6) || got["exitCode"] != nil {
		t.Fatalf("inferior signal was collapsed into an exit code: %#v", got)
	}
}

func TestGDBAnalyzePreservesDeliveredFatalStopEvidence(t *testing.T) {
	f := newGDBAnalysisFixture(false)
	exit := f.rows[len(f.rows)-2]
	exit["exitCode"], exit["signal"], exit["signalNumber"], exit["signalEvidence"] = 8, "SIGABRT", 6, "delivered-fatal-stop"
	report, code, stderr := invokeGDBAnalysisFixture(t, f)
	if code != 0 {
		t.Fatal(stderr)
	}
	got := report["inferiorExits"].([]any)[0].(map[string]any)
	if got["signalEvidence"] != "delivered-fatal-stop" || got["signal"] != "SIGABRT" ||
		got["signalNumber"] != float64(6) || got["exitCode"] != float64(8) {
		t.Fatalf("analysis lost handled fatal-stop evidence: %#v", got)
	}
}

func TestGDBServiceStackCountIsDiagnosticOnly(t *testing.T) {
	f := newGDBAnalysisFixture(false)
	for _, row := range f.rows {
		if row["symbol"] == "service_create" {
			delete(row["arguments"].(map[string]any), "ec")
		}
	}
	r, code, errs := invokeGDBAnalysisFixture(t, f)
	if code != 0 {
		t.Fatal(errs)
	}
	b := r["resourceBalance"].(map[string]any)
	s := b["reloadWindows"].([]any)[0].(map[string]any)["balance"].(map[string]any)["service"].(map[string]any)
	if b["status"] != "indeterminate" || s["status"] != "indeterminate" ||
		s["operationsCorrelatedByStack"] != float64(1) || s["created"] != float64(0) ||
		!slices.Contains(s["coverageIssues"].([]any), any("unattributed-resource-operation")) {
		t.Fatalf("stack guess affected the context counts or verdict: %v", b)
	}
}
