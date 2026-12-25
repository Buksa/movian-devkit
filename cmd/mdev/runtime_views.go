package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func runRuntimeViews(ctx context.Context, args []string, out, errs io.Writer) int {
	fail := func(e error) int { fmt.Fprintln(errs, "mdev:", e); return 1 }
	cmd := args[0]
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	f.SetOutput(errs)
	var selection attachOptions
	selection.flags(f, true)
	dir := f.String("dir", ".", "directory to watch")
	js := f.Bool("js", false, "watch plugin JS and manifest too")
	settle := f.Duration("settle", 2*time.Second, "fresh log observation window for reload")
	var reloadPlugins protocolList
	f.Var(&reloadPlugins, "plugin", "dev plugin directory to verify (repeatable)")
	fixture := f.String("fixture", "", "preview fixture JSON")
	log := f.String("log-file", "", "local Movian log")
	shot := f.Bool("shot", false, "save a local screenshot")
	dest := f.String("out", "", "screenshot path")
	f.Bool("json", false, "emit JSON")
	parse := f.Parse
	if cmd == "watch" {
		parse = func(args []string) error { return parseRuntimeFlags(f, args) }
	}
	if e := parse(args[1:]); e != nil {
		if errors.Is(e, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if e := namedSelectorConflict(f, "log-file", "plugin"); e != nil {
		return fail(e)
	}
	if cmd == "preview" && (f.NArg() != 1 || (*log == "" && selection.session == "") || (*shot && *dest == "")) {
		fmt.Fprintln(errs, "Usage: mdev preview [flags] VIEW (put flags before VIEW; use --name NAME or --log-file LOG; --shot needs --out)")
		return 2
	}
	if cmd == "watch" && f.NArg() != 0 {
		fmt.Fprintln(errs, "Usage: mdev watch [flags] (no positional arguments)")
		return 2
	}
	t, e := selection.resolve(ctx)
	if e != nil {
		return fail(e)
	}
	if t.URL == "" || !t.hasWitness() {
		return fail(errors.New("runtime views require URL and matching stable target witness"))
	}
	if selection.session != "" {
		*log = t.Log
		reloadPlugins = t.Plugins
		ctx = t.pin(ctx)
	}
	c := t.client()
	defer c.CloseIdleConnections()
	check := func() error {
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, e := c.probe(bounded, t.Name, t.target)
		return e
	}
	action := func(a string) error {
		if e := check(); e != nil {
			return e
		}
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, e := runtimeRequest(bounded, c, t.URL, http.MethodPost, "/api/input/action/"+a, 4096, false)
		return e
	}
	if cmd == "watch" {
		if *log != "" && *js && len(reloadPlugins) == 0 {
			return fail(errors.New("verified JS watch requires dev plugin directories"))
		}
		reload := func(a string) int {
			if err := check(); err != nil {
				return fail(err)
			}
			bounded, cancel := context.WithTimeout(ctx, 35*time.Second)
			defer cancel()
			return runtimeReload(bounded, c, t.target, *log, a, reloadPlugins, *settle, out, errs)
		}
		root, e := filepath.Abs(*dir)
		if e != nil {
			return fail(e)
		}
		initial, e := runtimeViewScan(root, *js)
		if e != nil {
			return fail(e)
		}
		if e = check(); e != nil {
			return fail(e)
		}
		lastReload := 0
		for {
			if e = runtimeSleep(ctx, 500*time.Millisecond); e != nil {
				return lastReload
			}
			next, e := runtimeViewScan(root, *js)
			if e != nil {
				return fail(e)
			}
			view, data := false, false
			mark := func(name string) {
				if strings.HasSuffix(name, ".view") {
					view = true
				} else {
					data = true
				}
			}
			for name, v := range next {
				if before, ok := initial[name]; !ok || v != before {
					mark(name)
				}
			}
			for name := range initial {
				if _, ok := next[name]; !ok {
					mark(name)
				}
			}
			if data || view {
				batchResult := 0
				if data {
					batchResult = reload("ReloadData")
				}
				if view && ctx.Err() == nil {
					if rc := reload("ReloadUI"); rc != 0 {
						batchResult = rc
					}
				}
				lastReload = batchResult
			}
			initial = next
		}
	}
	var lock io.Closer
	if t.PreviewStage != "" && t.previewLock != nil {
		lock, e = t.previewLock()
		if e != nil {
			return fail(e)
		}
		defer lock.Close()
	}
	abs, viewPath, fixturePath, renderDir, e := runtimePreviewInputs(t, f.Arg(0), *fixture)
	if e != nil {
		return fail(e)
	}
	profile := map[string]string{"view": viewPath, "type": "raw", "request": time.Now().UTC().Format(time.RFC3339Nano)}
	if fixturePath != "" {
		profile["fixture"] = fixturePath
	}
	b, e := json.Marshal(profile)
	if e != nil {
		return fail(e)
	}
	route := "viewpreview:show:" + base64.StdEncoding.EncodeToString(b)
	before, e := os.Stat(*log)
	if e != nil {
		return fail(e)
	}
	if !before.Mode().IsRegular() {
		return fail(errors.New("preview log must be a regular file"))
	}
	if e = action("ReloadUI"); e != nil {
		return fail(e)
	}
	if e = runtimeSleep(ctx, 400*time.Millisecond); e != nil {
		return fail(e)
	}
	var routeResult strings.Builder
	if rc := runRuntime(ctx, append(append([]string{"open"}, selection.args()...), route), &routeResult, errs); rc != 0 {
		return rc
	}
	if e = runtimeSleep(ctx, 1500*time.Millisecond); e != nil {
		return fail(e)
	}
	delta, e := smokeLogDelta(*log, before)
	if e != nil {
		return fail(e)
	}
	confirmed := false
	for _, line := range strings.Split(delta, "\n") {
		if strings.Contains(line, "showing "+viewPath+" ") {
			confirmed = true
		}
		if strings.Contains(line, "viewpreview: ERROR:") || (runtimePreviewGLWError(line) && (strings.Contains(line, abs) || strings.Contains(line, viewPath))) {
			if strings.Contains(line, "viewpreview: ERROR:") &&
				strings.Contains(line, "not found or unreadable") {
				return fail(fmt.Errorf("preview error: %s; use an existing, readable file inside the viewpreview helper's allowed area (Movian's file ACL remains in force)", line))
			}
			return fail(fmt.Errorf("preview error: %s", line))
		}
	}
	if !confirmed {
		return fail(errors.New("viewpreview did not confirm rendering the requested view in the new log"))
	}
	propCtx, cancelProp := context.WithTimeout(ctx, 5*time.Second)
	view, err := c.prop(propCtx, t.URL, "global/navigators/current/currentpage/model/metadata/glwview")
	cancelProp()
	if err != nil || !view.hasValue() || view.Value != viewPath {
		return fail(errors.New("active page did not expose the expected GLW view"))
	}
	if renderDir != "" {
		if e = t.check(); e != nil {
			return fail(e)
		}
		if e = runtimePrunePreviewRenders(renderDir); e != nil {
			fmt.Fprintln(errs, "mdev: could not clean earlier preview:", e)
		}
	}
	if *shot {
		return runRuntime(ctx, append(append([]string{"shot"}, selection.args()...), "--out", *dest), out, errs)
	}
	_, e = io.WriteString(out, routeResult.String())
	if e != nil {
		return fail(e)
	}
	return 0
}

type runtimeViewStamp struct {
	when time.Time
	size int64
}

func runtimeViewScan(root string, js bool) (map[string]runtimeViewStamp, error) {
	info, e := os.Stat(root)
	if e != nil {
		return nil, e
	}
	if !info.IsDir() {
		return nil, errors.New("watch root must be a directory")
	}
	files := map[string]runtimeViewStamp{}
	count := 0
	e = filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		count++
		if count > 30000 {
			return errors.New("watch tree exceeded entry limit")
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (name == ".git" || name == "node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, lspSnapshotPrefix) || !d.Type().IsRegular() || (!strings.HasSuffix(name, ".view") && !(js && (strings.HasSuffix(name, ".js") || name == "plugin.json"))) {
			return nil
		}
		st, e := d.Info()
		if e != nil {
			return e
		}
		files[path] = runtimeViewStamp{st.ModTime(), st.Size()}
		return nil
	})
	return files, e
}

func runtimePreviewPath(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return "file://" + path
}
