package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

var runtimeLogError = regexp.MustCompile(`(?i)\b(error|fatal|exception)\b`)
var runtimeActionPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,63}$`)

func runRuntime(ctx context.Context, args []string, out, errs io.Writer) int {
	fail := func(e error) int { fmt.Fprintln(errs, "mdev:", e); return 1 }
	name := args[0]
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(errs)
	cfg := f.String("config", "", "target config")
	targetName := f.String("target", "", "configured target")
	timeout := f.Duration("timeout", 20*time.Second, "total operation deadline")
	output := f.String("out", "", "explicit local screenshot output path")
	changed := f.Bool("if-changed", false, "compare screenshot against existing output")
	depth := f.Int("depth", 1, "maximum property depth")
	logPath := f.String("log-file", "", "local log file")
	tail := f.Int("tail", 0, "last N lines")
	errorsOnly := f.Bool("errors", false, "show error lines only")
	js := f.Bool("js", false, "reload plugin data")
	f.Bool("json", false, "emit JSON (the default)")
	if e := f.Parse(args[1:]); e != nil {
		if errors.Is(e, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *timeout <= 0 || *timeout > 30*time.Second || *depth < 0 || *depth > 8 || *tail < 0 {
		return 2
	}
	switch name {
	case "key":
		if f.NArg() == 0 || f.NArg() > 32 {
			return 2
		}
		for _, a := range f.Args() {
			if !runtimeActionPattern.MatchString(a) {
				return fail(errors.New("invalid action"))
			}
		}
	case "open", "props":
		if f.NArg() != 1 {
			return 2
		}
	case "shot", "reload", "log":
		if f.NArg() != 0 {
			return 2
		}
	}
	if name == "log" {
		if *logPath == "" || f.NArg() != 0 {
			return fail(errors.New("log requires --log-file PATH"))
		}
		blob, e := runtimeReadLog(*logPath)
		if e != nil {
			return fail(e)
		}
		lines := strings.Split(strings.TrimRight(string(blob), "\r\n"), "\n")
		if len(blob) == 0 {
			lines = nil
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
	if name != "key" && name != "open" && name != "shot" && name != "props" && name != "reload" {
		return fail(errors.New("unsupported runtime command"))
	}
	t, e := loadTarget(*cfg, *targetName)
	if e != nil {
		return fail(e)
	}
	if t.URL == "" || !t.hasWitness() {
		return fail(errors.New("runtime commands require URL and a matching target witness"))
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	c := newClient()
	defer c.CloseIdleConnections()
	if _, e = c.probe(ctx, *targetName, t); e != nil {
		return fail(e)
	}
	switch name {
	case "key", "reload":
		actions := f.Args()
		if name == "reload" {
			if f.NArg() != 0 {
				return 2
			}
			if *js {
				actions = []string{"ReloadData"}
			} else {
				actions = []string{"ReloadUI"}
			}
		}
		if len(actions) == 0 || len(actions) > 32 {
			return 2
		}
		for _, a := range actions {
			if !runtimeActionPattern.MatchString(a) {
				return fail(errors.New("invalid action"))
			}
		}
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
		if f.NArg() != 1 {
			return 2
		}
		raw := f.Arg(0)
		u, e := url.Parse(raw)
		if e != nil || u.Scheme == "" || hasControl(raw) || len(raw) > 8192 {
			return fail(errors.New("invalid destination URI"))
		}
		prefix := "global/navigators/current/currentpage/"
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
			if e != nil || !typ.hasValue() {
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
			if title.hasValue() {
				titleValue = title.Value
			}
			return encode(out, errs, map[string]any{"url": raw, "type": typ.Value, "title": titleValue})
		}
	case "shot":
		if f.NArg() != 0 || *output == "" {
			return fail(errors.New("shot requires --out PATH"))
		}
		blob, e := runtimeRequest(ctx, c, t.URL, http.MethodGet, "/api/screenshot/raw", 16<<20, false)
		if e != nil {
			return fail(e)
		}
		im, fmtName, e := image.DecodeConfig(bytes.NewReader(blob))
		if e != nil || im.Width <= 0 || im.Height <= 0 || im.Width > 8192 || im.Height > 8192 || im.Width*im.Height > 33000000 {
			return fail(errors.New("invalid screenshot header or dimensions"))
		}
		if _, _, e = image.Decode(bytes.NewReader(blob)); e != nil {
			return fail(fmt.Errorf("invalid screenshot: %w", e))
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(blob))
		if *changed {
			if previous, e := runtimeReadBounded(*output, 16<<20); e == nil && bytes.Equal(previous, blob) {
				if rc := encode(out, errs, map[string]any{"path": *output, "sha256": hash, "unchanged": true}); rc != 0 {
					return rc
				}
				return 3
			}
		}
		dest, e := os.OpenFile(*output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return fail(e)
		}
		_, e = dest.Write(blob)
		closeErr := dest.Close()
		if e != nil {
			return fail(e)
		}
		if closeErr != nil {
			return fail(closeErr)
		}
		return encode(out, errs, map[string]any{"path": *output, "sha256": hash, "bytes": len(blob), "format": fmtName, "unchanged": false})
	case "props":
		if f.NArg() != 1 {
			return 2
		}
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
	}
	return 2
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
func runtimeReadLog(path string) ([]byte, error) { return runtimeReadBounded(path, 8<<20) }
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
