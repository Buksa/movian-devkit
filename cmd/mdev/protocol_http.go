package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type protocolList []string

func (p *protocolList) String() string     { return strings.Join(*p, ",") }
func (p *protocolList) Set(s string) error { *p = append(*p, s); return nil }

func runProtocolCommand(ctx context.Context, args []string, stdout, stderr io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	scope := args[0]
	if scope != "agent" && scope != "diag" && scope != "stpp" {
		return 0, false
	}
	if scope == "stpp" {
		return protocolSTPP(ctx, args[1:], stdout, stderr), true
	}
	fail := func(code int, e any) (int, bool) { fmt.Fprintln(stderr, "mdev:", e); return code, true }
	verb := "snapshot"
	rest := args[1:]
	if scope == "agent" {
		if len(rest) == 0 || rest[0] == "--help" || rest[0] == "-h" {
			fmt.Fprintln(stdout, "mdev agent {snapshot|watch|open|action|prop|prop-debug} [options]")
			return 0, true
		}
		verb, rest = rest[0], rest[1:]
	}
	if verb == "watch" {
		return protocolSTPP(ctx, append([]string{"--watch"}, rest...), stdout, stderr), true
	}
	f := flag.NewFlagSet(scope+" "+verb, flag.ContinueOnError)
	f.SetOutput(stderr)
	base := f.String("base-url", "http://127.0.0.1:42000", "literal loopback HTTP(S) origin")
	timeout := f.Float64("timeout", 5, "total HTTP deadline in seconds")
	output := f.String("output", "", "write private JSON to a new file")
	shot := f.String("screenshot", "", "save a new local PNG via raw endpoint")
	log := f.String("log", "", "read the tail of this local log")
	tail := f.Int("log-tail", 120, "lines to keep")
	expect := f.String("expect-url", "", "wait for this page URL")
	wait := f.Float64("wait", 15, "maximum page wait in seconds")
	settle := f.Float64("settle", .5, "action settle interval in seconds")
	nodeLimit := f.Int("node-limit", 20, "maximum page nodes")
	popupLimit := f.Int("popup-limit", 4, "maximum popups")
	full := f.Bool("full", false, "HTTP surface and STPP handshake")
	surface := f.Bool("http-surface", false, "include HTTP surface")
	stpp := f.Bool("stpp", false, "include STPP handshake")
	gc := f.Bool("gc", false, "explicitly trigger global ECMAScript GC")
	paths := f.Bool("include-paths", false, "include private ECMAScript paths")
	var props protocolList
	f.Var(&props, "prop", "additional property")
	if e := f.Parse(protocolInterspersed(f, rest)); e != nil {
		if e == flag.ErrHelp {
			return 0, true
		}
		return 2, true
	}
	if !(*timeout > 0 && *timeout <= 30 && *wait >= 0 && *wait <= 30 && *settle >= 0 && *settle <= 30 && *tail >= 0 && *tail <= 5000 && *nodeLimit >= 0 && *nodeLimit <= 100 && *popupLimit >= 0 && *popupLimit <= 100 && len(props) <= 64) {
		return fail(2, "option out of range")
	}
	t := target{Runtime: "movian-go", URL: *base}
	if e := t.validate(); e != nil {
		return fail(2, e)
	}
	ctx, cancel := context.WithTimeout(ctx, protocolDuration(*timeout))
	defer cancel()
	c := newClient()
	defer c.CloseIdleConnections()
	read := func(method, path, body string, max int) ([]byte, error) {
		return protocolHTTP(ctx, c, method, t.URL+path, body, max)
	}
	prop := func(p string) (property, error) { return c.prop(ctx, t.URL, p) }
	state := func() map[string]string {
		m := map[string]string{}
		for _, p := range protocolPagePaths {
			if a, e := prop(p); e == nil {
				m[p] = a.Value
			}
		}
		return m
	}
	var result any
	switch verb {
	case "prop":
		if f.NArg() != 1 || !validPropPath(f.Arg(0)) {
			return fail(2, "expected a global property path")
		}
		p, e := prop(f.Arg(0))
		if e != nil {
			return fail(1, e)
		}
		result = p
	case "open", "action", "prop-debug":
		want := 1
		if verb == "prop-debug" {
			want = 2
		}
		if f.NArg() != want {
			return fail(2, "invalid arguments")
		}
		if _, e := c.probe(ctx, "agent", t); e != nil {
			return fail(1, e)
		}
		before := state()
		method, path, body := "GET", "", ""
		switch verb {
		case "open":
			path = "/api/open?" + url.Values{"url": {f.Arg(0)}}.Encode()
		case "action":
			if !propSegment.MatchString(f.Arg(0)) {
				return fail(2, "invalid action")
			}
			path = "/api/input/action/" + url.PathEscape(f.Arg(0))
		case "prop-debug":
			if !validPropPath(f.Arg(0)) || (f.Arg(1) != "on" && f.Arg(1) != "off") {
				return fail(2, "expected global property path and on/off")
			}
			method = "POST"
			path = "/api/prop/" + f.Arg(0)
			body = url.Values{"debug": {f.Arg(1)}}.Encode()
		}
		if _, e := read(method, path, body, 128<<10); e != nil {
			return fail(1, e)
		}
		if verb == "prop-debug" {
			p, e := prop(f.Arg(0))
			if e != nil {
				return fail(1, e)
			}
			result = map[string]any{"mutation": "PROP_DEBUG_THIS", "path": f.Arg(0), "mode": f.Arg(1), "prop": p}
			break
		}
		if verb == "action" {
			if !protocolSleep(ctx, protocolDuration(*settle)) {
				return fail(1, ctx.Err())
			}
		}
		after := state()
		end := time.Now().Add(protocolDuration(*wait))
		if verb == "open" {
			for after[protocolPagePaths[3]] == "1" || (*expect != "" && after[protocolPagePaths[1]] != *expect) {
				if time.Now().After(end) || !protocolSleep(ctx, 200*time.Millisecond) {
					return fail(1, "expected page state not observed")
				}
				after = state()
			}
		}
		result = map[string]any{"before": before, "after": after}
	case "snapshot":
		if f.NArg() != 0 {
			return fail(2, "unexpected positional arguments")
		}
		for _, p := range props {
			if !validPropPath(p) {
				return fail(2, "invalid property path")
			}
		}
		m := map[string]any{"base_url": t.URL, "page": state()}
		result = m
		if scope == "agent" {
			m["schema_version"] = 1
			m["captured_at"] = time.Now().UTC().Format(time.RFC3339)
			m["nodes"] = protocolChildren(prop, "global/navigators/current/currentpage/model/nodes", *nodeLimit, []string{"type", "metadata/title", "metadata/subtitle", "metadata/icon", "url", "enabled", "value"})
			m["popups"] = protocolChildren(prop, "global/popups", *popupLimit, []string{"type", "message", "title", "username", "domain"})
		}
		pg := map[string]any{}
		m["props"] = pg
		for _, p := range props {
			if a, e := prop(p); e == nil {
				pg[p] = a
			} else {
				pg[p] = map[string]string{"error": e.Error()}
			}
		}
		if d, e := read("GET", "/api/diag", "", 128<<10); e == nil {
			if a := protocolVersion.FindSubmatch(d); len(a) > 1 {
				m["movian_version"] = strings.TrimSpace(string(a[1]))
			}
		}
		stats := map[string]any{}
		m["ecmascript"] = stats
		collect := func() (map[string]map[string]any, error) {
			b, e := read("GET", "/api/ecmascript/stats", "", 512<<10)
			return protocolStats(string(b), *paths), e
		}
		if a, e := collect(); e == nil {
			stats["before"] = a
		} else {
			stats["error"] = e.Error()
			if scope == "diag" {
				return fail(1, e)
			}
		}
		if *gc {
			if _, e := c.probe(ctx, "agent", t); e != nil {
				return fail(1, e)
			}
			if _, e := read("GET", "/api/ecmascript/gc", "", 128<<10); e != nil {
				return fail(1, e)
			}
			a, e := collect()
			if e != nil {
				return fail(1, e)
			}
			stats["after"] = a
			if before, ok := stats["before"].(map[string]map[string]any); ok {
				stats["delta"] = protocolDelta(before, a)
			}
		}
		if *surface || *full {
			h := map[string]string{}
			for _, p := range []string{"/api/diag", "/api/ecmascript/stats", "/api/prop/" + protocolPagePaths[1]} {
				if _, e := read("GET", p, "", 512<<10); e != nil {
					h[p] = e.Error()
				} else {
					h[p] = "ok"
				}
			}
			m["http_surface"] = h
		}
		if *stpp || *full {
			u, _ := url.Parse(t.URL)
			var b bytes.Buffer
			code := protocolSTPP(ctx, []string{"--host", u.Hostname(), "--port", u.Port(), "--binary-hello"}, &b, &b)
			m["stpp"] = map[string]any{"exit_code": code, "result": strings.TrimSpace(b.String())}
		}
		if *log != "" {
			b, e := protocolReadLog(*log, *tail)
			if e != nil {
				return fail(1, e)
			}
			m["log"] = b
		}
		if *shot != "" {
			b, e := read("GET", "/api/screenshot/raw", "", 16<<20)
			if e != nil {
				return fail(1, e)
			}
			config, e := png.DecodeConfig(bytes.NewReader(b))
			if e != nil || config.Width < 1 || config.Height < 1 || int64(config.Width)*int64(config.Height) > 16000000 {
				return fail(1, "invalid or oversized raw PNG")
			}
			if _, e = png.Decode(bytes.NewReader(b)); e != nil {
				return fail(1, e)
			}
			if e = protocolWrite(*shot, b); e != nil {
				return fail(1, e)
			}
			m["screenshot"] = map[string]any{"output": *shot, "width": config.Width, "height": config.Height}
		}
	default:
		return fail(2, "unknown agent command "+verb)
	}
	if *output != "" {
		b, e := json.MarshalIndent(result, "", "  ")
		if e != nil {
			return fail(1, e)
		}
		if e = protocolWrite(*output, append(b, '\n')); e != nil {
			return fail(1, e)
		}
		return 0, true
	}
	return encode(stdout, stderr, result), true
}

