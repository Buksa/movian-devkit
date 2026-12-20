package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const gdbAnalysisMaxBytes = 64 << 20
const gdbAnalysisMaxEvents = 100000

type gdbAnalysisEvent struct {
	Seq                                       int64
	MonotonicNs                               int64
	Event, Category, Symbol, RunID, SessionID string
	Thread                                    struct {
		GDBID, OSTid *int64
		Name         string
	}
	Arguments, Objects map[string]any
	Stack              []struct{ Function string }
	Armed, Unbound     []string
	ExitCode           *int
	Signal             string
	SignalNumber       *int
	SignalEvidence     string
	Suppressed         map[string]int
	Errors             []string
}

type gdbAnalysisInventoryEntry struct {
	Symbol, Category, InitFn, FiniFn, Group, PairedWith, Confidence, Phase string
	PairedWithAll                                                          []string
	Prio                                                                   *int
}
type gdbAnalysisInventory struct {
	Entries        []gdbAnalysisInventoryEntry
	InitmeUseCount int
}

func readGDBAnalysisEvents(ctx context.Context, input io.Reader) ([]gdbAnalysisEvent, bool, error) {
	limited := &io.LimitedReader{R: input, N: gdbAnalysisMaxBytes + 1}
	sc := bufio.NewScanner(limited)
	sc.Buffer(make([]byte, 8192), 512<<10)
	events := []gdbAnalysisEvent{}
	complete := true
	runID, sessionID := "", ""
	installed, finalized := false, false
	for line := 1; sc.Scan(); line++ {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 {
			continue
		}
		if finalized {
			return nil, false, fmt.Errorf("line %d: event after collector finalization", line)
		}
		var e gdbAnalysisEvent
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(b, &fields); err != nil {
			return nil, false, fmt.Errorf("line %d: malformed JSON: %w", line, err)
		}
		if err := json.Unmarshal(b, &e); err != nil {
			return nil, false, fmt.Errorf("line %d: malformed event: %w", line, err)
		}
		for _, k := range []string{"seq", "monotonicNs", "event", "category", "symbol", "thread", "arguments", "objects", "stack"} {
			if _, ok := fields[k]; !ok {
				return nil, false, fmt.Errorf("line %d: missing %s", line, k)
			}
		}
		var threadFields map[string]json.RawMessage
		if err := json.Unmarshal(fields["thread"], &threadFields); err != nil {
			return nil, false, fmt.Errorf("line %d: malformed thread", line)
		}
		for _, k := range []string{"gdbId", "osTid", "name"} {
			if _, ok := threadFields[k]; !ok {
				return nil, false, fmt.Errorf("line %d: missing thread.%s", line, k)
			}
		}
		if e.Seq <= 0 || e.MonotonicNs < 0 || e.Event == "" || e.Category == "" || (e.Event == "enter" && e.Symbol == "") {
			return nil, false, fmt.Errorf("line %d: invalid event identity", line)
		}
		if e.RunID != "" {
			if runID != "" && e.RunID != runID {
				return nil, false, fmt.Errorf("line %d: mixed run IDs", line)
			}
			runID = e.RunID
		}
		if len(events) == 0 {
			sessionID = e.SessionID
		} else if e.SessionID != sessionID {
			return nil, false, fmt.Errorf("line %d: mixed or missing session IDs", line)
		}
		if len(events) > 0 {
			prev := events[len(events)-1]
			if e.Seq <= prev.Seq || e.MonotonicNs < prev.MonotonicNs {
				return nil, false, fmt.Errorf("line %d: events out of order or duplicated", line)
			}
			if e.Seq != prev.Seq+1 {
				complete = false
			}
		} else if e.Seq != 1 || (e.Event != "collector-installed" && e.Event != "collector-start") {
			complete = false
		}
		switch e.Event {
		case "collector-installed", "collector-start":
			if installed {
				return nil, false, fmt.Errorf("line %d: duplicate collector installation", line)
			}
			installed = true
		case "collector-final":
			finalized = true
		case "capture-truncated":
			complete = false
		}
		if len(events) >= gdbAnalysisMaxEvents {
			return nil, false, errors.New("event count exceeds 100000")
		}
		events = append(events, e)
	}
	if err := sc.Err(); err != nil {
		return nil, false, err
	}
	if limited.N <= 0 {
		return nil, false, errors.New("event input exceeds 64 MiB")
	}
	if len(events) == 0 {
		return nil, false, errors.New("no collector events")
	}
	return events, complete && installed && finalized, nil
}

