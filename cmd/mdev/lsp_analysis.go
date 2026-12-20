package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	lspAnalysisDebounce = 100 * time.Millisecond
	lspDependencyPoll   = 1500 * time.Millisecond
	lspAnalyzerTimeout  = 2 * time.Second
	lspAnalyzerOutput   = 16 << 20
	lspSourceLimit      = 2 << 20
)

type lspDocAnalysis struct {
	generation uint64
	published  uint64
	due        time.Time
	cancel     context.CancelFunc
	digest     [32]byte
	cached     bool
	tokens     []lspToken
	tokenText  string
	claims     map[string][]lspObj
}

type lspAnalysisResult struct {
	definitive bool
	claims     map[string][]lspObj
	tokens     []lspToken // nil on failure; empty non-nil is successful tokenization
}

func (s *lspServer) enqueueAnalysis(uri string) {
	a := s.analysis[uri]
	if a == nil {
		a = &lspDocAnalysis{}
		s.analysis[uri] = a
	}
	if a.cancel != nil {
		a.cancel()
	}
	a.generation++
	a.due = time.Now().Add(lspAnalysisDebounce)
}

func (s *lspServer) closeAnalysis(uri string, send func(lspObj) error) {
	a := s.analysis[uri]
	delete(s.docs, uri)
	delete(s.analysis, uri)
	if a == nil {
		return
	}
	if a.cancel != nil {
		a.cancel()
	}
	touched := map[string][]lspObj{uri: nil}
	for target := range a.claims {
		touched[target] = nil
	}
	s.publishAnalysis(touched, nil, "", send)
}

// Global state is touched only under mu, including generation checks and sends.
// Including documents contribute claims; the included URI never inherits their version.
func (s *lspServer) publishAnalysis(old, current map[string][]lspObj, owner string, send func(lspObj) error) {
	touched := map[string]bool{}
	for uri := range old {
		touched[uri] = true
	}
	for uri := range current {
		touched[uri] = true
	}
	if owner != "" {
		touched[owner] = true
	}
	uris := make([]string, 0, len(touched))
	for uri := range touched {
		uris = append(uris, uri)
	}
	sort.Strings(uris)
	for _, uri := range uris {
		ds := []lspObj{}
		seen := map[string]bool{}
		foreign := false
		owners := make([]string, 0, len(s.analysis))
		for key, a := range s.analysis {
			if a.published == a.generation && len(a.claims[uri]) != 0 {
				owners = append(owners, key)
			}
		}
		sort.Strings(owners)
		for _, key := range owners {
			for _, d := range s.analysis[key].claims[uri] {
				b, _ := json.Marshal(d)
				if !seen[string(b)] {
					ds = append(ds, d)
					seen[string(b)] = true
				}
				foreign = foreign || key != uri
			}
		}
		payload := lspObj{"uri": uri, "diagnostics": ds}
		if d := s.docs[uri]; uri == owner && !foreign && d.Version != nil {
			payload["version"] = *d.Version
		}
		_ = send(lspObj{"method": "textDocument/publishDiagnostics", "params": payload})
	}
}

func (s *lspServer) monitorAnalysis(ctx context.Context, send func(lspObj) error) {
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			s.mu.Lock()
			for !s.shutdown && ctx.Err() == nil && s.running < 2 {
				var uri string
				var next *lspDocAnalysis
				for key, a := range s.analysis {
					if a.cancel == nil && !a.due.After(now) && (next == nil || a.due.Before(next.due) || (a.due.Equal(next.due) && key < uri)) {
						uri, next = key, a
					}
				}
				if next == nil {
					break
				}
				work, cancel := context.WithCancel(ctx)
				next.cancel = cancel
				s.running++
				s.workers.Add(1)
				// The worker holds only a snapshot of immutable configuration and text.
				cfg := lspAnalysisConfig{s.core, s.root, s.skin, s.analyzer, s.metadataPath}
				go s.analyzeDocument(work, cancel, cfg, s.docs[uri], next, next.generation, next.digest, next.cached, send)
			}
			s.mu.Unlock()
		}
	}
}