var protocolPagePaths = []string{"global/navigators/current/currentpage/model/type", "global/navigators/current/currentpage/url", "global/navigators/current/currentpage/model/metadata/title", "global/navigators/current/currentpage/model/loading"}
var protocolVersion = regexp.MustCompile(`(?i)<strong>movian</strong>\s+Version\s+([^<]+)`)
var protocolSecret = regexp.MustCompile(`(?i)(https?://[^\s"'<>]+|(?:cookie|authorization|password|token)\s*[:=].*)`)

func protocolDuration(f float64) time.Duration { return time.Duration(f * float64(time.Second)) }
func protocolSleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
func protocolHTTP(ctx context.Context, c client, method, uri, body string, max int) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, method, uri, strings.NewReader(body))
	if e != nil {
		return nil, e
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	r, e := c.Do(req)
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("unexpected HTTP status %d", r.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, int64(max)+1))
	if len(b) > max {
		return nil, fmt.Errorf("response exceeds %d bytes", max)
	}
	return b, e
}
func protocolWrite(path string, b []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		_ = os.Remove(path)
	}
	return e
}
func protocolReadLog(path string, tail int) ([]string, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("log must be a regular file")
	}
	if st.Size() > 1<<20 {
		if _, e = f.Seek(-(1 << 20), io.SeekEnd); e != nil {
			return nil, e
		}
	}
	b, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil {
		return nil, e
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > tail {
		lines = lines[len(lines)-tail:]
	}
	for i, s := range lines {
		lines[i] = protocolSecret.ReplaceAllString(s, "[redacted]")
	}
	return lines, nil
}
func protocolInterspersed(f *flag.FlagSet, args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		flags = append(flags, a)
		name, _, eq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if v := f.Lookup(name); v != nil && !eq {
			if b, ok := v.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	return append(append(flags, "--"), pos...)
}

var protocolStatHeader = regexp.MustCompile(`^---\s+(.+?)\s+-{3,}\s*$`)
var protocolStatMemory = regexp.MustCompile(`^Memory usage, current:\s*(\d+) bytes, peak:\s*(\d+)`)
var protocolStatRooted = regexp.MustCompile(`^Rooted Ecmascript objects:\s*(\d+)`)
var protocolStatNative = regexp.MustCompile(`^([A-Za-z0-9_-]+):\s*(\d+) active$`)

func protocolStats(text string, include bool) map[string]map[string]any {
	out := map[string]map[string]any{}
	var current map[string]any
	num := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
	for _, l := range strings.Split(text, "\n") {
		if a := protocolStatHeader.FindStringSubmatch(l); a != nil {
			current = map[string]any{"memory_current": nil, "memory_peak": nil, "rooted_objects": nil, "native_instances": map[string]int64{}, "permanent_resource_types": map[string]int64{}, "permanent_resource_count": int64(0)}
			out[strings.TrimSpace(a[1])] = current
			continue
		}
		if current == nil {
			continue
		}
		s := strings.TrimSpace(l)
		if strings.HasPrefix(s, "Loaded from ") {
			if include {
				current["loaded_from"] = strings.TrimPrefix(s, "Loaded from ")
			}
			continue
		}
		if a := protocolStatMemory.FindStringSubmatch(s); a != nil {
			current["memory_current"], current["memory_peak"] = num(a[1]), num(a[2])
			continue
		}
		if a := protocolStatRooted.FindStringSubmatch(s); a != nil {
			current["rooted_objects"] = num(a[1])
			continue
		}
		if a := protocolStatNative.FindStringSubmatch(s); a != nil {
			current["native_instances"].(map[string]int64)[a[1]] = num(a[2])
			continue
		}
		if strings.HasPrefix(l, "\t") && s != "" {
			kind, _, _ := strings.Cut(strings.Fields(s)[0], ":")
			current["permanent_resource_types"].(map[string]int64)[kind]++
			current["permanent_resource_count"] = current["permanent_resource_count"].(int64) + 1
		}
	}
	return out
}
func protocolDelta(before, after map[string]map[string]any) map[string]any {
	out := map[string]any{}
	for name := range after {
		if before[name] == nil {
			out[name] = map[string]string{"state": "added"}
		}
	}
	for name, l := range before {
		r := after[name]
		if r == nil {
			out[name] = map[string]string{"state": "removed"}
			continue
		}
		d := map[string]any{}
		out[name] = d
		for _, k := range []string{"memory_current", "memory_peak", "rooted_objects", "permanent_resource_count"} {
			dk := k + "_delta"
			if k == "permanent_resource_count" {
				dk = "permanent_resource_delta"
			}
			d[dk] = nil
			if x, ok := l[k].(int64); ok {
				if y, ok := r[k].(int64); ok {
					d[dk] = y - x
				}
			}
		}
		n := map[string]int64{}
		for k, v := range l["native_instances"].(map[string]int64) {
			n[k] = -v
		}
		for k, v := range r["native_instances"].(map[string]int64) {
			n[k] += v
		}
		d["native_instance_deltas"] = n
	}
	return out
}

func protocolChildren(read func(string) (property, error), path string, limit int, fields []string) map[string]any {
	out := map[string]any{}
	p, e := read(path)
	if e != nil {
		out["error"] = e.Error()
		return out
	}
	out["parent"] = p
	out["child_count"] = len(p.Children)
	out["truncated"] = len(p.Children) > limit
	var rows []map[string]any
	for i, name := range p.Children {
		if i >= limit {
			break
		}
		if name == "<unnamed>" {
			name = fmt.Sprintf("*%d", i)
		}
		next := path + "/" + name
		if !validPropPath(next) {
			continue
		}
		values := map[string]any{}
		row := map[string]any{"ref": name, "fields": values}
		if child, e := read(next); e == nil {
			row["root"] = child
		}
		for _, field := range fields {
			if v, e := read(next + "/" + field); e == nil {
				values[field] = v
			}
		}
		rows = append(rows, row)
	}
	out["children"] = rows
	return out
}