func runGDBAnalyze(ctx context.Context, args []string, out, errs io.Writer) int {
	fs := flag.NewFlagSet("gdb analyze", flag.ContinueOnError)
	fs.SetOutput(errs)
	core := fs.String("core", "", "Movian core checkout with "+lifecycleLocations(lifecycleInventory))
	inventory := fs.String("inventory", "", "override frozen lifecycle inventory JSON")
	plugin := fs.String("plugin-id", "", "plugin ID (omit only when a single reload cycle is observed)")
	fs.Usage = func() {
		fmt.Fprintln(errs, "Usage: mdev gdb analyze [--core DIR] [--inventory FILE] [--plugin-id ID] EVENTS.jsonl")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(errs, "mdev gdb analyze:", err); return 1 }
	f, err := lspOpenRegular(fs.Arg(0), gdbAnalysisMaxBytes)
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	defaultInventory := *inventory == ""
	if defaultInventory {
		root, _, resolveErr := resolveCore(*core)
		if resolveErr != nil {
			return fail(fmt.Errorf("locate %s (or use --inventory): %w", lifecycleLocations(lifecycleInventory), resolveErr))
		}
		*inventory, err = resolveLifecycleArtifact(root, lifecycleInventory)
		if err != nil {
			return fail(err)
		}
	}
	invData, err := lspReadRegular(*inventory, 4<<20)
	if err != nil {
		if defaultInventory {
			err = fmt.Errorf("%s: %w", lifecycleLocations(lifecycleInventory), err)
		}
		return fail(err)
	}
	var inv gdbAnalysisInventory
	if err := json.Unmarshal(invData, &inv); err != nil {
		return fail(fmt.Errorf("decode lifecycle inventory: %w", err))
	}
	if len(inv.Entries) == 0 {
		return fail(errors.New("empty lifecycle inventory"))
	}
	events, complete, err := readGDBAnalysisEvents(ctx, f)
	if err != nil {
		return fail(err)
	}
	report := deriveGDBAnalysis(events, inv, *plugin, complete)
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		return fail(err)
	}
	return 0
}

type gdbOrderEntry struct {
	Seq         int64   `json:"seq"`
	MonotonicNS int64   `json:"monotonicNs"`
	Symbol      string  `json:"symbol"`
	Group       string  `json:"group,omitempty"`
	Counterpart string  `json:"counterpart,omitempty"`
	Prio        *int    `json:"priority,omitempty"`
	Thread      string  `json:"thread,omitempty"`
	ElapsedMS   float64 `json:"elapsedMs"`
}
type gdbEvidenceEdge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Evidence string `json:"evidence"`
	Relation string `json:"relation"`
}

