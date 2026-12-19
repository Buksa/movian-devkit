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
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

type lspObj = map[string]any
type lspSource struct {
	File string
	Line int
}
type lspRecord struct {
	Name, ValueType, Meaning, Condition string
	Registered, Variadic                bool
	Nargs                               int
	Aliases, EnumValues                 []string
	Source                              lspSource
}
type lspMetadata struct {
	GLW struct{ Functions, Attributes, Scopes, Widgets []lspRecord }
	JS  struct{ Modules []lspRecord }
}
type lspDocument struct {
	URI     string
	Text    string
	Version *int
}
type lspPosition struct{ Line, Character int }
type lspParams struct {
	RootURI          string
	WorkspaceFolders []struct{ URI string }
	TextDocument     lspDocument
	Position         lspPosition
	Query            string
	Text             *string
	ContentChanges   []struct {
		Text  string
		Range *json.RawMessage
	}
}
type lspServer struct {
	core, root, skin, analyzer string
	meta                       lspMetadata
	docs                       map[string]lspDocument
	shutdown, initialized      bool
}

func runLSPCommand(ctx context.Context, args []string, in io.Reader, out, errs io.Writer) (int, bool) {
	if len(args) == 0 || (args[0] != "lsp" && args[0] != "movian-lsp") {
		return 0, false
	}
	usage := func() {
		fmt.Fprintln(errs, "Usage: mdev lsp {serve --stdio|doctor} [--core PATH] [--metadata FILE] [--analyzer FILE]")
	}
	rest := args[1:]
	mode := "serve"
	if len(rest) > 0 && (rest[0] == "serve" || rest[0] == "doctor") {
		mode, rest = rest[0], rest[1:]
	}
	fs := flag.NewFlagSet("lsp "+mode, flag.ContinueOnError)
	fs.SetOutput(errs)
	core := fs.String("core", os.Getenv("MOVIAN_CORE"), "Movian core checkout")
	md := fs.String("metadata", "", "metadata JSON")
	an := fs.String("analyzer", "", "movian-analyze executable")
	stdio := fs.Bool("stdio", false, "serve via stdin/stdout")
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, true
		}
		return 2, true
	}
	if fs.NArg() != 0 || (mode == "serve" && !*stdio) {
		usage()
		return 2, true
	}
	abs, analyzer, err := resolveAnalyzerPaths(*core, *an)
	if err != nil {
		fmt.Fprintln(errs, err)
		return 1, true
	}
	if *md == "" {
		*md = filepath.Join(abs, "generated", "movian-metadata.json")
	}
	f, err := os.Open(*md)
	if err != nil {
		fmt.Fprintln(errs, "lsp metadata:", err)
		return 1, true
	}
	defer f.Close()
	s := lspServer{core: abs, root: abs, skin: filepath.Join(abs, "glwskins", "flat"), analyzer: analyzer, docs: map[string]lspDocument{}}
	if err := json.NewDecoder(io.LimitReader(f, 64<<20)).Decode(&s.meta); err != nil {
		fmt.Fprintln(errs, "lsp metadata:", err)
		return 1, true
	}
	if mode == "doctor" {
		return s.doctor(ctx, out, errs), true
	}
	return s.serve(ctx, in, out, errs), true
}

// resolveAnalyzerPaths uses the same checkout and binary defaults in lsp and check.
func resolveAnalyzerPaths(core, analyzer string) (string, string, error) {
	if core == "" {
		core = "."
	}
	abs, err := filepath.Abs(core)
	if err != nil {
		return "", "", err
	}
	if analyzer == "" {
		analyzer = filepath.Join(abs, "build.debug", "movian-analyze")
	}
	analyzer, err = filepath.Abs(analyzer)
	return abs, analyzer, err
}

