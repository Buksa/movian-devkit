package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

const doctorSelectionPrefix = "MOVIAN-ANALYZE-SELECTION-V1"

var (
	doctorObjectAssignment = regexp.MustCompile(`^\s*MOVIAN_ANALYZE_(CORE|JS|OWN)_OBJS\s*[+?:!]?=`)
	doctorObjectPath       = regexp.MustCompile(`\$[({](BUILDDIR|MOVIAN_ANALYZE_BUILDDIR)[)}]/([A-Za-z0-9_./-]+)\.o`)
	doctorGeneratorPath    = regexp.MustCompile(`\$[({]C[)}]/\$[({]MOVIAN_ANALYZE_DIR[)}]/([A-Za-z0-9_.-]+\.sh)`)
	doctorSelectionMarker  = regexp.MustCompile(doctorSelectionPrefix + `\[([A-Za-z0-9_./ -]*)\]`)
)

func lspDoctorCanonicalPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	clean := filepath.Clean(path)
	// Keep missing prerequisites in the list, including when an ancestor
	// passed to the compiler was a symlink to this checkout.
	for parent := filepath.Dir(clean); parent != "."; parent = filepath.Dir(parent) {
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			if tail, err := filepath.Rel(parent, clean); err == nil {
				return filepath.Join(resolved, tail)
			}
		}
		if filepath.Dir(parent) == parent {
			break
		}
	}
	return clean
}

// Use the first Make rule (not the -MP phony rules); tolerate GCC's escaped
// spaces and line continuations. Compare only prerequisites inside the core.
func lspDoctorPrereqs(data, root string) []string {
	root = lspDoctorCanonicalPath(root)
	data = strings.ReplaceAll(strings.ReplaceAll(data, "\r\n", "\n"), "\\\n", " ")
	for _, line := range strings.Split(data, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rest string
		for i := 0; i < len(line); i++ {
			if line[i] == '\\' && i+1 < len(line) && (line[i+1] == ' ' || line[i+1] == '\t' || line[i+1] == '#') {
				i++
				continue
			}
			if line[i] == ':' && (i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\t') {
				rest = line[i+1:]
				break
			}
		}
		var found []string
		for len(rest) != 0 {
			rest = strings.TrimLeft(rest, " \t")
			if rest == "" {
				break
			}
			var word strings.Builder
			i := 0
			for ; i < len(rest) && rest[i] != ' ' && rest[i] != '\t'; i++ {
				if rest[i] == '\\' && i+1 < len(rest) && strings.ContainsRune(" \t#\\:", rune(rest[i+1])) {
					i++
				}
				word.WriteByte(rest[i])
			}
			rest = rest[i:]
			name := strings.ReplaceAll(word.String(), "$$", "$")
			if !filepath.IsAbs(name) {
				name = filepath.Join(root, name)
			}
			name = lspDoctorCanonicalPath(name)
			if rel, err := filepath.Rel(root, name); err == nil && rel != "." && filepath.IsLocal(rel) {
				found = append(found, name)
			}
		}
		return found
	}
	return nil
}