func (s *lspServer) analyzeDocument(ctx context.Context, cancel context.CancelFunc, cfg lspAnalysisConfig, d lspDocument, owner *lspDocAnalysis, generation uint64, oldDigest [32]byte, cached bool, send func(lspObj) error) {
	defer s.workers.Done()
	defer cancel()
	digest, cacheable := cfg.fingerprint(ctx, d)
	unchanged := cached && cacheable && oldDigest == digest
	var result lspAnalysisResult
	var meta lspMetadata
	var metaErr error
	stable := true
	if !unchanged && ctx.Err() == nil {
		if cfg.metadata != "" {
			meta, metaErr = lspReadMetadata(cfg.metadata)
		}
		result = cfg.analyze(ctx, d, filepath.Dir(lspPath(d.URI)), true)
		if metaErr != nil {
			if result.claims == nil {
				result.claims = map[string][]lspObj{}
			}
			result.claims[d.URI] = append(result.claims[d.URI], lspDiagnostic(d.Text, 0, "movian-lsp", "lsp metadata: "+metaErr.Error()))
		}
		after, _ := cfg.fingerprint(ctx, d)
		stable = after == digest
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.running--
	owner.cancel = nil
	if ctx.Err() != nil || s.shutdown || s.analysis[d.URI] != owner || owner.generation != generation {
		return
	}
	owner.due = time.Now().Add(lspDependencyPoll)
	if unchanged {
		if owner.published != generation {
			owner.published = generation
			s.publishAnalysis(nil, owner.claims, d.URI, send)
		}
		return
	}
	if !stable {
		owner.due = time.Now().Add(lspAnalysisDebounce)
		return
	}
	if cfg.metadata != "" {
		// Do not serve stale hover/completion metadata when a replacement is broken.
		s.meta = meta
		if metaErr != nil {
			s.meta = lspMetadata{}
		}
	}
	if result.tokens != nil {
		owner.tokens = result.tokens
		owner.tokenText = d.Text
	}
	owner.cached, owner.digest, owner.published = cacheable, digest, generation
	old := owner.claims
	owner.claims = result.claims
	s.publishAnalysis(old, result.claims, d.URI, send)
}

func (s *lspServer) editorTokens(d lspDocument) []lspToken {
	if a := s.analysis[d.URI]; a != nil && a.published == a.generation {
		return a.tokens
	}
	return nil
}

func (s *lspServer) editorTokenText(d lspDocument) string {
	if a := s.analysis[d.URI]; a != nil && a.tokens != nil {
		return a.tokenText
	}
	return d.Text
}

type lspAnalysisConfig struct {
	core, root, skin, analyzer, metadata string
}

func lspReadMetadata(path string) (lspMetadata, error) {
	var meta lspMetadata
	data, err := lspReadRegular(path, 64<<20)
	if err == nil {
		err = json.Unmarshal(data, &meta)
		if err == nil && bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
			err = errors.New("expected a metadata object")
		}
	}
	return meta, err
}