func deriveGDBAnalysis(events []gdbAnalysisEvent, inv gdbAnalysisInventory, plugin string, complete bool) map[string]any {
	initLookup, finiLookup := map[string]gdbAnalysisInventoryEntry{}, map[string]gdbAnalysisInventoryEntry{}
	for _, e := range inv.Entries {
		if e.InitFn != "" {
			initLookup[e.InitFn] = e
		}
		if e.FiniFn != "" {
			finiLookup[e.FiniFn] = e
		}
	}
	in, fin := []gdbOrderEntry{}, []gdbOrderEntry{}
	seen := map[string]bool{}
	groups := map[string][]map[string]any{}
	create, join := []map[string]any{}, []map[string]any{}
	type span struct {
		count       int
		first, last int64
		name        string
	}
	spans := map[string]span{}
	bound, unbound := []string{}, []string{}
	exits, stops, observedThreads := []map[string]any{}, []map[string]any{}, []map[string]any{}
	for _, e := range events {
		key := e.threadKey()
		if key != "" {
			s := spans[key]
			if s.count == 0 {
				s.first = e.MonotonicNs
			}
			s.count++
			s.last = e.MonotonicNs
			if e.Thread.Name != "" {
				s.name = gdbCleanString(e.Thread.Name)
			}
			spans[key] = s
		}
		if e.Event == "collector-installed" || e.Event == "collector-start" {
			bound = e.Armed
			unbound = e.Unbound
		}
		switch e.Event {
		case "inferior-exited":
			exit := map[string]any{"seq": e.Seq, "exitCode": e.ExitCode, "signal": e.Signal}
			if e.SignalNumber != nil {
				exit["signalNumber"] = *e.SignalNumber
			}
			if e.SignalEvidence == "delivered-fatal-stop" {
				exit["signalEvidence"] = e.SignalEvidence
			}
			exits = append(exits, exit)
		case "inferior-stopped":
			stop := map[string]any{"seq": e.Seq, "signal": e.Signal, "thread": key}
			if e.SignalNumber != nil {
				stop["signalNumber"] = *e.SignalNumber
			}
			stops = append(stops, stop)
		case "thread-started", "thread-exited":
			observedThreads = append(observedThreads, map[string]any{"seq": e.Seq, "event": e.Event, "thread": key, "name": gdbCleanString(e.Thread.Name), "evidence": "confirmed-dynamic"})
		}
		if e.Event != "enter" {
			continue
		}
		seen[e.Symbol] = true
		add := func(xs []gdbOrderEntry, invEntry gdbAnalysisInventoryEntry, counterpart string) []gdbOrderEntry {
			first := e.MonotonicNs
			if len(xs) > 0 {
				first = xs[0].MonotonicNS
			}
			return append(xs, gdbOrderEntry{e.Seq, e.MonotonicNs, e.Symbol, invEntry.Group, counterpart, invEntry.Prio, key, float64(e.MonotonicNs-first) / 1e6})
		}
		if i, ok := initLookup[e.Symbol]; ok {
			in = add(in, i, i.FiniFn)
		}
		if i, ok := finiLookup[e.Symbol]; ok {
			fin = add(fin, i, i.InitFn)
		}
		if e.Symbol == "init_group" || e.Symbol == "fini_group" {
			group := e.Arguments["group"]
			name := ""
			if n, ok := group.(float64); ok && n >= 0 && n < 5 && n == float64(int(n)) {
				name = []string{"INIT_GROUP_NET", "INIT_GROUP_API", "INIT_GROUP_IPC", "INIT_GROUP_ASYNCIO", "INIT_GROUP_GRAPHICS"}[int(n)]
			}
			groups[e.Symbol] = append(groups[e.Symbol], map[string]any{"seq": e.Seq, "monotonicNs": e.MonotonicNs, "group": group, "groupName": name})
		}
		if e.Category == "thread-create" {
			kind := "joinable"
			if strings.Contains(e.Symbol, "detach") {
				kind = "detached"
			}
			create = append(create, map[string]any{"seq": e.Seq, "symbol": e.Symbol, "thread": key, "name": gdbCleanString(e.Arguments["title"]), "kind": kind, "evidence": "confirmed-dynamic", "startRoutine": e.Arguments["func"]})
		}
		if e.Category == "thread-join" || e.Symbol == "hts_thread_join" || e.Symbol == "pthread_join" {
			join = append(join, map[string]any{"seq": e.Seq, "symbol": e.Symbol, "thread": key, "arguments": e.Arguments, "evidence": "confirmed-dynamic"})
		}
	}
	orderCoverage := map[string]any{}
	wanted, actual := map[string][]string{}, map[string][]string{}
	missing := []string{}
	for name := range initLookup {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	for _, e := range in {
		if e.Counterpart != "" {
			wanted[e.Group] = append(wanted[e.Group], e.Counterpart)
		}
	}
	for _, e := range fin {
		actual[e.Group] = append(actual[e.Group], e.Symbol)
	}
	for g := range actual {
		if _, ok := wanted[g]; !ok {
			wanted[g] = nil
		}
	}
	for g, w := range wanted {
		have := actual[g]
		reversed := slices.Clone(w)
		slices.Reverse(reversed)
		verdict := "indeterminate"
		if len(w) > 0 && len(have) > 0 {
			switch {
			case slices.Equal(w, have) && slices.Equal(reversed, have):
				verdict = "same-and-reverse-order"
			case slices.Equal(w, have):
				verdict = "same-order"
			case slices.Equal(reversed, have):
				verdict = "reverse-order"
			default:
				verdict = "incomplete-or-different-order"
			}
		}
		orderCoverage[g] = map[string]any{"expectedFiniForObservedInit": w, "observedFini": have, "verdict": verdict}
	}
	activity := []map[string]any{}
	keys := make([]string, 0, len(spans))
	for k := range spans {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		s := spans[k]
		if s.count >= 2 {
			activity = append(activity, map[string]any{"thread": k, "name": s.name, "eventCount": s.count, "spanMs": float64(s.last-s.first) / 1e6, "evidence": "inferred", "note": "observed activity span, not full lifetime"})
		}
	}
	outcomes := []map[string]any{}
	for _, entry := range in {
		status := "declared-fini-not-observed"
		if entry.Counterpart == "" {
			status = "no-fini-declared"
		} else if seen[entry.Counterpart] {
			status = "fini-observed"
		}
		outcomes = append(outcomes, map[string]any{"init": entry.Symbol, "declaredFini": entry.Counterpart, "status": status})
	}
	return map[string]any{
		"eventCount": len(events), "streamComplete": complete, "boundProbes": bound, "unboundProbes": unbound, "inferiorExits": exits, "inferiorStops": stops, "sessionId": events[0].SessionID,
		"initOrder":         map[string]any{"order": in, "groupDispatches": groups["init_group"], "registeredButNotObserved": missing, "inventoryInitHelperCount": inv.InitmeUseCount},
		"finiOrder":         map[string]any{"order": fin, "groupDispatches": groups["fini_group"], "comparisonPerGroup": orderCoverage, "initToFini": outcomes},
		"threadLifecycle":   map[string]any{"createEvents": create, "joinEvents": join, "debuggerThreadEvents": observedThreads, "joinProbeAvailable": slices.Contains(bound, "hts_thread_join") || slices.Contains(bound, "pthread_join"), "activitySpans": activity, "note": "create/join entry is not proof of successful creation or join return"},
		"lifecycleGraph":    deriveGDBGraph(inv, in, fin, seen),
		"resourceBalance":   deriveGDBBalance(events, plugin, complete),
		"graphEvidenceNote": "confirmed-dynamic means both endpoints of a declared relation were observed; not proof of causal dependence",
	}
}

func deriveGDBGraph(inv gdbAnalysisInventory, in, fin []gdbOrderEntry, seen map[string]bool) []gdbEvidenceEdge {
	edges := []gdbEvidenceEdge{}
	used := map[string]bool{}
	added := map[[2]string]bool{}
	add := func(a, b, evidence, relation string) {
		if a == "" || b == "" || a == b || added[[2]string{a, b}] {
			return
		}
		added[[2]string{a, b}] = true
		used[a] = true
		used[b] = true
		edges = append(edges, gdbEvidenceEdge{a, b, evidence, relation})
	}
	pair := func(a, b, kind string) {
		if !seen[a] && !seen[b] {
			return
		}
		evidence := "confirmed-static"
		if seen[a] && seen[b] {
			evidence = "confirmed-dynamic"
		}
		add(a, b, evidence, kind)
	}
	for _, e := range inv.Entries {
		pair(e.InitFn, e.FiniFn, "inventory init/fini pair")
		if e.Confidence == "source-confirmed" && (e.Phase == "startup" || e.Phase == "registration") {
			pair(e.Symbol, e.PairedWith, "inventory pair")
			for _, dst := range e.PairedWithAll {
				pair(e.Symbol, dst, "inventory pair")
			}
		}
	}
	for _, order := range [][]gdbOrderEntry{in, fin} {
		for i := 1; i < len(order); i++ {
			add(order[i-1].Symbol, order[i].Symbol, "inferred", "observed adjacency; not a dependency")
		}
	}
	for _, dst := range []string{"plugin_unload", "plugin_load", "ecmascript_plugin_load"} {
		if seen["plugins_reload_dev_plugin"] && seen[dst] {
			add("plugins_reload_dev_plugin", dst, "inferred", "reload adjacency")
		}
	}
	for k := range seen {
		if !used[k] {
			edges = append(edges, gdbEvidenceEdge{k, "", "unknown", "no established relationship"})
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From == edges[j].From {
			return edges[i].To < edges[j].To
		}
		return edges[i].From < edges[j].From
	})
	return edges
}

func gdbCleanString(x any) string {
	s, _ := x.(string)
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func (e gdbAnalysisEvent) threadKey() string {
	if e.Thread.OSTid != nil && *e.Thread.OSTid > 0 {
		return fmt.Sprintf("tid:%d", *e.Thread.OSTid)
	}
	if e.Thread.GDBID != nil && *e.Thread.GDBID > 0 {
		return fmt.Sprintf("gdb:%d", *e.Thread.GDBID)
	}
	return ""
}

func (e gdbAnalysisEvent) pointer(names ...string) string {
	for _, k := range names {
		for _, m := range []map[string]any{e.Objects, e.Arguments} {
			s := gdbCleanString(m[k])
			if raw, ok := strings.CutPrefix(s, "0x"); ok {
				if n, err := strconv.ParseUint(raw, 16, 64); err == nil && n > 0 {
					return fmt.Sprintf("0x%x", n)
				}
			}
		}
	}
	return ""
}
func (e gdbAnalysisEvent) contextPtr() string {
	return e.pointer("ec", "context", "es_context", "er->er_ctx")
}
func (e gdbAnalysisEvent) withStack(names ...string) bool {
	for _, f := range e.Stack {
		if slices.Contains(names, f.Function) {
			return true
		}
	}
	return false
}
func (e gdbAnalysisEvent) pluginID() string {
	for _, key := range []string{"id", "pl->pl_fqid", "pluginId", "path", "url", "plugin"} {
		s := gdbCleanString(e.Arguments[key])
		if s != "" && !strings.HasPrefix(s, "<") && !strings.HasPrefix(s, "0x") {
			return s
		}
	}
	var manifest struct{ ID string }
	if json.Unmarshal([]byte(gdbCleanString(e.Arguments["manifest"])), &manifest) == nil {
		return manifest.ID
	}
	return ""
}
func normalGDBPluginID(id string) string {
	return strings.TrimSuffix(strings.TrimSuffix(id, "@dev"), "/")
}
func equalGDBPluginID(a, b string) bool {
	return a != "" && b != "" && normalGDBPluginID(a) == normalGDBPluginID(b)
}

type gdbBalanceKind struct {
	name            string
	create, destroy []string
}

var gdbBalanceKinds = []gdbBalanceKind{
	{"es-context", []string{"es_context_create"}, []string{"es_context_end"}},
	{"es-resource", []string{"es_resource_link"}, []string{"es_resource_unlink"}},
	{"service", []string{"service_create", "service_createp", "service_create_managed"}, []string{"service_destroy"}},
	{"es-plugin", []string{"ecmascript_plugin_load"}, []string{"ecmascript_plugin_unload"}},
	{"plugin", []string{"plugin_load"}, []string{"plugin_unload"}},
}

type gdbBalanceCount struct {
	Created   int      `json:"created"`
	Destroyed int      `json:"destroyed"`
	Delta     int      `json:"delta"`
	Status    string   `json:"status"`
	Parity    string   `json:"reloadParity,omitempty"`
	Issues    []string `json:"coverageIssues"`
	Inferred  int      `json:"operationsCorrelatedByStack"`
}

func deriveGDBBalance(events []gdbAnalysisEvent, hint string, complete bool) map[string]any {
	reloads := []int{}
	armed := map[string]bool{}
	windowIssues := map[string]bool{}
	contextual := map[int64]string{}
	liveOwners := map[string]string{}
	for i, e := range events {
		switch e.Event {
		case "collector-installed", "collector-start":
			for _, s := range e.Armed {
				armed[s] = true
			}
		case "rate-limited":
			windowIssues[e.Category] = true
		case "probe-error", "collector-error", "capture-truncated":
			windowIssues["*"] = true
		case "collector-final":
			if len(e.Errors) != 0 {
				windowIssues["*"] = true
			}
			for category, n := range e.Suppressed {
				if n > 0 {
					windowIssues[category] = true
				}
			}
		case "enter":
			if e.Symbol == "plugins_reload_dev_plugin" {
				reloads = append(reloads, i)
			}
			resource := e.pointer("er", "resource")
			switch e.Symbol {
			case "es_resource_link":
				if ctx := e.contextPtr(); resource != "" && ctx != "" {
					liveOwners[resource] = ctx
				}
			case "es_resource_unlink":
				if resource != "" {
					contextual[e.Seq] = liveOwners[resource]
					delete(liveOwners, resource)
				}
			}
		}
	}
	windows := []map[string]any{}
	overall := "reload-parity"
	parity := "equal"
	if len(reloads) == 0 {
		overall = "indeterminate"
	}
	for n, start := range reloads {
		reload := events[start]
		end := len(events)
		if n+1 < len(reloads) {
			end = reloads[n+1]
		}
		duration := reload.MonotonicNs
		end = start + 1 + sort.Search(end-start-1, func(i int) bool { return events[start+1+i].MonotonicNs-duration > 6_000_000_000 })
		win := gdbBalanceWindow(events[start+1:end], reload, hint, complete, armed, windowIssues, contextual)
		windows = append(windows, win)
		if win["status"] == "indeterminate" {
			overall = "indeterminate"
		} else if win["reloadParity"] == "different" {
			parity = "different"
		}
	}
	result := map[string]any{"status": overall, "reloadWindows": windows,
		"note": "reload parity compares observed creations in the new context with destructions in the old context; these are not matched allocation lifetimes or evidence of global leak freedom"}
	if overall == "reload-parity" {
		result["reloadParity"] = parity
	}
	return result
}

type gdbReloadCycle struct{ first, load, end int }

func gdbBalanceWindow(events []gdbAnalysisEvent, reload gdbAnalysisEvent, hint string, complete bool, armed map[string]bool, issues map[string]bool, contextual map[int64]string) map[string]any {
	result := map[string]any{"reloadSeq": reload.Seq, "pluginId": hint, "status": "indeterminate"}
	fail := func(reason string) map[string]any { result["reasons"] = []string{reason}; return result }
	tid := reload.threadKey()
	if tid == "" {
		return fail("reload-thread-unknown")
	}
	// The runtime runs the per-plugin loop synchronously. Use the outer plugin
	// invocation as the cycle boundary, never mere timestamp adjacency alone.
	cycles := []gdbReloadCycle{}
	first := -1
	for i, e := range events {
		if e.Event != "enter" || e.threadKey() != tid {
			continue
		}
		switch e.Symbol {
		case "plugin_load":
			if first >= 0 && len(cycles) > 0 && cycles[len(cycles)-1].first == first {
				cycles[len(cycles)-1].end = i
			}
			first = i
		case "ecmascript_plugin_load":
			if first >= 0 {
				cycles = append(cycles, gdbReloadCycle{first, i, len(events)})
			}
		}
	}
	matches := []gdbReloadCycle{}
	for _, c := range cycles {
		id := events[c.load].pluginID()
		if hint == "" || equalGDBPluginID(hint, id) {
			matches = append(matches, c)
		}
	}
	if len(matches) == 0 {
		return fail("target-plugin-cycle-not-observed")
	}
	if len(matches) > 1 {
		return fail("target-plugin-cycle-ambiguous")
	}
	c := matches[0]
	id := events[c.load].pluginID()
	if id == "" {
		return fail("target-plugin-identity-not-observed")
	}
	result["pluginId"] = id
	oldCtx, newCtx := "", ""
	unload := -1
	for i := c.first + 1; i < c.load; i++ {
		e := events[i]
		if e.Event == "enter" && e.threadKey() == tid && e.Symbol == "ecmascript_plugin_unload" && equalGDBPluginID(id, e.pluginID()) {
			if unload >= 0 {
				return fail("ambiguous-old-plugin-unload")
			}
			unload = i
		}
	}
	if unload < 0 {
		return fail("old-plugin-unload-not-observed")
	}
	oldEnd, newEnd := -1, -1
	for i := unload + 1; i < c.end; i++ {
		e := events[i]
		if e.Event != "enter" || e.threadKey() != tid {
			continue
		}
		ctx := e.contextPtr()
		if ctx == "" {
			continue
		}
		if i < c.load && e.withStack("ecmascript_plugin_unload") {
			if oldCtx == "" && e.Symbol == "es_context_begin" {
				oldCtx = ctx
			}
			if oldCtx == ctx && e.Symbol == "es_context_end" {
				oldEnd = i
			}
		}
		if i > c.load && e.withStack("ecmascript_plugin_load") {
			if newCtx == "" && e.Symbol == "es_context_begin" {
				newCtx = ctx
			}
			if newCtx == ctx && e.Symbol == "es_context_end" {
				newEnd = i
				break
			}
		}
	}
	if oldCtx == "" || newCtx == "" || oldEnd < 0 || newEnd < 0 {
		return fail("context-transition-not-observed")
	}
	if oldCtx == newCtx {
		return fail("context-pointer-reused-within-cycle")
	}
	result["correlationKey"] = map[string]string{"pluginId": id, "oldContextPtr": oldCtx, "newContextPtr": newCtx}
	balance := map[string]gdbBalanceCount{}
	overall := "reload-parity"
	parity := "equal"
	count := func(b *gdbBalanceCount, create bool) {
		if create {
			b.Created++
		} else {
			b.Destroyed++
		}
	}
	for _, k := range gdbBalanceKinds {
		b := gdbBalanceCount{Issues: []string{}}
		if !complete {
			b.Issues = append(b.Issues, "collector-stream-incomplete")
		}
		has := func(syms []string) bool {
			for _, s := range syms {
				if armed[s] {
					return true
				}
			}
			return false
		}
		if !has(k.create) {
			b.Issues = append(b.Issues, "create-probe-not-bound")
		}
		if !has(k.destroy) {
			b.Issues = append(b.Issues, "destroy-probe-not-bound")
		}
		for _, topic := range []string{k.name, "*"} {
			// Lost samples before the cycle may also hide prior pointer ownership.
			// A final total is conservative when no explicit limit marker exists.
			if issues[topic] {
				b.Issues = append(b.Issues, "collector-evidence-incomplete:"+topic)
			}
		}
		seen := map[string]bool{}
		unattributed := false
		for i := c.first; i <= newEnd; i++ {
			e := events[i]
			if e.Event != "enter" {
				continue
			}
			create := slices.Contains(k.create, e.Symbol)
			if !create && !slices.Contains(k.destroy, e.Symbol) {
				continue
			}
			sameThread := e.threadKey() == tid
			ctx := e.contextPtr()
			if ctx == "" {
				ctx = contextual[e.Seq]
			}
			phase := i > c.load && create || i >= unload && i <= oldEnd && !create
			switch k.name {
			case "es-context":
				if sameThread && ((create && i > c.load && i <= newEnd && e.withStack("ecmascript_plugin_load") && equalGDBPluginID(e.pluginID(), id)) || (!create && i == oldEnd)) {
					count(&b, create)
				}
			case "es-plugin":
				if sameThread && (i == c.load || i == unload) {
					count(&b, create)
				}
			case "plugin":
				if sameThread && ((create && i == c.first) || (!create && i > c.first && i <= unload && e.withStack("plugin_load"))) {
					count(&b, create)
				}
			case "es-resource", "service":
				wanted := oldCtx
				if create {
					wanted = newCtx
				}
				inferred := k.name == "service" && ctx == "" && sameThread && phase &&
					(create && e.withStack("es_service_create") || !create && e.withStack("es_service_destroy"))
				// Even stack-inferred counts do not prove the context. An
				// unattributed operation can belong to the target on any thread.
				if ctx == "" {
					unattributed = true
				}
				if inferred {
					// Stack resemblance is diagnostic only. Do not mix it
					// with counts tied to the old or new plugin context.
					b.Inferred++
				}
				if ctx != wanted {
					continue
				}
				if !phase {
					continue
				}
				if k.name == "es-resource" {
					resource := e.pointer("er", "resource")
					if resource == "" {
						unattributed = true
						continue
					}
					key := fmt.Sprint(create) + ":" + resource
					if seen[key] {
						continue
					}
					seen[key] = true
				}
				count(&b, create)
			}
		}
		if k.name == "es-context" && !armed["es_context_begin"] {
			b.Issues = append(b.Issues, "context-pointer-probe-not-bound")
		}
		if unattributed {
			b.Issues = append(b.Issues, "unattributed-resource-operation")
		}
		if b.Created == 0 && b.Destroyed == 0 {
			b.Issues = append(b.Issues, "required-kind-not-observed")
		}
		if k.name == "es-context" && b.Created == 0 {
			b.Issues = append(b.Issues, "new-context-create-not-correlated")
		}
		b.Delta = b.Created - b.Destroyed
		switch {
		case k.name == "es-plugin" || k.name == "plugin":
			// These markers define the cycle rather than measure resource
			// lifetimes. Their counts cannot establish resource parity.
			b.Status = "structural"
		case len(b.Issues) > 0:
			b.Status = "indeterminate"
			overall = "indeterminate"
		default:
			b.Status = "reload-parity"
			b.Parity = "equal"
			if b.Delta != 0 {
				b.Parity = "different"
				parity = "different"
			}
		}
		balance[k.name] = b
	}
	result["balance"] = balance
	result["status"] = overall
	if overall == "reload-parity" {
		result["reloadParity"] = parity
	}
	return result
}