func lspRead(r *bufio.Reader) ([]byte, error) {
	n := -1
	for i := 0; i < 32; i++ {
		h, err := r.ReadSlice('\n')
		if err != nil {
			if i == 0 && len(h) == 0 && err == io.EOF {
				return nil, io.EOF
			}
			return nil, fmt.Errorf("invalid LSP headers: %w", err)
		}
		line := strings.TrimSpace(string(h))
		if line == "" {
			if n < 0 {
				return nil, errors.New("missing Content-Length")
			}
			data := make([]byte, n)
			_, err = io.ReadFull(r, data)
			return data, err
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			return nil, errors.New("invalid LSP header")
		}
		if strings.EqualFold(key, "Content-Length") {
			if n >= 0 {
				return nil, errors.New("duplicate Content-Length")
			}
			n, err = strconv.Atoi(strings.TrimSpace(val))
			if err != nil || n < 0 || n > 16<<20 {
				return nil, errors.New("invalid Content-Length")
			}
		}
	}
	return nil, errors.New("too many LSP headers")
}
func lspWrite(w io.Writer, x any) error {
	b, e := json.Marshal(x)
	if e != nil {
		return e
	}
	if _, e = fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(b)); e != nil {
		return e
	}
	_, e = w.Write(b)
	return e
}
func (s *lspServer) serve(ctx context.Context, in io.Reader, out, errs io.Writer) int {
	r := bufio.NewReaderSize(in, 8192)
	send := func(x lspObj) error { x["jsonrpc"] = "2.0"; return lspWrite(out, x) }
	for ctx.Err() == nil {
		b, err := lspRead(r)
		if err == io.EOF {
			break
		}
		if err != nil {
			fmt.Fprintln(errs, "lsp:", err)
			return 1
		}
		var m struct {
			JSONRPC, Method string
			ID, Params      json.RawMessage
		}
		if err = json.Unmarshal(b, &m); err != nil {
			if send(lspObj{"id": nil, "error": lspObj{"code": -32700, "message": "Parse error"}}) != nil {
				return 1
			}
			continue
		}
		if m.JSONRPC != "2.0" || m.Method == "" {
			if send(lspObj{"id": nil, "error": lspObj{"code": -32600, "message": "Invalid Request"}}) != nil {
				return 1
			}
			continue
		}
		var p lspParams
		if len(m.Params) > 0 {
			err = json.Unmarshal(m.Params, &p)
		}
		if m.Method == "exit" {
			break
		}
		var result any
		code := 0
		if err != nil {
			code = -32602
		} else {
			result, code = s.handle(ctx, m.Method, p, send)
		}
		if len(m.ID) > 0 {
			resp := lspObj{"id": m.ID}
			if code != 0 {
				resp["error"] = lspObj{"code": code, "message": map[int]string{-32601: "Method not found", -32602: "Invalid params", -32600: "Invalid request", -32002: "Server not initialized"}[code]}
			} else {
				resp["result"] = result
			}
			if err := send(resp); err != nil {
				fmt.Fprintln(errs, "lsp:", err)
				return 1
			}
		}
	}
	if s.shutdown {
		return 0
	}
	return 1
}
func (s *lspServer) handle(ctx context.Context, m string, p lspParams, send func(lspObj) error) (any, int) {
	switch m {
	case "initialize":
		if s.initialized {
			return nil, -32600
		}
		s.initialized = true
		for _, f := range p.WorkspaceFolders {
			if root := lspPath(f.URI); root != "" {
				s.root = root
				break
			}
		}
		if len(p.WorkspaceFolders) == 0 {
			if root := lspPath(p.RootURI); root != "" {
				s.root = root
			}
		}
		return lspObj{"serverInfo": lspObj{"name": "movian-lsp", "version": version}, "capabilities": lspObj{"textDocumentSync": lspObj{"openClose": true, "change": 1, "save": lspObj{"includeText": true}}, "documentSymbolProvider": true, "workspaceSymbolProvider": true, "hoverProvider": true, "definitionProvider": true, "completionProvider": lspObj{"triggerCharacters": []string{".", "$", "/"}}, "signatureHelpProvider": lspObj{"triggerCharacters": []string{"(", ","}}}}, 0
	}
	if !s.initialized {
		return nil, -32002
	}
	if s.shutdown {
		return nil, -32600
	}
	d, exists := s.docs[p.TextDocument.URI]
	switch m {
	case "shutdown":
		s.shutdown = true
		return nil, 0
	case "initialized", "$/cancelRequest", "$/setTrace":
		return nil, 0
	case "textDocument/didOpen", "textDocument/didChange", "textDocument/didSave", "textDocument/didClose":
		switch m {
		case "textDocument/didOpen":
			d = p.TextDocument
		case "textDocument/didChange":
			if !exists || (d.Version != nil && p.TextDocument.Version != nil && *p.TextDocument.Version <= *d.Version) {
				return nil, 0
			}
			for _, change := range p.ContentChanges {
				if change.Range != nil {
					return nil, -32602
				}
				d.Text = change.Text
			}
			d.Version = p.TextDocument.Version
		case "textDocument/didSave":
			if !exists {
				return nil, 0
			}
			if p.Text != nil {
				d.Text = *p.Text
			}
		case "textDocument/didClose":
			delete(s.docs, p.TextDocument.URI)
			_ = send(lspObj{"method": "textDocument/publishDiagnostics", "params": lspObj{"uri": p.TextDocument.URI, "diagnostics": []any{}}})
			return nil, 0
		}
		if d.URI == "" {
			return nil, -32602
		}
		s.docs[d.URI] = d
		payload := lspObj{"uri": d.URI, "diagnostics": s.diagnostics(ctx, d)}
		if d.Version != nil {
			payload["version"] = d.Version
		}
		_ = send(lspObj{"method": "textDocument/publishDiagnostics", "params": payload})
		return nil, 0
	case "workspace/symbol":
		results := []lspObj{}
		for _, doc := range s.docs {
			for _, sym := range lspSymbols(doc) {
				name, _ := sym["name"].(string)
				if strings.Contains(strings.ToLower(name), strings.ToLower(p.Query)) {
					results = append(results, lspObj{"name": name, "kind": sym["kind"], "location": lspObj{"uri": doc.URI, "range": sym["range"]}})
				}
			}
		}
		sort.Slice(results, func(i, j int) bool { return fmt.Sprint(results[i]) < fmt.Sprint(results[j]) })
		return results, 0
	case "textDocument/documentSymbol":
		return lspSymbols(d), 0
	case "textDocument/hover", "textDocument/definition", "textDocument/completion", "textDocument/signatureHelp":
		if !exists {
			if m == "textDocument/completion" {
				return []any{}, 0
			}
			return nil, 0
		}
		return s.editor(m, d, p.Position), 0
	default:
		return nil, -32601
	}
}
func lspPath(uri string) string {
	u, e := url.Parse(uri)
	if e != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	p := filepath.FromSlash(u.Path)
	if len(p) > 2 && p[2] == ':' {
		p = p[1:]
	}
	if !filepath.IsAbs(p) {
		return ""
	}
	return p
}
func lspURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}
func lspConfined(path string, roots ...string) string {
	p, e := filepath.EvalSymlinks(path)
	if e != nil {
		return ""
	}
	for _, v := range roots {
		r, e := filepath.EvalSymlinks(v)
		if e != nil {
			continue
		}
		rel, e := filepath.Rel(r, p)
		if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return p
		}
	}
	return ""
}
func lspRange(line, a, b int) lspObj {
	return lspObj{"start": lspObj{"line": line, "character": a}, "end": lspObj{"line": line, "character": b}}
}
func lspLen(s string) int { return len(utf16.Encode([]rune(s))) }
func lspLine(d lspDocument, line int) string {
	lines := strings.Split(strings.ReplaceAll(d.Text, "\r\n", "\n"), "\n")
	if line < 0 || line >= len(lines) {
		return ""
	}
	return lines[line]
}
func lspOffset(s string, n int) int {
	if n < 0 {
		return -1
	}
	for i, r := range s {
		if n == 0 {
			return i
		}
		if r > 0xffff {
			n -= 2
		} else {
			n--
		}
		if n < 0 {
			return -1
		}
	}
	if n == 0 {
		return len(s)
	}
	return -1
}
func (s *lspServer) diagnostics(ctx context.Context, d lspDocument) []lspObj {
	// Editor buffers stay next to their original file so relative includes resolve.
	return s.diagnosticsFrom(ctx, d, filepath.Dir(lspPath(d.URI)))
}