func (s *lspServer) doctorAnalyzer() (detail string, err error) {
	st, err := os.Stat(s.analyzer)
	if err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("analyzer binary not found or not a regular file: %s", s.analyzer)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0111 == 0 {
		return "", fmt.Errorf("analyzer is not executable: %s", s.analyzer)
	}
	makefile, err := lspReadRegular(filepath.Join(s.core, "Makefile"), 8<<20)
	if err != nil {
		return "", fmt.Errorf("cannot read Makefile for analyzer object selection: %w", err)
	}
	const ownDir = "support/devtools/analyze/"
	var selection []string
	inputs := map[string]bool{}
	inAssignment := false
	for _, raw := range strings.Split(string(makefile), "\n") {
		line, _, _ := strings.Cut(raw, "#")
		if doctorObjectAssignment.MatchString(line) {
			inAssignment = true
		}
		if !inAssignment {
			continue
		}
		for _, m := range doctorObjectPath.FindAllStringSubmatch(line, -1) {
			stem := m[2]
			if m[1] == "MOVIAN_ANALYZE_BUILDDIR" {
				stem = ownDir + stem
			}
			if !filepath.IsLocal(filepath.FromSlash(stem)) {
				return "", fmt.Errorf("analyzer object outside core: %s", stem)
			}
			selection = append(selection, stem+".o")
		}
		inAssignment = strings.HasSuffix(strings.TrimSpace(line), "\\")
	}
	slices.Sort(selection)
	selection = slices.Compact(selection)
	if len(selection) == 0 {
		return "", fmt.Errorf("Makefile names no analyzer objects")
	}
	for _, m := range doctorGeneratorPath.FindAllStringSubmatch(string(makefile), -1) {
		inputs[filepath.Join(s.core, ownDir+m[1])] = true
	}
	// An explicit analyzer can be from a non-default build.* directory.
	buildDir := filepath.Dir(s.analyzer)
	for _, obj := range selection {
		stem := strings.TrimSuffix(obj, ".o")
		source := lspDoctorCanonicalPath(filepath.Join(s.core, filepath.FromSlash(stem+".c")))
		inputs[source] = true
		depfile := filepath.Join(buildDir, filepath.FromSlash(stem+".d"))
		data, e := lspReadRegular(depfile, 4<<20)
		if e != nil {
			return "", fmt.Errorf("cannot tell what the analyzer was compiled against: unreadable depfile %s: %w", depfile, e)
		}
		deps := lspDoctorPrereqs(string(data), s.core)
		if !slices.Contains(deps, source) {
			return "", fmt.Errorf("cannot tell what the analyzer was compiled against: missing source prerequisite in depfile %s", depfile)
		}
		for _, file := range deps {
			inputs[file] = true
		}
	}
	var names []string
	for input := range inputs {
		names = append(names, input)
	}
	slices.Sort(names)
	for _, name := range names {
		info, e := os.Stat(name)
		if e != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("analyzer build input missing or unreadable: %s", name)
		}
		if info.ModTime().After(st.ModTime()) {
			return "", fmt.Errorf("analyzer is older than %s (git checkout can update source timestamps)", name)
		}
	}
	blob, err := lspReadRegular(s.analyzer, 128<<20)
	if err != nil {
		return "", fmt.Errorf("cannot read analyzer selection: %w", err)
	}
	match := doctorSelectionMarker.FindAllSubmatch(blob, 2)
	if len(match) != 1 {
		return "", fmt.Errorf("analyzer selection marker is missing or ambiguous; object selection unknown")
	}
	recorded := strings.Fields(string(match[0][1]))
	slices.Sort(recorded)
	if !slices.Equal(recorded, selection) {
		return "", fmt.Errorf("analyzer embedded object selection does not match Makefile: binary [%s], expected [%s]", strings.Join(recorded, " "), strings.Join(selection, " "))
	}
	return fmt.Sprintf("newer than or as new as all %d inputs, embedded selection matches %d objects", len(names), len(selection)), nil
}

// Probe the same framed entry point an editor uses. Pipes keep requests and
// notifications interleaved; closing both ends on deadline unblocks either
// side even if a regression leaves the other waiting.
type lspDoctorClient struct {
	in  *io.PipeWriter
	out <-chan lspDoctorFrame
	err <-chan error
	id  int
}

type lspDoctorFrame struct {
	JSONRPC, Method string
	ID              int
	Params, Result  json.RawMessage
	Error           json.RawMessage
}

func (c *lspDoctorClient) notify(method string, params lspObj) error {
	return lspWrite(c.in, lspObj{"jsonrpc": "2.0", "method": method, "params": params})
}

func lspDoctorReadFrames(ctx context.Context, r io.Reader) (<-chan lspDoctorFrame, <-chan error) {
	frames := make(chan lspDoctorFrame, 16)
	failure := make(chan error, 1)
	go func() {
		defer close(frames)
		reader := bufio.NewReaderSize(r, 8192)
		for {
			var f lspDoctorFrame
			data, err := lspRead(reader)
			if err == nil {
				if err = json.Unmarshal(data, &f); err != nil || f.JSONRPC != "2.0" {
					err = fmt.Errorf("bad JSON-RPC reply: %s", data)
				}
			}
			if err != nil {
				failure <- err
				return
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				failure <- ctx.Err()
				return
			}
		}
	}()
	return frames, failure
}

func (c *lspDoctorClient) read() (lspDoctorFrame, error) {
	f, ok := <-c.out
	if !ok {
		return f, <-c.err
	}
	return f, nil
}