func lspOpenRegular(path string, limit int64) (*os.File, error) {
	f, err := lspOpenInput(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || info.Size() > limit) {
		err = fmt.Errorf("%s is not a regular file of at most %d bytes", path, limit)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func lspReadRegular(path string, limit int64) ([]byte, error) {
	f, err := lspOpenRegular(path, limit)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s exceeded %d bytes while reading", path, limit)
	}
	return b, err
}

type lspLimitedBuffer struct{ bytes.Buffer }

func (w *lspLimitedBuffer) Write(p []byte) (int, error) {
	if len(p) > lspAnalyzerOutput-w.Len() {
		return 0, errors.New("analyzer output exceeds 16 MiB")
	}
	return w.Buffer.Write(p)
}

func (c lspAnalysisConfig) invoke(ctx context.Context, mode, snapshot string) ([]byte, error) {
	call, cancel := context.WithTimeout(ctx, lspAnalyzerTimeout)
	defer cancel()
	cmd := exec.CommandContext(call, c.analyzer, mode, "--root", c.root, "--skin", c.skin, snapshot)
	cmd.Dir = c.core
	cmd.WaitDelay = 100 * time.Millisecond
	var out lspLimitedBuffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.Bytes(), lspInvocationError(err, call.Err())
}

// An analyzer that completed successfully just before cancellation supplied a
// real answer. Only normalize a failed process result to cancellation/timeout.
func lspInvocationError(runErr, contextErr error) error {
	if runErr != nil && contextErr != nil {
		return contextErr
	}
	return runErr
}

func lspDiagnostic(sourceText string, line int, source, msg string) lspObj {
	if line < 0 {
		line = 0
	}
	return lspObj{"range": lspRange(line, 0, lspLen(lspLine(lspDocument{Text: sourceText}, line))), "severity": 1, "source": source, "message": msg}
}

func (c lspAnalysisConfig) analyze(ctx context.Context, d lspDocument, tempDir string, tokenize bool) lspAnalysisResult {
	var result lspAnalysisResult
	path := lspPath(d.URI)
	if path == "" || lspConfined(filepath.Dir(path), c.root, c.skin) == "" {
		return lspAnalysisResult{definitive: true}
	}
	if _, err := os.Lstat(path); err == nil && lspConfined(path, c.root, c.skin) == "" {
		return lspAnalysisResult{definitive: true}
	}
	ext := strings.ToLower(filepath.Ext(path))
	mode, source := "--check", "movian-glw"
	switch ext {
	case ".js":
		mode, source = "--js", "duktape"
	case ".view":
	default:
		return lspAnalysisResult{definitive: true}
	}
	fail := func(msg string) lspAnalysisResult {
		result.definitive = false
		result.claims = map[string][]lspObj{d.URI: {lspDiagnostic(d.Text, 0, "movian-lsp", msg)}}
		return result
	}
	if len(d.Text) > lspSourceLimit {
		return fail("buffer exceeds the 2 MiB analyzer limit")
	}
	text := d.Text
	var snap *os.File
	var err error
	jsFallback := false
	adjacent := tempDir != "" && lspNeedsAdjacentSnapshot(text, ext)
	if adjacent {
		// Honor a read-only directory even when running as root in tests.
		if info, e := os.Stat(tempDir); e == nil && info.Mode().Perm()&0222 == 0 {
			err = os.ErrPermission
		} else {
			snap, err = os.CreateTemp(tempDir, lspSnapshotPrefix+"*"+ext)
		}
	}
	if !adjacent || err != nil {
		if adjacent && ext == ".view" {
			text, err = c.fallbackText(path, text)
			if err != nil {
				return fail(err.Error())
			}
		}
		jsFallback = adjacent && ext == ".js"
		snap, err = os.CreateTemp("", lspSnapshotPrefix+"*"+ext)
	}
	if err != nil {
		return fail("unable to create analyzer snapshot: " + err.Error())
	}
	name := snap.Name()
	defer os.Remove(name)
	canonical, _ := filepath.EvalSymlinks(name)
	fromSnapshot := func(raw string) bool {
		p := c.reportedPath(raw)
		return raw == filepath.Base(name) || p == name || (canonical != "" && p == canonical)
	}
	_, err = snap.WriteString(text)
	closeErr := snap.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return fail("unable to write analyzer snapshot: " + err.Error())
	}
	data, checkErr := c.invoke(ctx, mode, name)
	var check struct {
		OK          *bool
		File, Error string
		Line        *int
	}
	valid := json.Unmarshal(data, &check) == nil
	var exit *exec.ExitError
	switch {
	case valid && checkErr == nil && check.OK != nil && *check.OK:
		result.definitive = true
		if jsFallback {
			note := lspDiagnostic(d.Text, 0, "movian-lsp",
				"JavaScript syntax checked; the source directory is not writable, so the snapshot does not preserve the relative require base. Duktape does not resolve modules in this check.")
			note["severity"] = 3
			result.claims = map[string][]lspObj{d.URI: {note}}
		}
	case valid && errors.As(checkErr, &exit) && exit.ExitCode() == 1 &&
		(check.OK == nil || !*check.OK) && check.Line != nil && strings.TrimSpace(check.Error) != "":
		result.definitive = true
		msg := strings.ReplaceAll(check.Error, name, path)
		uri, contents, line := d.URI, d.Text, *check.Line-1
		if check.File != "" && !fromSnapshot(check.File) {
			p := c.includedDiagnosticPath(check.File, path)
			if p != "" {
				if b, err := lspReadRegular(p, lspSourceLimit); err == nil {
					uri, contents = lspURI(p), string(b)
				} else {
					msg, line = "Could not read included file: "+strconv.Quote(check.File), 0
				}
			} else {
				// Analyzer error text may contain content from an unauthorized file.
				include := check.File
				if len(include) > 512 {
					include = include[:512] + "..."
				}
				msg, line = "Analyzer reported an unconfined or unavailable include: "+strconv.Quote(include), 0
			}
		}
		result.claims = map[string][]lspObj{uri: {lspDiagnostic(contents, line, source, msg)}}
	default:
		switch {
		case errors.Is(checkErr, context.DeadlineExceeded):
			result = fail("movian-analyze timed out after 2 seconds")
		case errors.Is(checkErr, os.ErrNotExist):
			result = fail("movian-analyze not found at " + c.analyzer + "; build it or pass --analyzer")
		case checkErr == nil:
			result = fail("movian-analyze returned invalid JSON or an unrecognized result")
		default:
			result = fail(fmt.Sprintf("movian-analyze failed: %v", checkErr))
		}
	}
	if mode == "--check" && tokenize && ctx.Err() == nil {
		data, err := c.invoke(ctx, "--tokens", name)
		var parsed struct{ Tokens []lspToken }
		if err == nil && json.Unmarshal(data, &parsed) == nil && parsed.Tokens != nil {
			result.tokens = slices.DeleteFunc(parsed.Tokens, func(tok lspToken) bool {
				return !fromSnapshot(tok.File)
			})
			for i := range result.tokens {
				result.tokens[i].File = path
			}
		} else if result.claims == nil {
			// A valid --check with a broken tokenizer is not a syntax error.
			msg := "movian-analyze --tokens returned no token stream"
			if errors.Is(err, context.DeadlineExceeded) {
				msg = "movian-analyze --tokens timed out after 2 seconds"
			} else if err != nil {
				msg += ": " + err.Error()
			}
			result = fail(msg)
		} else {
			var tokenExit *exec.ExitError
			var tokenError struct{ Error string }
			if !errors.As(err, &tokenExit) || tokenExit.ExitCode() != 1 ||
				json.Unmarshal(data, &tokenError) != nil || tokenError.Error == "" {
				result.definitive = false
			}
		}
	}
	return result
}