func (s *lspServer) diagnosticsFrom(ctx context.Context, d lspDocument, tempDir string) []lspObj {
	empty := []lspObj{}
	path := lspPath(d.URI)
	fail := func(line int, msg string) []lspObj {
		if line < 0 {
			line = 0
		}
		return []lspObj{{"range": lspRange(line, 0, lspLen(lspLine(d, line))), "severity": 1, "source": "movian-lsp", "message": msg}}
	}
	if path == "" || lspConfined(filepath.Dir(path), s.root, s.skin) == "" {
		return empty
	}
	ext := strings.ToLower(filepath.Ext(path))
	mode := "--check"
	if ext == ".js" {
		mode = "--js"
	} else if ext != ".view" {
		return empty
	}
	snap, e := os.CreateTemp(tempDir, ".movian-lsp-*"+ext)
	if e != nil {
		return fail(0, e.Error())
	}
	defer os.Remove(snap.Name())
	_, e = snap.WriteString(d.Text)
	closeErr := snap.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		return fail(0, e.Error())
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.analyzer, mode, "--root", s.root, "--skin", s.skin, snap.Name())
	cmd.Dir = s.core
	cmd.WaitDelay = time.Second
	data, e := cmd.Output()
	var result struct {
		OK          *bool
		File, Error string
		Line        int
	}
	invalid := func() []lspObj {
		return fail(0, fmt.Sprintf("movian-analyze did not return a result: %v", e))
	}
	if json.Unmarshal(data, &result) != nil {
		return invalid()
	}
	if result.OK != nil && *result.OK {
		if e != nil {
			return invalid()
		}
		return empty
	}
	// The C GLW and JS analyzer modes emit {file,line,error} on exit 1, without an ok
	// field. Do not confuse its valid syntax rejection with a broken analyzer.
	var exit *exec.ExitError
	if strings.TrimSpace(result.Error) == "" ||
		(result.OK == nil && (!errors.As(e, &exit) || exit.ExitCode() != 1)) {
		return invalid()
	}
	message := strings.ReplaceAll(result.Error, snap.Name(), path)
	line := result.Line - 1
	if result.File != "" && filepath.Base(result.File) != filepath.Base(snap.Name()) {
		message = fmt.Sprintf("%s:%d: %s", result.File, result.Line, message)
		line = 0
	}
	return fail(line, message)
}

