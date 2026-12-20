package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type lspObj = map[string]any
type lspSource struct {
	File string
	Line int
}
type lspRecord struct {
	Name, ValueType, Meaning, Condition, Confidence string
	Registered, Variadic                            bool
	Nargs                                           int
	Aliases, EnumValues                             []string
	Source                                          lspSource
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
	metadataPath               string
	workspaceWalk              func(string, fs.WalkDirFunc) error // nil uses filepath.WalkDir
	meta                       lspMetadata
	mu                         sync.Mutex // serializes editor state and diagnostic publication
	analysis                   map[string]*lspDocAnalysis
	workers                    sync.WaitGroup
	inputs                     *lspInputCache
	analysisWake               chan struct{}
	running                    int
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
	core := fs.String("core", "", "Movian core checkout")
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
	abs, _, err := resolveCore(*core)
	if err != nil {
		fmt.Fprintln(errs, "lsp:", err)
		return 1, true
	}
	if *an == "" && runtime.GOOS == "windows" {
		*an = filepath.Join(abs, "build.debug", "movian-analyze.exe")
	}
	_, analyzer, err := resolveAnalyzerPaths(abs, *an)
	if err != nil {
		fmt.Fprintln(errs, "lsp:", err)
		return 1, true
	}
	if *md == "" {
		*md = filepath.Join(abs, "generated", "movian-metadata.json")
	}
	mdPath, err := filepath.Abs(*md)
	if err != nil {
		fmt.Fprintln(errs, "lsp metadata:", err)
		return 1, true
	}
	inputs := new(lspInputCache)
	meta, err := inputs.metadata(mdPath)
	if err != nil {
		fmt.Fprintln(errs, "lsp metadata:", err)
		return 1, true
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(errs, "lsp workspace:", err)
		return 1, true
	}
	s := lspServer{core: abs, root: root, skin: filepath.Join(abs, "glwskins", "flat"), analyzer: analyzer,
		metadataPath: mdPath, meta: meta, inputs: inputs, docs: map[string]lspDocument{}, analysis: map[string]*lspDocAnalysis{}}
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
		line := strings.TrimSuffix(strings.TrimSuffix(string(h), "\n"), "\r")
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
			val = strings.TrimPrefix(val, " ") // one conventional separator, not part of the number
			if val == "" || strings.IndexFunc(val, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
				return nil, errors.New("invalid Content-Length")
			}
			n, err = strconv.Atoi(val)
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
	if s.docs == nil {
		s.docs = map[string]lspDocument{}
	}
	if s.analysis == nil {
		s.analysis = map[string]*lspDocAnalysis{}
	}
	if s.inputs == nil {
		s.inputs = new(lspInputCache)
	}
	s.analysisWake = make(chan struct{}, 1)
	r := bufio.NewReaderSize(in, 8192)
	var output sync.Mutex
	send := func(x lspObj) error {
		output.Lock()
		defer output.Unlock()
		x["jsonrpc"] = "2.0"
		return lspWrite(out, x)
	}
	ctx, cancel := context.WithCancel(ctx)
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		s.monitorAnalysis(ctx, send)
	}()
	defer func() {
		cancel()
		<-monitorDone
		s.workers.Wait()
	}()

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
			s.mu.Lock()
			result, code = s.handle(ctx, m.Method, p, send)
			s.mu.Unlock()
			if q, ok := result.(lspWorkspaceQuery); ok {
				result = q.symbols()
			}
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
		root := s.root
		s.workers.Add(1)
		go func() {
			defer s.workers.Done()
			lspSweepSnapshots(ctx, root, time.Now())
		}()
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
		s.wakeAnalysis()
		for _, a := range s.analysis {
			if a.cancel != nil {
				a.cancel()
			}
		}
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
			s.closeAnalysis(p.TextDocument.URI, send)
			return nil, 0
		}
		if d.URI == "" {
			return nil, -32602
		}
		s.docs[d.URI] = d
		s.enqueueAnalysis(d.URI)
		return nil, 0
	case "workspace/symbol":
		return s.workspaceQuery(p.Query), 0
	case "textDocument/documentSymbol":
		return s.documentSymbols(d), 0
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
func lspLen(s string) int {
	var n int
	for _, r := range s {
		n++
		if r > 0xffff {
			n++
		}
	}
	return n
}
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