func (c lspAnalysisConfig) reportedPath(path string) string {
	if path == "" {
		return ""
	}
	if strings.Contains(path, "://") {
		return c.include(c.core, path)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(c.core, filepath.FromSlash(path))
	}
	return filepath.Clean(path)
}

func (c lspAnalysisConfig) includedDiagnosticPath(raw, document string) string {
	candidates := []string{c.reportedPath(raw)}
	if !filepath.IsAbs(raw) && !strings.Contains(raw, "://") {
		candidates = append(candidates, filepath.Join(filepath.Dir(document), raw), filepath.Join(c.root, raw))
	}
	for _, candidate := range candidates {
		if p := lspConfined(candidate, c.root, c.skin); lspRegular(p) {
			return p
		}
	}
	return ""
}

func (s *lspServer) diagnostics(ctx context.Context, d lspDocument) []lspObj {
	return s.diagnosticsFrom(ctx, d, filepath.Dir(lspPath(d.URI)))
}

func (s *lspServer) diagnosticsFrom(ctx context.Context, d lspDocument, tempDir string) []lspObj {
	cfg := lspAnalysisConfig{s.core, s.root, s.skin, s.analyzer, s.metadataPath}
	r := cfg.analyze(ctx, d, tempDir, false)
	ds := []lspObj{}
	for _, v := range r.claims {
		ds = append(ds, v...)
	}
	return ds
}

// Directives may follow indentation and appear across lines. Ignore
// comments/strings; only read conservative literal targets, never evaluate GLW.
const (
	lspDoubleQuoted = `"(?:\\.|[^"\\])*"`
	lspSingleQuoted = `'(?:\\.|[^'\\])*'`
	lspTrivia       = `(?:[ \t\r\n]|/\*.*?\*/|//[^\n]*\n)*`
)

var lspDependencies = regexp.MustCompile(`(?s)/\*.*?(?:\*/|$)|//[^\n]*|#` +
	lspTrivia + `(?:include|import)` + lspTrivia + `(` + lspDoubleQuoted + `|` +
	lspSingleQuoted + `)|` + lspDoubleQuoted + `|` + lspSingleQuoted)