func (c *lspDoctorClient) request(method string, params lspObj) (json.RawMessage, error) {
	c.id++
	err := lspWrite(c.in, lspObj{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	for {
		f, err := c.read()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		if f.Method == "textDocument/publishDiagnostics" && f.ID == 0 {
			continue
		}
		if f.ID != c.id || len(f.Error) != 0 || len(f.Result) == 0 {
			return nil, fmt.Errorf("%s: unexpected framed reply (id %d, error %s)", method, f.ID, f.Error)
		}
		return f.Result, nil
	}
}

func (c *lspDoctorClient) document(uri, text string, open bool) error {
	if open {
		return c.notify("textDocument/didOpen", lspObj{"textDocument": lspObj{"uri": uri, "version": 1, "text": text}})
	}
	return c.notify("textDocument/didSave", lspObj{"textDocument": lspObj{"uri": uri}, "text": text})
}

func (c *lspDoctorClient) diagnostic(uri, source string, line int) error {
	for {
		f, err := c.read()
		if err != nil {
			return fmt.Errorf("waiting for %s diagnostics: %w", uri, err)
		}
		if f.ID != 0 || f.Method != "textDocument/publishDiagnostics" {
			return fmt.Errorf("expected diagnostics notification, got %s", f.Method)
		}
		var p struct {
			URI         string
			Diagnostics []struct {
				Source, Message string
				Range           struct{ Start lspPosition }
			}
		}
		if err := json.Unmarshal(f.Params, &p); err != nil {
			return err
		}
		if p.URI != uri {
			continue
		}
		if source == "" && p.Diagnostics != nil && len(p.Diagnostics) == 0 {
			return nil
		}
		if source != "" && len(p.Diagnostics) == 1 {
			d := p.Diagnostics[0]
			if d.Source == source && d.Range.Start.Line == line && strings.TrimSpace(d.Message) != "" {
				return nil
			}
		}
		return fmt.Errorf("unexpected diagnostics, expected source %q at zero-based line %d (empty source means clear): %s", source, line, f.Params)
	}
}

func (s *lspServer) doctorProbes(ctx context.Context, work string, out io.Writer) error {
	var expected []string
	for _, widget := range s.meta.GLW.Widgets {
		if widget.Registered {
			expected = append(expected, widget.Name)
			expected = append(expected, widget.Aliases...)
		}
	}
	slices.Sort(expected)
	expected = slices.Compact(expected)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	defer inW.Close()
	defer outR.Close()
	defer inR.Close()
	defer outW.Close()
	stop := context.AfterFunc(ctx, func() {
		_ = inW.CloseWithError(ctx.Err())
		_ = outR.CloseWithError(ctx.Err())
	})
	defer stop()
	done := make(chan int, 1)
	var stderr bytes.Buffer
	go func() {
		defer outW.Close()
		defer inR.Close()
		done <- s.serve(ctx, inR, outW, &stderr)
	}()
	// Do not leave a running in-process server on any failed probe.
	finished := false
	defer func() {
		if !finished {
			cancel()
			_ = inW.Close()
			_ = outR.Close()
			<-done
		}
	}()

	frames, frameErr := lspDoctorReadFrames(ctx, outR)
	c := lspDoctorClient{in: inW, out: frames, err: frameErr}
	raw, err := c.request("initialize", lspObj{"rootUri": lspURI(work)})
	if err != nil {
		return err
	}
	var init struct {
		ServerInfo   struct{ Name string }
		Capabilities struct {
			TextDocumentSync struct {
				Change int
				Save   struct{ IncludeText bool }
			}
			CompletionProvider struct{ TriggerCharacters []string }
		}
	}
	if err := json.Unmarshal(raw, &init); err != nil || init.ServerInfo.Name != "movian-lsp" ||
		init.Capabilities.TextDocumentSync.Change != 1 || !init.Capabilities.TextDocumentSync.Save.IncludeText ||
		!slices.Equal(init.Capabilities.CompletionProvider.TriggerCharacters, []string{".", "$", "/"}) {
		return fmt.Errorf("unexpected initialize contract: %s", raw)
	}
	if err := c.notify("initialized", lspObj{}); err != nil {
		return err
	}

	view := lspURI(filepath.Join(work, "doctor.view"))
	if err := c.document(view, "", true); err != nil {
		return err
	}
	if err := c.diagnostic(view, "", 0); err != nil {
		return err
	}
	if err := c.document(view, "\n@\n", false); err != nil {
		return err
	}
	if err := c.diagnostic(view, "movian-glw", 1); err != nil {
		return err
	}
	fmt.Fprintln(out, "OK lsp analyzer .view: valid input and syntax rejection")
	if err := c.document(view, "widget(", false); err != nil {
		return err
	}
	doc := func(uri string) lspObj { return lspObj{"uri": uri} }
	raw, err = c.request("textDocument/completion", lspObj{
		"textDocument": doc(view), "position": lspObj{"line": 0, "character": len("widget(")},
	})
	if err != nil {
		return err
	}
	var items []struct{ Label string }
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return fmt.Errorf("widget completion did not return a list: %s", raw)
	}
	var labels []string
	for _, item := range items {
		labels = append(labels, item.Label)
	}
	if len(expected) == 0 || !slices.Equal(labels, expected) {
		return fmt.Errorf("widget completion differs from registered metadata: got %v, want %v", labels, expected)
	}
	fmt.Fprintln(out, "OK lsp completion: exact registered widgets and aliases")
	if err := c.notify("textDocument/didClose", lspObj{"textDocument": doc(view)}); err != nil {
		return err
	}

	js := lspURI(filepath.Join(work, "doctor.js"))
	page := lspConfined(filepath.Join(s.core, "res", "ecmascript", "modules", "movian", "page.js"), s.core)
	if st, err := os.Stat(page); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("metadata-backed definition probe lacks res/ecmascript/modules/movian/page.js in core checkout")
	}
	if err := c.document(js, "var valid = 1;\nvar identity = (x) => x;\n", true); err != nil {
		return err
	}
	if err := c.diagnostic(js, "duktape", 1); err != nil {
		return err
	}
	const clean = "var page = require('movian/page');\n"
	if err := c.document(js, clean, false); err != nil {
		return err
	}
	if err := c.diagnostic(js, "", 0); err != nil {
		return err
	}
	raw, err = c.request("textDocument/definition", lspObj{
		"textDocument": doc(js), "position": lspObj{"line": 0, "character": strings.Index(clean, "movian/page") + 2},
	})
	if err != nil {
		return err
	}
	var definitions []struct{ URI string }
	if err := json.Unmarshal(raw, &definitions); err != nil || len(definitions) != 1 || definitions[0].URI != lspURI(page) {
		return fmt.Errorf("movian/page definition probe failed: %s", raw)
	}
	fmt.Fprintln(out, "OK lsp analyzer .js: Duktape rejection, didSave clears, movian/page definition")
	if err := c.notify("textDocument/didClose", lspObj{"textDocument": doc(js)}); err != nil {
		return err
	}
	raw, err = c.request("shutdown", lspObj{})
	if err != nil || string(raw) != "null" {
		return fmt.Errorf("shutdown did not return null: %s (%v)", raw, err)
	}
	if err := c.notify("exit", lspObj{}); err != nil {
		return err
	}
	code := <-done
	finished = true
	if code != 0 || stderr.Len() != 0 {
		return fmt.Errorf("server exit status %d, stderr: %s", code, stderr.String())
	}
	fmt.Fprintln(out, "OK lsp initialize/shutdown: framed JSON-RPC")
	return nil
}

func (s *lspServer) doctor(ctx context.Context, out, errs io.Writer) int {
	detail, err := s.doctorAnalyzer()
	if err != nil {
		fmt.Fprintf(errs, "FAIL movian-analyze: %v; rebuild the analyzer in this core checkout\n", err)
		return 1
	}
	fmt.Fprintln(out, "OK movian-analyze:", detail)
	if len(s.meta.GLW.Widgets) == 0 || len(s.meta.GLW.Functions) == 0 || len(s.meta.JS.Modules) == 0 {
		fmt.Fprintln(errs, "FAIL metadata: missing GLW widgets, GLW functions, or JS modules")
		return 1
	}
	fmt.Fprintln(out, "OK metadata: indexed GLW widgets, GLW functions and JS modules")
	fmt.Fprintln(out, "NOT CHECKED metadata generator freshness (.d.ts and gen.py --check are outside native doctor scope)")
	work, err := os.MkdirTemp("", "mdev-lsp-doctor-")
	if err == nil {
		defer os.RemoveAll(work)
		err = s.doctorProbes(ctx, work, out)
	}
	if err != nil {
		fmt.Fprintln(errs, "FAIL native LSP probe:", err)
		return 1
	}
	return 0
}
