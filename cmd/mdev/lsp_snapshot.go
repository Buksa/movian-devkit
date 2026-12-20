package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const lspSnapshotPrefix = ".movian-lsp-"

var lspSnapshotName = regexp.MustCompile(`^\.movian-lsp-[0-9]+\.(view|js)$`)

func lspSweepSnapshots(ctx context.Context, root string, now time.Time) {
	// Only sweep the resolved workspace, not neighboring files, system temp,
	// or an entire volume. Never follow a symlink entry.
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil || !filepath.IsAbs(resolved) || filepath.Dir(resolved) == resolved {
		return
	}
	cutoff := now.Add(-10 * time.Minute)
	entries := 0
	_ = filepath.WalkDir(resolved, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil || entries >= 20000 {
			return fs.SkipAll
		}
		entries++
		if err != nil {
			return nil
		}
		if d.IsDir() && path != resolved && (strings.HasPrefix(d.Name(), ".") ||
			d.Name() == "node_modules" || strings.HasPrefix(d.Name(), "build")) {
			return fs.SkipDir
		}
		if d.Type().IsRegular() && lspSnapshotName.MatchString(d.Name()) {
			if info, err := d.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(path)
			}
		}
		return nil
	})
}

func lspNeedsAdjacentSnapshot(text, ext string) bool {
	if ext == ".view" {
		for _, match := range lspDependencies.FindAllStringSubmatchIndex(text, -1) {
			if match[2] < 0 {
				continue
			}
			target := lspIncludeTarget(text[match[2]+1 : match[3]-1])
			if !filepath.IsAbs(filepath.FromSlash(target)) && !strings.Contains(target, "://") {
				return true
			}
		}
		return false
	}
	// Duktape compiles, but never executes require. Preserve relative literal
	// require context if available; do not pretend the fallback resolves it.
	if !strings.Contains(text, "require") {
		return false
	}
	const (
		code = iota
		require
		paren
		literal
	)
	state := code
	last := ""
	for _, token := range lspLexPattern.FindAllString(text, -1) {
		if strings.HasPrefix(token, "//") || strings.HasPrefix(token, "/*") {
			continue
		}
		switch {
		case state == literal && token == ")":
			return true
		case state == require && token == "(":
			state = paren
		case state == paren && len(token) > 3 && (token[0] == '\'' || token[0] == '"') &&
			token[0] == token[len(token)-1] && !strings.Contains(token, "\\") &&
			(strings.HasPrefix(token[1:], "./") || strings.HasPrefix(token[1:], "../")):
			state = literal
		case token == "require" && last != ".":
			state = require
		default:
			state = code
		}
		last = token
	}
	return false
}