var lspMacro = regexp.MustCompile(`^\s*#\s*define\s+([A-Za-z_]\w*)`)
var lspIdent = regexp.MustCompile(`[A-Za-z_$][A-Za-z_0-9$]*`)
var lspInclude = regexp.MustCompile(`^\s*#\s*(?:include|import)\s+["']([^"']*)["']?`)
var lspRequire = regexp.MustCompile(`\brequire\s*\(\s*["']([^"']+)["']\s*\)`)
var lspCall = regexp.MustCompile(`([A-Za-z_]\w*)\s*\(([^()]*)$`)
var lspScope = regexp.MustCompile(`\$[A-Za-z_0-9]*$`)
var lspChild = regexp.MustCompile(`\$[A-Za-z_]\w*\.[A-Za-z_0-9.]*$`)
var lspEnum = regexp.MustCompile(`^\s*([A-Za-z_]\w*)\s*:\s*\w*$`)
var lspWidget = regexp.MustCompile(`\bwidget\s*\(\s*\w*$`)

func lspSymbols(d lspDocument) []lspObj {
	out := []lspObj{}
	for i, line := range strings.Split(d.Text, "\n") {
		if loc := lspMacro.FindStringSubmatchIndex(line); loc != nil {
			a, b := loc[2], loc[3]
			out = append(out, lspObj{"name": line[a:b], "kind": 12, "range": lspRange(i, 0, lspLen(line)), "selectionRange": lspRange(i, lspLen(line[:a]), lspLen(line[:b]))})
		}
	}
	return out
}
func lspLocation(p string, line int) []lspObj {
	if line < 0 {
		line = 0
	}
	return []lspObj{{"uri": lspURI(p), "range": lspRange(line, 0, 0)}}
}
func lspSignature(r lspRecord) string {
	if r.Variadic {
		return r.Name + "(...args)"
	}
	args := []string{}
	for i := 0; i < r.Nargs && i < 100; i++ {
		args = append(args, fmt.Sprintf("arg%d", i+1))
	}
	return r.Name + "(" + strings.Join(args, ", ") + ")"
}
func (s *lspServer) includeBase(path, target string) (string, string) {
	if v, ok := strings.CutPrefix(target, "skin://"); ok {
		return s.skin, v
	}
	if v, ok := strings.CutPrefix(target, "dataroot://"); ok {
		return s.root, v
	}
	if strings.HasPrefix(target, "file://") {
		return "", lspPath(target)
	}
	if strings.Contains(target, "://") {
		return "", ""
	}
	p := filepath.FromSlash(target)
	if filepath.IsAbs(p) {
		return "", p
	}
	return filepath.Dir(path), p
}