func lspIncludeTarget(s string) string {
	// Match the analyzer lexer deescape_cstyle, not Go or JSON escapes.
	var result strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			result.WriteByte(s[i])
			continue
		}
		i++
		if i == len(s) {
			break
		}
		switch s[i] {
		case 'n':
			result.WriteByte('\n')
		case '\\':
			result.WriteByte('\\')
		}
	}
	return result.String()
}

func (c lspAnalysisConfig) include(path, target string) string {
	switch {
	case strings.HasPrefix(target, "dataroot://"):
		return filepath.Join(c.root, filepath.FromSlash(strings.TrimPrefix(target, "dataroot://")))
	case strings.HasPrefix(target, "skin://"):
		return filepath.Join(c.skin, filepath.FromSlash(strings.TrimPrefix(target, "skin://")))
	case strings.HasPrefix(target, "file://"):
		return lspPath(target)
	case strings.Contains(target, "://"):
		return ""
	case filepath.IsAbs(filepath.FromSlash(target)):
		return filepath.Clean(filepath.FromSlash(target))
	default:
		return filepath.Join(filepath.Dir(path), filepath.FromSlash(target))
	}
}

func (c lspAnalysisConfig) fallbackText(path, text string) (string, error) {
	var buf strings.Builder
	last := 0
	for _, match := range lspDependencies.FindAllStringSubmatchIndex(text, -1) {
		if match[2] < 0 {
			continue
		}
		a, b := match[2]+1, match[3]-1
		target := lspIncludeTarget(text[a:b])
		if filepath.IsAbs(filepath.FromSlash(target)) || strings.Contains(target, "://") {
			continue
		}
		p := lspConfined(c.include(path, target), c.root, c.skin)
		if p == "" || strings.ContainsAny(filepath.ToSlash(p), "\"'\r\n") {
			return "", fmt.Errorf("source directory is read-only and relative include %q is missing or outside the workspace/skin", target)
		}
		buf.WriteString(text[last:a])
		buf.WriteString(filepath.ToSlash(p))
		last = b
	}
	buf.WriteString(text[last:])
	return buf.String(), nil
}

// Fingerprint the exact buffer, config and binary/metadata contents plus all
// reachable literal include/imports (including missing-file and path identity).
// Bounds mirror the analyzer depth and cap work for pathological workspaces.
func (c lspAnalysisConfig) fingerprint(ctx context.Context, d lspDocument) ([32]byte, bool) {
	h := sha256.New()
	put := func(v string) { fmt.Fprintf(h, "%d:", len(v)); io.WriteString(h, v) }
	for _, v := range []string{d.URI, d.Text, c.core, c.root, c.skin, c.analyzer, c.metadata} {
		put(v)
	}
	for _, name := range []string{c.analyzer, c.metadata} {
		if name != "" && ctx.Err() == nil {
			digest, err := lspFileDigest(name, 128<<20)
			if err != nil {
				put(err.Error())
			} else {
				h.Write(digest)
			}
		}
	}
	visited := map[string]bool{}
	budget := 16 << 20
	cacheable := true
	var visit func(string, string, int)
	visit = func(path, text string, depth int) {
		for _, match := range lspDependencies.FindAllStringSubmatchIndex(text, -1) {
			if match[2] < 0 {
				continue
			}
			if ctx.Err() != nil || depth >= 32 || len(visited) >= 512 || budget < lspSourceLimit {
				cacheable = false
				return
			}
			p := c.include(path, lspIncludeTarget(text[match[2]+1:match[3]-1]))
			put(p)
			p = lspConfined(p, c.root, c.skin)
			if p == "" || visited[p] {
				continue
			}
			visited[p] = true
			put(p)
			b, err := lspReadRegular(p, int64(min(budget, lspSourceLimit)))
			if err != nil {
				put(err.Error())
				continue
			}
			budget -= len(b)
			put(string(b))
			visit(p, string(b), depth+1)
		}
	}
	if strings.EqualFold(filepath.Ext(lspPath(d.URI)), ".view") && len(d.Text) <= lspSourceLimit {
		visit(lspPath(d.URI), d.Text, 0)
	}
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	return digest, cacheable
}

func lspFileDigest(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s is not a regular file of at most %d bytes", path, limit)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, limit+1))
	if err == nil && n > limit {
		err = fmt.Errorf("%s exceeded %d bytes while reading", path, limit)
	}
	return h.Sum(nil), err
}
