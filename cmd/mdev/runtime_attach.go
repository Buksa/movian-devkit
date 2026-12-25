package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var runtimeLogError = regexp.MustCompile(`(?i)\b(error|fatal|exception)\b`)
var runtimeActionPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,63}$`)

// flag.Parse normally echoes malformed flag names and values. Runtime
// arguments can contain private URLs or settings; report only a registered
// flag name, or static usage for unknown errors, preserving parser behavior.
func parseRuntimeFlags(f *flag.FlagSet, args []string) error {
	out := f.Output()
	f.SetOutput(io.Discard)
	err := f.Parse(args)
	f.SetOutput(out)
	if errors.Is(err, flag.ErrHelp) {
		f.Usage()
	} else if err != nil {
		if name := runtimeFlagErrorName(f, err); name != "" {
			fmt.Fprintf(out, "mdev: invalid or missing value for --%s; see mdev %s --help\n", name, f.Name())
		} else {
			fmt.Fprintf(out, "Usage: mdev %s [flags] (invalid flag or flag value; see --help)\n", f.Name())
		}
	}
	return err
}

// Recognize the standard flag parser's errors for a defined flag. Quoted
// values must be consumed as one literal, not searched for a flag-like
// substring. Any unfamiliar format or unregistered name fails closed.
func runtimeFlagErrorName(f *flag.FlagSet, err error) string {
	msg := err.Error()
	name, ok := strings.CutPrefix(msg, "flag needs an argument: -")
	if !ok {
		if rest, found := strings.CutPrefix(msg, "invalid boolean flag "); found {
			name, _, ok = strings.Cut(rest, ": ")
		} else {
			rest, found := strings.CutPrefix(msg, "invalid value ")
			middle := " for flag -"
			if !found {
				rest, found = strings.CutPrefix(msg, "invalid boolean value ")
				middle = " for -"
			}
			if !found {
				return ""
			}
			value, e := strconv.QuotedPrefix(rest)
			if e != nil {
				return ""
			}
			rest, found = strings.CutPrefix(rest[len(value):], middle)
			if !found {
				return ""
			}
			name, _, ok = strings.Cut(rest, ": ")
		}
	}
	if ok {
		if defined := f.Lookup(name); defined != nil {
			return defined.Name
		}
	}
	return ""
}

func runRuntime(ctx context.Context, args []string, out, errs io.Writer) int {
	fail := func(e error) int { fmt.Fprintln(errs, "mdev:", e); return 1 }
	name := args[0]
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(errs)
	var selection attachOptions
	selection.flags(f, true)
	timeout := f.Duration("timeout", 20*time.Second, "total operation deadline")
	output := f.String("out", "", "explicit local screenshot output path")
	changed := f.Bool("if-changed", false, "compare screenshot against existing output")
	depth := f.Int("depth", 1, "maximum property depth")
	logPath := f.String("log-file", "", "local log file")
	tail := f.Int("tail", 0, "last N lines")
	errorsOnly := f.Bool("errors", false, "show error lines only")
	js := f.Bool("js", false, "reload plugin data")
	settle := f.Duration("settle", 2*time.Second, "fresh log observation window for reload")
	var reloadPlugins protocolList
	f.Var(&reloadPlugins, "plugin", "dev plugin directory to verify (repeatable)")
	f.Bool("json", false, "emit JSON (the default)")
	if e := parseRuntimeFlags(f, args[1:]); e != nil {
		if errors.Is(e, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *timeout <= 0 || *timeout > 30*time.Second {
		fmt.Fprintln(errs, "mdev: --timeout must be greater than 0 and no more than 30s")
		return 2
	}
	if *depth < 0 || *depth > 8 {
		fmt.Fprintln(errs, "mdev: --depth must be between 0 and 8")
		return 2
	}
	if *tail < 0 {
		fmt.Fprintln(errs, "mdev: --tail must be nonnegative")
		return 2
	}
	switch name {
	case "key":
		if f.NArg() == 0 || f.NArg() > 32 {
			fmt.Fprintln(errs, "Usage: mdev key [flags] KEY... (requires 1 to 32 keys; put flags before keys)")
			return 2
		}
		for _, a := range f.Args() {
			if !runtimeActionPattern.MatchString(a) {
				return fail(errors.New("invalid action"))
			}
		}
	case "open":
		if f.NArg() != 1 {
			fmt.Fprintln(errs, "Usage: mdev open [flags] URL (put flags before URL)")
			return 2
		}
	case "props":
		if f.NArg() != 1 {
			fmt.Fprintln(errs, "Usage: mdev props [flags] global/PATH (put flags before PATH)")
			return 2
		}
	case "shot", "reload", "log":
		if f.NArg() != 0 {
			fmt.Fprintf(errs, "Usage: mdev %s [flags] (no positional arguments)\n", name)
			return 2
		}
	}
	if e := namedSelectorConflict(f, "log-file", "plugin"); e != nil {
		return fail(e)
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	var t attachedTarget
	var e error
	if name != "log" || selection.session != "" {
		t, e = selection.resolve(ctx)
		if e != nil {
			return fail(e)
		}
	}
	c := t.client()
	defer c.CloseIdleConnections()
	if name != "log" || selection.session != "" {
		if t.URL == "" || !t.hasWitness() {
			return fail(errors.New("runtime commands require URL and a matching target witness"))
		}
		if _, e = c.probe(ctx, t.Name, t.target); e != nil {
			return fail(e)
		}
	}
	if selection.session != "" {
		*logPath = t.Log
		reloadPlugins = t.Plugins
	}
	if name == "log" {
		if *logPath == "" || f.NArg() != 0 {
			return fail(errors.New("log requires --log-file PATH"))
		}
		lines, e := runtimeLogLines(*logPath)
		if e != nil {
			return fail(e)
		}
		if *errorsOnly {
			matches := []string{}
			for _, line := range lines {
				if runtimeLogError.MatchString(line) {
					matches = append(matches, line)
				}
			}
			lines = matches
		}
		if *tail > 0 && len(lines) > *tail {
			lines = lines[len(lines)-*tail:]
		}
		var matched any
		if *errorsOnly {
			matched = len(lines)
		}
		if rc := encode(out, errs, map[string]any{"log": *logPath, "lines": lines, "matched": matched}); rc != 0 {
			return rc
		}
		if *errorsOnly && len(lines) > 0 {
			return 1
		}
		return 0
	}
	switch name {
	case "reload":
		action := "ReloadUI"
		if *js {
			action = "ReloadData"
		}
		return runtimeReload(ctx, c, t.target, *logPath, action, reloadPlugins, *settle, out, errs)
	case "key":
		actions := f.Args()
		for i, a := range actions {
			if i > 0 {
				if e = runtimeSleep(ctx, 300*time.Millisecond); e != nil {
					return fail(e)
				}
			}
			if _, e = runtimeRequest(ctx, c, t.URL, http.MethodPost, "/api/input/action/"+a, 4096, false); e != nil {
				return fail(e)
			}
		}
		return encode(out, errs, map[string]any{"sent": actions, "verified_delivery": false})
	case "open":
		raw := f.Arg(0)
		u, e := url.Parse(raw)
		if e != nil || u.Scheme == "" || hasControl(raw) || len(raw) > 8192 {
			return fail(errors.New("invalid destination URI"))
		}
		const prefix = currentPagePath
		before, e := c.prop(ctx, t.URL, prefix+"url")
		if e != nil {
			return fail(e)
		}
		if before.Value == raw {
			return fail(errors.New("destination already open; cannot verify a new transition"))
		}
		if _, e = runtimeRequest(ctx, c, t.URL, http.MethodGet, "/api/open?"+url.Values{"url": {raw}}.Encode(), 4096, true); e != nil {
			return fail(e)
		}
		for {
			if e = runtimeSleep(ctx, 150*time.Millisecond); e != nil {
				return fail(fmt.Errorf("navigation did not become ready: %w", e))
			}
			p, e := c.prop(ctx, t.URL, prefix+"url")
			if e != nil || p.Value != raw {
				continue
			}
			typ, e := c.prop(ctx, t.URL, prefix+"model/type")
			if e != nil || !typ.hasScalar() {
				continue
			}
			if typ.Value == "openerror" {
				return fail(errors.New("Movian opened an error page"))
			}
			loading, e := c.prop(ctx, t.URL, prefix+"model/loading")
			if e != nil || (loading.Value != "0" && loading.Value != "(void)") {
				continue
			}
			title, _ := c.prop(ctx, t.URL, prefix+"model/metadata/title")
			confirmed, e := c.prop(ctx, t.URL, prefix+"url")
			if e != nil || confirmed.Value != raw {
				continue
			}
			titleValue := ""
			if title.hasScalar() {
				titleValue = title.Value
			}
			return encode(out, errs, map[string]any{"url": raw, "type": typ.Value, "title": titleValue})
		}
	case "shot":
		if f.NArg() != 0 || (*output == "" && selection.session == "") {
			return fail(errors.New("shot requires --out PATH"))
		}
		blob, fmtName, _, e := runtimeCapture(ctx, c, t.URL)
		if e != nil {
			return fail(e)
		}
		if *output == "" {
			file := "shot-" + time.Now().UTC().Format("20060102T150405.000000000Z")
			if *changed {
				file = "shot"
			}
			*output = filepath.Join(filepath.Dir(t.Log), file+"."+fmtName)
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(blob))
		unchanged, e := runtimeWriteCapture(*output, blob, *changed)
		if e != nil {
			return fail(e)
		}
		if unchanged {
			if rc := encode(out, errs, map[string]any{"path": *output, "sha256": hash, "unchanged": true}); rc != 0 {
				return rc
			}
			return 3
		}
		return encode(out, errs, map[string]any{"path": *output, "sha256": hash, "bytes": len(blob), "format": fmtName, "unchanged": false})
	case "props":
		path := strings.Trim(f.Arg(0), "/")
		if !validPropPath(path) {
			return fail(errors.New("expected global/... property path"))
		}
		budget := 128
		tree := runtimeCollect(ctx, c, t.URL, path, *depth, &budget)
		if tree["error"] != nil {
			return fail(fmt.Errorf("reading property: %v", tree["error"]))
		}
		return encode(out, errs, tree)
	default:
		return fail(errors.New("unsupported runtime command"))
	}
}

func runtimeSleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func runtimeRequest(ctx context.Context, c client, origin, method, path string, limit int64, allow302 bool) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, method, origin+path, nil)
	if e != nil {
		return nil, e
	}
	res, e := c.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if (res.StatusCode < 200 || res.StatusCode >= 300) && !(allow302 && res.StatusCode == 302) {
		return nil, fmt.Errorf("Movian endpoint returned HTTP %d", res.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, errors.New("response exceeded limit")
	}
	return b, nil
}
func runtimeReadBounded(path string, limit int64) ([]byte, error) {
	st, e := os.Stat(path)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return nil, errors.New("input must be a bounded regular file")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("input exceeded limit")
	}
	return b, e
}
func runtimeCollect(ctx context.Context, c client, base, path string, depth int, budget *int) map[string]any {
	result := map[string]any{"path": path}
	if *budget <= 0 {
		result["error"] = "property budget reached"
		return result
	}
	*budget--
	p, e := c.prop(ctx, base, path)
	if e != nil {
		result["error"] = e.Error()
		return result
	}
	result["value"] = p.Value
	if p.isDirectory() {
		result["child_count"] = len(p.Children)
		if depth > 0 {
			branches := map[string]any{}
			for i, n := range p.Children {
				if *budget <= 0 {
					result["truncated"] = true
					break
				}
				if n == "<unnamed>" {
					n = fmt.Sprintf("*%d", i)
				}
				branches[n] = runtimeCollect(ctx, c, base, path+"/"+n, depth-1, budget)
			}
			result["children"] = branches
		}
	}
	return result
}