// lspCodeAt distinguishes a code position from comments and quoted literals.
func lspCodeAt(d lspDocument, line, off int) bool {
	text := strings.ReplaceAll(d.Text, "\r\n", "\n")
	for i := 0; i < line; i++ {
		n := strings.IndexByte(text, '\n')
		if n < 0 {
			return false
		}
		off += n + 1
		text = text[n+1:]
	}
	full := strings.ReplaceAll(d.Text, "\r\n", "\n")
	if off < 0 || off > len(full) {
		return false
	}
	var quote byte
	var block, single, escaped bool
	for i := 0; i < off; i++ {
		c := full[i]
		if single {
			single = c != '\n'
			continue
		}
		if block {
			if c == '*' && i+1 < off && full[i+1] == '/' {
				block = false
				i++
			}
			continue
		}
		if quote != 0 {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case 39, 34, 96:
			quote = c
		case '/':
			if i+1 < off {
				switch full[i+1] {
				case '/':
					single = true
					i++
				case '*':
					block = true
					i++
				}
			}
		}
	}
	return !single && !block && quote == 0
}

func (s *lspServer) editor(m string, d lspDocument, pos lspPosition) any {
	line := lspLine(d, pos.Line)
	off := lspOffset(line, pos.Character)
	if off < 0 {
		return nil
	}
	prefix := line[:off]
	path := lspPath(d.URI)
	js := strings.EqualFold(filepath.Ext(path), ".js")
	var word string
	for _, span := range lspIdent.FindAllStringIndex(line, -1) {
		if span[0] <= off && off <= span[1] {
			word = line[span[0]:span[1]]
			break
		}
	}
	groups := [][]lspRecord{s.meta.GLW.Functions, s.meta.GLW.Attributes, s.meta.GLW.Widgets, s.meta.GLW.Scopes}
	switch m {
	case "textDocument/hover":
		if js || !lspCodeAt(d, pos.Line, off) {
			return nil
		}
		for i, g := range groups {
			for _, r := range g {
				match := strings.TrimPrefix(word, "$") == r.Name
				for _, a := range r.Aliases {
					match = match || a == word
				}
				if !match {
					continue
				}
				sig := r.Name
				if i == 0 {
					sig = lspSignature(r)
				}
				if i == 1 {
					sig += ": " + r.ValueType
				}
				doc := "```glw\n" + sig + "\n```"
				if r.Source.File != "" {
					doc += fmt.Sprintf("\n\nDefined in `%s:%d`.", r.Source.File, r.Source.Line)
				}
				if r.Condition != "" {
					doc += "\n\nAvailable under `" + r.Condition + "`."
				}
				return lspObj{"contents": lspObj{"kind": "markdown", "value": doc}}
			}
		}
	case "textDocument/definition":
		if js {
			for _, span := range lspRequire.FindAllStringSubmatchIndex(line, -1) {
				if span[2] > off || off > span[3] || !lspCodeAt(d, pos.Line, span[0]) {
					continue
				}
				id := line[span[2]:span[3]]
				for _, r := range s.meta.JS.Modules {
					if id == r.Name {
						p := lspConfined(filepath.Join(s.core, filepath.FromSlash(r.Source.File)), s.core)
						if p != "" {
							return lspLocation(p, r.Source.Line-1)
						}
					}
				}
				if strings.HasPrefix(id, "./") || strings.HasPrefix(id, "../") {
					p := lspConfined(filepath.Join(filepath.Dir(path), filepath.FromSlash(id)+".js"), s.root, s.skin)
					if p != "" {
						return lspLocation(p, 0)
					}
				}
			}
			return nil
		}
		if span := lspInclude.FindStringSubmatchIndex(line); span != nil && span[2] <= off && off <= span[3] && lspCodeAt(d, pos.Line, 0) {
			base, rel := s.includeBase(path, line[span[2]:span[3]])
			if rel != "" {
				p := lspConfined(filepath.Join(base, rel), s.root, s.skin)
				if st, e := os.Stat(p); e == nil && !st.IsDir() {
					return lspLocation(p, 0)
				}
			}
		}
		for i, l := range strings.Split(d.Text, "\n") {
			a := lspMacro.FindStringSubmatch(l)
			if len(a) > 1 && a[1] == word && path != "" {
				return lspLocation(path, i)
			}
		}
	case "textDocument/signatureHelp":
		if js || !lspCodeAt(d, pos.Line, off) {
			return nil
		}
		a := lspCall.FindStringSubmatch(prefix)
		if len(a) > 0 {
			for _, r := range groups[0] {
				if r.Name == a[1] {
					params := []lspObj{}
					if r.Variadic {
						params = append(params, lspObj{"label": "...args"})
					} else {
						for i := 0; i < r.Nargs && i < 100; i++ {
							params = append(params, lspObj{"label": fmt.Sprintf("arg%d", i+1)})
						}
					}
					active := strings.Count(a[2], ",")
					if active >= len(params) {
						active = len(params) - 1
					}
					if active < 0 {
						active = 0
					}
					return lspObj{"signatures": []lspObj{{"label": lspSignature(r), "parameters": params}}, "activeSignature": 0, "activeParameter": active}
				}
			}
		}
	case "textDocument/completion":
		out := []lspObj{}
		if js || lspChild.MatchString(prefix) || (!lspCodeAt(d, pos.Line, off) && !(lspInclude.MatchString(prefix) && lspCodeAt(d, pos.Line, 0))) {
			return out
		}
		seen := map[string]bool{}
		add := func(name string, kind int, detail string) {
			if !seen[name] {
				seen[name] = true
				out = append(out, lspObj{"label": name, "kind": kind, "detail": detail})
			}
		}
		switch {
		case lspScope.MatchString(prefix):
			for _, r := range groups[3] {
				add(r.Name, 6, r.Meaning)
			}
		case lspWidget.MatchString(prefix):
			for _, r := range groups[2] {
				if r.Registered {
					add(r.Name, 7, "registered GLW widget")
					for _, a := range r.Aliases {
						add(a, 7, "registered GLW widget")
					}
				}
			}
		case lspEnum.MatchString(prefix):
			name := lspEnum.FindStringSubmatch(prefix)[1]
			for _, r := range groups[1] {
				if r.Name == name {
					for _, v := range r.EnumValues {
						add(v, 12, name+" enum value")
					}
				}
			}
		default:
			if a := lspInclude.FindStringSubmatchIndex(prefix); a != nil && a[3] == len(prefix) {
				raw := prefix[a[2]:]
				base, rel := s.includeBase(path, raw)
				if base == "" && rel == "" {
					return out
				}
				dir, frag := filepath.Split(rel)
				if p := lspConfined(filepath.Join(base, dir), s.root, s.skin); p != "" {
					rawDir := ""
					if i := strings.LastIndex(raw, "/"); i >= 0 {
						rawDir = raw[:i+1]
					}
					entries, _ := os.ReadDir(p)
					for _, e := range entries {
						if !strings.HasPrefix(e.Name(), frag) || lspConfined(filepath.Join(p, e.Name()), s.root, s.skin) == "" {
							continue
						}
						label, kind := rawDir+e.Name(), 17
						if e.IsDir() {
							label += "/"
							kind = 19
						}
						add(label, kind, "GLW include/import target")
						out[len(out)-1]["textEdit"] = lspObj{"range": lspRange(pos.Line, lspLen(prefix[:a[2]]), pos.Character), "newText": label}
					}
				}
			} else {
				for _, r := range groups[0] {
					add(r.Name, 3, "GLW function")
				}
				for _, r := range groups[1] {
					add(r.Name, 10, r.ValueType)
				}
				for _, v := range lspSymbols(d) {
					if n, ok := v["name"].(string); ok {
						add(n, 3, "local macro")
					}
				}
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["label"].(string) < out[j]["label"].(string) })
		return out
	}
	return nil
}
func (s *lspServer) doctor(ctx context.Context, out, errs io.Writer) int {
	if len(s.meta.GLW.Widgets) == 0 || len(s.meta.GLW.Functions) == 0 {
		fmt.Fprintln(errs, "FAIL metadata: missing GLW widgets or functions")
		return 1
	}
	fmt.Fprintln(out, "OK metadata: indexed GLW widgets and functions")
	var input, output bytes.Buffer
	for _, msg := range []lspObj{{"jsonrpc": "2.0", "method": "initialize", "id": 1}, {"jsonrpc": "2.0", "method": "shutdown", "id": 2}, {"jsonrpc": "2.0", "method": "exit"}} {
		_ = lspWrite(&input, msg)
	}
	if s.serve(ctx, &input, &output, errs) != 0 {
		fmt.Fprintln(errs, "FAIL lsp-initialize")
		return 1
	}
	r := bufio.NewReader(&output)
	init, e := lspRead(r)
	if e != nil || !bytes.Contains(init, []byte("capabilities")) {
		fmt.Fprintln(errs, "FAIL lsp-initialize")
		return 1
	}
	stop, e := lspRead(r)
	if e != nil || !bytes.Contains(stop, []byte(`"result":null`)) {
		fmt.Fprintln(errs, "FAIL lsp-shutdown")
		return 1
	}
	fmt.Fprintln(out, "OK lsp-initialize: framed initialize/shutdown")
	if st, e := os.Stat(s.analyzer); e != nil || !st.Mode().IsRegular() {
		fmt.Fprintln(errs, "FAIL movian-analyze: analyzer binary not found:", s.analyzer)
		return 1
	}
	for _, ext := range []string{".view", ".js"} {
		d := lspDocument{URI: lspURI(filepath.Join(s.core, ".mdev-lsp-doctor"+ext)), Text: ""}
		good := s.diagnosticsFrom(ctx, d, "")
		if len(good) != 0 {
			fmt.Fprintf(errs, "FAIL lsp analyzer %s: %v\n", ext, good)
			return 1
		}
		d.Text = "@"
		bad := s.diagnosticsFrom(ctx, d, "")
		if len(bad) == 0 || strings.HasPrefix(fmt.Sprint(bad[0]["message"]), "movian-analyze did not return a result:") {
			fmt.Fprintf(errs, "FAIL lsp analyzer %s: invalid input accepted\n", ext)
			return 1
		}
		fmt.Fprintln(out, "OK lsp analyzer", ext)
	}
	return 0
}
