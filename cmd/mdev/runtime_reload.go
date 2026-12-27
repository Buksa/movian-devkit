package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type runtimeReloadResult struct {
	Plugin string `json:"plugin,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

var runtimeCompileFailure = regexp.MustCompile(`Unable to compile (.+?) -- `)

// Movian Go logs a view it cannot open without the file:line prefix of C.
var runtimeViewFailure = regexp.MustCompile(`(?i)\bGLW\s+(?:\[ERROR\]:|\|E\|)(?:.*\b(?:View error|Error .+?:[0-9]+:)|\s*Unable to open ")`)

func runtimeReloadPath(path string) string {
	if strings.HasPrefix(path, "file://") {
		path = strings.TrimPrefix(path, "file://")
		if p, err := url.PathUnescape(path); err == nil {
			path = p
		}
	}
	if !filepath.IsAbs(path) {
		return ""
	}
	return filepath.Clean(path)
}

func runtimeReloadEvidence(delta string, dirs []string) ([]runtimeReloadResult, bool) {
	results := make([]runtimeReloadResult, len(dirs))
	for i, dir := range dirs {
		results[i] = runtimeReloadResult{Plugin: dir, Status: "timeout", Detail: "no reload result in fresh log"}
	}
	for _, line := range strings.Split(delta, "\n") {
		var path, status string
		switch {
		case strings.Contains(line, "Reloaded dev plugin"):
			_, path, _ = strings.Cut(line, "Reloaded dev plugin")
			path = strings.TrimPrefix(path, ":")
			status = "reloaded"
		case strings.Contains(line, "Unable to reload development plugin: "):
			_, path, _ = strings.Cut(line, "Unable to reload development plugin: ")
			status = "failed"
		case strings.Contains(line, "Failed to reload dev plugin "):
			_, path, _ = strings.Cut(line, "Failed to reload dev plugin ")
			path, _, _ = strings.Cut(path, ": ")
			status = "failed"
		default:
			if match := runtimeCompileFailure.FindStringSubmatch(line); match != nil {
				path, status = match[1], "failed"
			}
		}
		if status == "" {
			continue
		}
		path = runtimeReloadPath(strings.TrimSpace(path))
		matched := false
		for i, dir := range dirs {
			// A success must name the directory itself. A failure can
			// name a script under that directory, but never a sibling.
			if path != dir && !(status == "failed" && strings.HasPrefix(path, dir+string(filepath.Separator))) {
				continue
			}
			matched = true
			if results[i].Status != "failed" {
				results[i] = runtimeReloadResult{Plugin: dir, Status: status, Detail: line}
			}
		}
		if !matched && status == "failed" {
			results = append(results, runtimeReloadResult{Status: status, Detail: line})
		}
	}
	ok := len(results) > 0
	for _, r := range results {
		ok = ok && r.Status == "reloaded"
	}
	return results, ok
}

func runtimeReload(ctx context.Context, c client, t target, logPath, action string, plugins []string, settle time.Duration, out, errs io.Writer) int {
	fail := func(err error) int { fmt.Fprintln(errs, "mdev:", err); return 1 }
	if settle <= 0 || settle > 30*time.Second {
		return fail(errors.New("reload --settle must be greater than zero and at most 30s"))
	}
	dispatch := func() error {
		_, err := runtimeRequest(ctx, c, t.URL, http.MethodPost, "/api/input/action/"+action, 4096, false)
		return err
	}
	if logPath == "" {
		if err := dispatch(); err != nil {
			return fail(err)
		}
		return encode(out, errs, map[string]any{"sent": []string{action}, "verified": false})
	}
	var dirs []string
	seen := map[string]bool{}
	if action == "ReloadData" {
		for _, dir := range plugins {
			p, err := filepath.Abs(dir)
			if err != nil {
				return fail(err)
			}
			if !seen[p] {
				seen[p] = true
				dirs = append(dirs, p)
			}
		}
		if len(dirs) == 0 {
			return fail(errors.New("JS reload verification requires a dev plugin (--plugin DIR or named session launched with -p)"))
		}
	}
	info, err := os.Stat(logPath)
	if err != nil {
		return fail(err)
	}
	if !info.Mode().IsRegular() {
		return fail(errors.New("reload log must be a regular file"))
	}
	if err := dispatch(); err != nil {
		return fail(err)
	}
	result := map[string]any{"sent": []string{action}}
	var ok bool
	if action == "ReloadData" {
		var results []runtimeReloadResult
		deadline := time.Now().Add(settle)
		// Observe a short quiet period after complete evidence so a C
		// compile failure adjacent to a success line can still win.
		var completeSince time.Time
		for {
			delta, err := smokeLogDelta(logPath, info)
			if err != nil {
				return fail(err)
			}
			results, ok = runtimeReloadEvidence(delta, dirs)
			complete := true
			for _, r := range results {
				complete = complete && r.Status != "timeout"
			}
			now := time.Now()
			if complete && completeSince.IsZero() {
				completeSince = now
			}
			if !complete {
				completeSince = time.Time{}
			}
			if !now.Before(deadline) || (complete && now.Sub(completeSince) >= 100*time.Millisecond) {
				break
			}
			if err := runtimeSleep(ctx, min(100*time.Millisecond, time.Until(deadline))); err != nil {
				return fail(err)
			}
		}
		for i := range results {
			if results[i].Status == "timeout" {
				results[i].Detail += "; plugin not loaded at start? check the log"
			}
		}
		result["plugins"] = results
	} else {
		if err := runtimeSleep(ctx, settle); err != nil {
			return fail(err)
		}
		delta, err := smokeLogDelta(logPath, info)
		if err != nil {
			return fail(err)
		}
		var failures []string
		for _, line := range strings.Split(delta, "\n") {
			if runtimeViewFailure.MatchString(line) {
				failures = append(failures, line)
			}
		}
		ok = len(failures) == 0
		result["glw_errors"] = failures
		result["evidence"] = "observed fresh log for GLW errors (ReloadUI emits no per-plugin results)"
	}
	result["ok"] = ok
	if rc := encode(out, errs, result); rc != 0 {
		return rc
	}
	if !ok {
		return 1
	}
	return 0
}
