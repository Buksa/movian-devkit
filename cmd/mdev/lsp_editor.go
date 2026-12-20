package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type lspToken struct {
	Type, File string
	Line       int
	Value      any
}

var lspMacro = regexp.MustCompile(`^\s*#\s*define\s+([A-Za-z_]\w*)`)
var lspIdent = regexp.MustCompile(`[A-Za-z_$][A-Za-z_0-9$]*`)
var lspInclude = regexp.MustCompile(`^\s*#\s*(?:include|import)\s+["']([^"']*)["']?`)
var lspAttrPosition = regexp.MustCompile(`^\s*(?:[A-Za-z_]\w*)?$`)
var lspExprPosition = regexp.MustCompile(`(?:[:=,(]|\breturn\b)\s*(?:[A-Za-z_]\w*)?$`)
var lspRequire = regexp.MustCompile(`\brequire\s*\(\s*["']([^"'\r\n]+)["']\s*\)`)
var lspScope = regexp.MustCompile(`\$[A-Za-z_0-9]*$`)
var lspChild = regexp.MustCompile(`\$[A-Za-z_]\w*\.[A-Za-z_0-9.]*$`)
var lspEnum = regexp.MustCompile(`^\s*([A-Za-z_]\w*)\s*:\s*\w*$`)
var lspWidget = regexp.MustCompile(`\bwidget\s*\(\s*\w*$`)

func lspSymbols(d lspDocument) []lspObj {
	out := []lspObj{}
	for i, line := range strings.Split(d.Text, "\n") {
		if loc := lspMacro.FindStringSubmatchIndex(line); loc != nil && lspCodeAt(d, i, loc[0]) {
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

func (s *lspServer) jsDefinition(d lspDocument, pos lspPosition, off int) []lspObj {
	full := strings.ReplaceAll(d.Text, "\r\n", "\n")
	cursor := len(lspBefore(d, pos.Line, off))
	for _, span := range lspRequire.FindAllStringSubmatchIndex(full, -1) {
		if span[2] > cursor || cursor > span[3] || full[span[2]-1] != full[span[3]] ||
			(span[0] > 0 && full[span[0]-1] == '$') || lspPreviousToken(full[:span[0]]) == "." {
			continue
		}
		line := strings.Count(full[:span[0]], "\n")
		col := span[0] - (strings.LastIndexByte(full[:span[0]], '\n') + 1)
		if !lspCodeAt(d, line, col) {
			continue
		}
		id := full[span[2]:span[3]]
		if strings.Contains(id, "\\") {
			continue
		}
		for _, r := range s.meta.JS.Modules {
			if id == r.Name && r.Source.File != "" {
				if p := lspConfined(filepath.Join(s.core, filepath.FromSlash(r.Source.File)), s.core); lspRegular(p) {
					return lspLocation(p, r.Source.Line-1)
				}
			}
		}
		if strings.HasPrefix(id, "./") || strings.HasPrefix(id, "../") {
			path := lspPath(d.URI)
			if path == "" {
				continue
			}
			if root := lspConfined(filepath.Dir(path), s.root, s.skin); root == "" {
				continue
			}
			if !strings.HasSuffix(id, ".js") {
				id += ".js"
			}
			if p := lspConfined(filepath.Join(filepath.Dir(path), filepath.FromSlash(id)), s.root, s.skin); lspRegular(p) {
				return lspLocation(p, 0)
			}
		}
	}
	return nil
}

func (s *lspServer) editor(m string, d lspDocument, pos lspPosition) any {
	line := lspLine(d, pos.Line)
	off := lspOffset(line, pos.Character)
	if off < 0 || pos.Line < 0 || pos.Line > strings.Count(d.Text, "\n") {
		return nil
	}
	prefix := line[:off]
	path := lspPath(d.URI)
	js := strings.EqualFold(filepath.Ext(path), ".js")
	var word string
	wordRange := lspRange(pos.Line, 0, lspLen(line))
	for _, span := range lspIdent.FindAllStringIndex(line, -1) {
		if span[0] <= off && off <= span[1] {
			word = line[span[0]:span[1]]
			wordRange = lspRange(pos.Line, lspLen(line[:span[0]]), lspLen(line[:span[1]]))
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
				doc := "```glw\n" + sig + "\n```\n\nGLW " + []string{"function", "attribute", "widget", "scope"}[i] + " from Movian metadata."
				if i == 2 {
					reg := "no"
					if r.Registered {
						reg = "yes"
					}
					doc += "\nRegistered: " + reg + "."
					if len(r.Aliases) > 0 {
						doc += "\nAliases: `" + strings.Join(r.Aliases, "`, `") + "`."
					}
				}
				if r.Source.File != "" {
					doc += fmt.Sprintf("\n\nDefined in `%s:%d`.", r.Source.File, r.Source.Line)
				}
				if r.Condition != "" {
					doc += "\n\nAvailable under `" + r.Condition + "`."
				}
				return lspObj{"contents": lspObj{"kind": "markdown", "value": doc}, "range": wordRange}
			}
		}
	case "textDocument/definition":
		if js {
			if result := s.jsDefinition(d, pos, off); result != nil {
				return result
			}
			return nil
		}
		if span := lspInclude.FindStringSubmatchIndex(line); span != nil && span[2] <= off && off <= span[3] && lspCodeAt(d, pos.Line, 0) {
			target := line[span[2]:span[3]]
			if span[3] >= len(line) || line[span[2]-1] != line[span[3]] || strings.Contains(target, "\\") {
				return nil
			}
			base, rel := s.includeBase(path, target)
			if rel != "" {
				p := lspConfined(filepath.Join(base, rel), s.root, s.skin)
				if lspRegular(p) {
					return lspLocation(p, 0)
				}
			}
		}
		if !lspCodeAt(d, pos.Line, off) {
			return nil
		}
		for _, g := range groups {
			for _, r := range g {
				if r.Source.File != "" && (r.Name == strings.TrimPrefix(word, "$") || lspMatches(r.Aliases, word)) {
					if p := lspConfined(filepath.Join(s.core, filepath.FromSlash(r.Source.File)), s.core); lspRegular(p) {
						return lspLocation(p, r.Source.Line-1)
					}
				}
			}
		}
		for i, l := range strings.Split(d.Text, "\n") {
			a := lspMacro.FindStringSubmatch(l)
			if len(a) > 1 && a[1] == word && path != "" && i <= pos.Line && lspCodeAt(d, i, 0) {
				return lspLocation(path, i)
			}
		}
	case "textDocument/signatureHelp":
		if js || !lspCodeAt(d, pos.Line, off) {
			return nil
		}
		call := lspContext(lspBefore(d, pos.Line, off))
		if call.name != "" {
			for _, r := range groups[0] {
				if r.Name == call.name {
					params := []lspObj{}
					if r.Variadic {
						params = append(params, lspObj{"label": "...args"})
					} else {
						for i := 0; i < r.Nargs && i < 100; i++ {
							params = append(params, lspObj{"label": fmt.Sprintf("arg%d", i+1)})
						}
					}
					active := call.arg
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
		before := lspBefore(d, pos.Line, off)
		context := lspContext(before)
		segment := lspStatement(before)
		var enum lspRecord
		if match := lspEnum.FindStringSubmatch(segment); match != nil {
			for _, r := range groups[1] {
				if r.Name == match[1] && len(r.EnumValues) > 0 {
					enum = r
					break
				}
			}
		}
		switch {
		case lspScope.MatchString(segment):
			for _, r := range groups[3] {
				add(r.Name, 6, r.Meaning)
			}
		case lspWidget.MatchString(segment) || (context.name == "widget" && context.arg == 0 && lspAttrPosition.MatchString(segment)):
			for _, r := range groups[2] {
				if r.Registered {
					add(r.Name, 7, "registered GLW widget")
					for _, a := range r.Aliases {
						add(a, 7, "registered GLW widget")
					}
				}
			}
		case enum.Name != "":
			for _, v := range enum.EnumValues {
				add(v, 12, enum.Name+" enum value")
			}
		default:
			if a := lspInclude.FindStringSubmatchIndex(prefix); a != nil && a[3] == len(prefix) && !strings.Contains(prefix[a[2]:], "\\") {
				raw := prefix[a[2]:]
				base, rel := s.includeBase(path, raw)
				if base == "" && rel == "" {
					return out
				}
				dir, frag := filepath.Split(filepath.FromSlash(rel))
				if strings.HasSuffix(raw, "/") && strings.HasPrefix(raw, "file://") {
					dir, frag = rel, ""
				}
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
						if strings.HasPrefix(raw, "file://") {
							label = lspURI(filepath.Join(p, e.Name()))
						}
						entry, err := os.Stat(filepath.Join(p, e.Name()))
						if err != nil {
							continue
						}
						if entry.IsDir() {
							label += "/"
							kind = 19
						} else if !lspRegular(filepath.Join(p, e.Name())) {
							continue
						}
						add(label, kind, "GLW include/import target")
						out[len(out)-1]["textEdit"] = lspObj{"range": lspRange(pos.Line, lspLen(prefix[:a[2]]), pos.Character), "newText": label}
					}
				}
			} else if lspAttrPosition.MatchString(segment) {
				frag := strings.TrimSpace(segment)
				if frag != "" {
					for _, v := range lspSymbols(d) {
						n := v["name"].(string)
						loc := v["selectionRange"].(lspObj)["end"].(lspObj)
						if loc["line"].(int) < pos.Line && strings.HasPrefix(n, frag) {
							add(n, 3, "local macro")
						}
					}
				}
				if len(out) == 0 && context.inBlock {
					for _, r := range groups[1] {
						valueType, confidence := r.ValueType, r.Confidence
						if valueType == "" {
							valueType = "unknown"
						}
						if confidence == "" {
							confidence = "unknown"
						}
						add(r.Name, 10, valueType+"; confidence: "+confidence)
					}
				} else if len(out) == 0 && context.name != "" {
					for _, r := range groups[0] {
						add(r.Name, 3, lspFunctionDetail(r))
					}
				}
			} else if lspExprPosition.MatchString(segment) {
				for _, r := range groups[0] {
					add(r.Name, 3, lspFunctionDetail(r))
				}
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["label"].(string) < out[j]["label"].(string) })
		return out
	}
	return nil
}

func lspRegular(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func lspMatches(a []string, want string) bool {
	for _, value := range a {
		if value == want {
			return true
		}
	}
	return false
}

func lspBefore(d lspDocument, line, off int) string {
	lines := strings.Split(strings.ReplaceAll(d.Text, "\r\n", "\n"), "\n")
	if line < 0 || line >= len(lines) || off < 0 || off > len(lines[line]) {
		return ""
	}
	lines[line] = lines[line][:off]
	return strings.Join(lines[:line+1], "\n")
}

type lspCallFrame struct {
	name  string
	arg   int
	close byte
}
type lspCursorContext struct {
	name    string
	arg     int
	inBlock bool
}

// Lex only the tokens needed by cursor-dependent editor operations; the
// analyzer remains authoritative for diagnostics and cached document symbols.
var lspLexPattern = regexp.MustCompile("\\x60[^\x60]*(?:\x60|$)|\"(?:\\\\(?s:.)|[^\"\\\\])*(?:\"|$)|'(?:\\\\(?s:.)|[^'\\\\])*(?:'|$)|//[^\\n]*|/\\*(?s:.*?)(?:\\*/|$)|[A-Za-z_$][A-Za-z_0-9$]*|\\S")

func lspPreviousToken(before string) string {
	last := ""
	for _, token := range lspLexPattern.FindAllString(before, -1) {
		if !strings.HasPrefix(token, "//") && !strings.HasPrefix(token, "/*") {
			last = token
		}
	}
	return last
}

func lspStatement(before string) string {
	var segment strings.Builder
	prev := 0
	for _, span := range lspLexPattern.FindAllStringIndex(before, -1) {
		gap := before[prev:span[0]]
		if i := strings.LastIndexByte(gap, '\n'); i >= 0 {
			segment.Reset()
			gap = gap[i+1:]
		}
		segment.WriteString(gap)
		token := before[span[0]:span[1]]
		switch {
		case token == "{" || token == ";":
			segment.Reset()
		case strings.HasPrefix(token, "//"), strings.HasPrefix(token, "/*"):
		case token[0] == '"' || token[0] == '\'' || token[0] == 96:
			segment.WriteByte(' ')
		default:
			segment.WriteString(token)
		}
		prev = span[1]
	}
	gap := before[prev:]
	if i := strings.LastIndexByte(gap, '\n'); i >= 0 {
		segment.Reset()
		gap = gap[i+1:]
	}
	segment.WriteString(gap)
	return segment.String()
}

func lspFunctionDetail(r lspRecord) string {
	if r.Variadic {
		return "variadic"
	}
	return fmt.Sprintf("%d argument(s)", r.Nargs)
}

func lspContext(before string) lspCursorContext {
	var result lspCursorContext
	var frames []lspCallFrame
	last := ""
	for _, token := range lspLexPattern.FindAllString(before, -1) {
		if strings.HasPrefix(token, "//") || strings.HasPrefix(token, "/*") {
			continue
		}
		switch token {
		case "(", "[", "{":
			f := lspCallFrame{close: map[string]byte{"(": ')', "[": ']', "{": '}'}[token]}
			if token == "(" && lspIdent.FindString(last) == last {
				f.name = last
			}
			frames = append(frames, f)
		case ")", "]", "}":
			if n := len(frames); n > 0 && frames[n-1].close == token[0] {
				frames = frames[:n-1]
			}
		case ",":
			if n := len(frames); n > 0 {
				frames[n-1].arg++
			}
		}
		last = token
	}
	if n := len(frames); n > 0 {
		result.inBlock = frames[n-1].close == '}'
	}
	for i := len(frames) - 1; i >= 0; i-- {
		if frames[i].name != "" {
			result.name, result.arg = frames[i].name, frames[i].arg
			break
		}
	}
	return result
}

func (s *lspServer) workspaceSymbols(query string) []lspObj {
	needle := strings.ToLower(query)
	out := []lspObj{}
	visited := 0
	_ = filepath.WalkDir(s.root, func(p string, e fs.DirEntry, err error) error {
		visited++
		if visited > 20000 || len(out) >= 2000 {
			return filepath.SkipAll
		}
		if err != nil {
			return nil
		}
		if e.IsDir() {
			if p != s.root && strings.HasPrefix(e.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") || filepath.Ext(p) != ".view" || !strings.Contains(strings.ToLower(e.Name()), needle) {
			return nil
		}
		rel, err := filepath.Rel(s.root, p)
		if err == nil {
			out = append(out, lspObj{"name": e.Name(), "kind": 1, "containerName": filepath.ToSlash(filepath.Dir(rel)), "location": lspLocation(p, 0)[0]})
		}
		return nil
	})
	for _, d := range s.docs {
		for _, sym := range lspSymbols(d) {
			name := sym["name"].(string)
			if strings.Contains(strings.ToLower(name), needle) {
				out = append(out, lspObj{"name": name, "kind": sym["kind"], "location": lspObj{"uri": d.URI, "range": sym["range"]}})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i]["location"].(lspObj), out[j]["location"].(lspObj)
		ua, ub := a["uri"].(string), b["uri"].(string)
		if l, r := strings.ToLower(ua), strings.ToLower(ub); l != r {
			return l < r
		}
		if ua != ub {
			return ua < ub
		}
		return fmt.Sprint(out[i]) < fmt.Sprint(out[j])
	})
	return out
}

func (s *lspServer) documentSymbols(d lspDocument) []lspObj {
	if d.URI == "" || strings.EqualFold(filepath.Ext(lspPath(d.URI)), ".js") {
		return []lspObj{}
	}
	out := lspSymbols(d)
	tokens := s.editorTokens(d)
	symbolDocument := d
	if tokens == nil {
		tokens = lspLocalTokens(d)
	} else {
		symbolDocument.Text = s.editorTokenText(d)
	}
	return s.symbolsFromTokens(symbolDocument, tokens, out)
}

func (s *lspServer) symbolsFromTokens(symbolDocument lspDocument, tokens []lspToken, out []lspObj) []lspObj {
	path := filepath.Clean(lspPath(symbolDocument.URI))
	local := make([]lspToken, 0, len(tokens))
	for _, t := range tokens {
		if t.File == symbolDocument.URI || (t.File != "" && filepath.Clean(t.File) == path) {
			local = append(local, t)
		}
	}
	seen := map[string]bool{}
	add := func(name string, kind int, t lspToken, detail string) {
		if name == "" || t.Line <= 0 {
			return
		}
		k := fmt.Sprintf("%d:%d:%s", t.Line, kind, name)
		if seen[k] {
			return
		}
		seen[k] = true
		r := lspRange(t.Line-1, 0, lspLen(lspLine(symbolDocument, t.Line-1)))
		out = append(out, lspObj{"name": name, "kind": kind, "detail": detail, "range": r, "selectionRange": r})
	}
	for i, t := range local {
		if i+1 >= len(local) {
			break
		}
		n := local[i+1]
		name, _ := t.Value.(string)
		if i+2 < len(local) {
			v := local[i+2]
			nv, _ := n.Value.(string)
			vv, _ := v.Value.(string)
			if t.Type == "HASH" && n.Type == "IDENTIFIER" && (nv == "include" || nv == "import") && v.Type == "RSTRING" {
				add("#"+nv+" "+vv, 3, t, "GLW include")
			}
			if t.Type == "IDENTIFIER" && name == "widget" && n.Type == "LEFT_PARENTHESIS" && v.Type == "IDENTIFIER" {
				add(vv, 5, v, "GLW widget")
			}
		}
		if t.Type != "IDENTIFIER" {
			continue
		}
		if n.Type == "COLON" {
			add(name, 7, t, "GLW attribute")
		}
		if n.Type == "LEFT_PARENTHESIS" {
			for _, f := range s.meta.GLW.Functions {
				if f.Name == name {
					add(name, 12, t, "GLW function")
					break
				}
			}
		}
	}
	return out
}

func lspLocalTokens(d lspDocument) []lspToken {
	out := []lspToken{}
	line, prev := 1, 0
	for _, m := range lspLexPattern.FindAllStringIndex(d.Text, -1) {
		line += strings.Count(d.Text[prev:m[0]], "\n")
		x := d.Text[m[0]:m[1]]
		t := lspToken{File: d.URI, Line: line, Value: x}
		switch {
		case x == "#":
			t.Type = "HASH"
		case x == ":":
			t.Type = "COLON"
		case x == "(":
			t.Type = "LEFT_PARENTHESIS"
		case len(x) > 1 && (x[0] == '"' || x[0] == '\'') && x[len(x)-1] == x[0]:
			t.Type = "RSTRING"
			t.Value = x[1 : len(x)-1]
		case lspIdent.FindString(x) == x:
			t.Type = "IDENTIFIER"
		}
		if !strings.HasPrefix(x, "//") && !strings.HasPrefix(x, "/*") {
			out = append(out, t)
		}
		prev = m[0]
	}
	return out
}
