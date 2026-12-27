package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type smokeStep struct {
	Do           string          `json:"do"`
	URL          string          `json:"url,omitempty"`
	ExpectPopup  bool            `json:"expect_popup,omitempty"`
	View         string          `json:"view,omitempty"`
	Fixture      string          `json:"fixture,omitempty"`
	Name         string          `json:"name,omitempty"`
	Count        int             `json:"count,omitempty"`
	JS           *bool           `json:"js,omitempty"`
	Path         string          `json:"path,omitempty"`
	Equals       json.RawMessage `json:"equals,omitempty"`
	OneOf        []any           `json:"one_of,omitempty"`
	Absent       *bool           `json:"absent,omitempty"`
	MustMatch    string          `json:"must_match,omitempty"`
	MustNotMatch string          `json:"must_not_match,omitempty"`
	Tag          string          `json:"tag,omitempty"`
	Seconds      *float64        `json:"seconds,omitempty"`
}
type smokeDef struct {
	Name     string `json:"name"`
	Describe string `json:"describe"`
	Needs    struct {
		Plugin *string `json:"plugin"`
		Binary string  `json:"binary"`
	} `json:"needs"`
	Steps  []smokeStep `json:"steps"`
	Source string      `json:"source"`
}

func smokeValidate(s smokeStep) error {
	switch s.Do {
	case "health":
	case "open":
		if !looksLikeNavigationURL(s.URL) || hasControl(s.URL) {
			return errors.New("invalid route")
		}
	case "preview":
		if s.View == "" || s.Fixture == "" {
			return errors.New("preview requires view and fixture")
		}
	case "action":
		if !namePattern.MatchString(s.Name) || s.Count < 1 || s.Count > 100 {
			return errors.New("invalid action or count")
		}
	case "reload":
		if s.JS == nil {
			return errors.New("reload requires js")
		}
	case "assert_prop":
		n := 0
		if s.Equals != nil {
			n++
		}
		if s.OneOf != nil {
			n++
		}
		if s.Absent != nil {
			n++
		}
		if n != 1 || !validPropPath(s.Path) {
			return errors.New("invalid property or comparison")
		}
	case "assert_log":
		if s.MustMatch == "" && s.MustNotMatch == "" {
			return errors.New("missing log patterns")
		}
		for _, p := range []string{s.MustMatch, s.MustNotMatch} {
			if _, err := regexp.Compile("(?m)" + p); err != nil {
				return err
			}
		}
	case "shot":
		if !namePattern.MatchString(s.Tag) {
			return errors.New("invalid shot tag")
		}
	case "sleep":
		if s.Seconds == nil || *s.Seconds < 0 || *s.Seconds > 5 {
			return errors.New("sleep must be between 0 and 5 seconds")
		}
	default:
		return fmt.Errorf("unsupported smoke step %q (supported: health, open, preview, action, reload, assert_prop, assert_log, shot, sleep)", s.Do)
	}
	return nil
}

func smokeDefinitions(dirs []string) ([]smokeDef, error) {
	var out []smokeDef
	seen := map[string]string{}
	visited := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if strings.HasPrefix(dir, "~/") {
			if home, e := os.UserHomeDir(); e == nil {
				dir = filepath.Join(home, dir[2:])
			}
		}
		dir, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		if resolved, e := filepath.EvalSymlinks(dir); e == nil {
			dir = resolved
		}
		if visited[dir] {
			continue
		}
		visited[dir] = true
		entries, err := os.ReadDir(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			info, err := os.Stat(path)
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() || info.Size() > 1<<20 {
				return nil, fmt.Errorf("%s: expected regular JSON <=1 MiB", path)
			}
			f, err := os.Open(path)
			if err != nil {
				return nil, err
			}
			dec := json.NewDecoder(io.LimitReader(f, 1<<20+1))
			dec.DisallowUnknownFields()
			var d smokeDef
			err = dec.Decode(&d)
			if err == nil && dec.Decode(new(any)) != io.EOF {
				err = errors.New("extra content")
			}
			f.Close()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			if d.Name != strings.TrimSuffix(entry.Name(), ".json") || !namePattern.MatchString(d.Name) || d.Name == "all" || strings.TrimSpace(d.Describe) == "" || d.Needs.Binary == "" || len(d.Steps) == 0 || len(d.Steps) > 500 {
				return nil, fmt.Errorf("%s: invalid smoke definition", path)
			}
			for i, s := range d.Steps {
				if err = smokeValidate(s); err != nil {
					return nil, fmt.Errorf("%s step %d: %w", path, i+1, err)
				}
			}
			if old, ok := seen[d.Name]; ok {
				return nil, fmt.Errorf("duplicate smoke %q: %s and %s", d.Name, old, path)
			}
			seen[d.Name] = path
			d.Source = path
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no smoke definitions found")
	}
	order := map[string]int{"health": 1, "open-home": 2, "preview-demo": 3, "preview-pilot": 4, "reload-clean": 5, "keyboard-mode": 6, "js-reload": 7, "popup-parks-route": 8}
	sort.Slice(out, func(i, j int) bool {
		a, b := order[out[i].Name], order[out[j].Name]
		if a == 0 {
			a = 9
		}
		if b == 0 {
			b = 9
		}
		if a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

type smokeLaunch struct {
	core, binary, config, target, runtime string
	display                               string
	allowDesktop                          bool
	collector                             bool
	debugger                              string
}

type smokeRunner struct {
	c               client
	t               target
	logPath, outDir string
	selection       attachOptions
	definition      string
	reloadPlugins   []string
}

func (r smokeRunner) request(ctx context.Context, method, path string, expected, max int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, r.t.URL+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := r.c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != expected {
		return nil, fmt.Errorf("%s: unexpected HTTP %d", strings.SplitN(path, "?", 2)[0], res.StatusCode)
	}
	if max == 0 {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, int64(max)+1))
	if len(b) > max {
		return nil, errors.New("response exceeds limit")
	}
	return b, err
}
func smokeValue(path string, p property) any {
	if p.isDirectory() {
		switch path {
		case currentPagePath + "model/type", currentPagePath + "model/metadata/title":
			// These properties are strings, not containers whose children count.
			if p.hasScalar() {
				return p.Value
			}
			return nil
		default:
			return float64(len(p.Children))
		}
	}
	if !p.hasValue() {
		return nil
	}
	if n, e := strconv.ParseFloat(p.Value, 64); e == nil {
		return n
	}
	return p.Value
}

// HTTP prop lookup can create a missing leaf. Use the parent's registered
// child list for absent assertions before resolving that leaf.
func (r smokeRunner) assertionValue(ctx context.Context, s smokeStep) (any, error) {
	if s.Absent != nil {
		i := strings.LastIndexByte(s.Path, '/')
		parent, leaf := s.Path[:i], s.Path[i+1:]
		if validPropPath(parent) && !strings.HasPrefix(leaf, "*") {
			p, err := r.c.prop(ctx, r.t.URL, parent)
			if errors.Is(err, propertyStatus(http.StatusNotFound)) ||
				(err == nil && p.isDirectory() && !slices.Contains(p.Children, leaf)) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
		}
	}
	p, err := r.c.prop(ctx, r.t.URL, s.Path)
	if errors.Is(err, propertyStatus(http.StatusNotFound)) {
		return nil, nil
	}
	return smokeValue(s.Path, p), err
}

func (r smokeRunner) shot(ctx context.Context, dest string) (string, error) {
	b, _, _, e := runtimeCapture(ctx, r.c, r.t.URL)
	if e != nil {
		return "", e
	}
	if dest != "" {
		f, e := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", e
		}
		_, e = f.Write(b)
		ce := f.Close()
		if e == nil {
			e = ce
		}
		if e != nil {
			os.Remove(dest)
			return "", e
		}
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(b)), nil
}
func smokeLogDelta(path string, info os.FileInfo) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	after, e := f.Stat()
	if e != nil {
		return "", e
	}
	if !after.Mode().IsRegular() || !os.SameFile(info, after) || after.Size() < info.Size() {
		return "", errors.New("smoke log rotated or truncated")
	}
	if _, e = f.Seek(info.Size(), io.SeekStart); e != nil {
		return "", e
	}
	b, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if len(b) > 1<<20 {
		return "", errors.New("smoke log delta exceeds 1 MiB")
	}
	return string(b), e
}

func (r smokeRunner) step(ctx context.Context, name string, number int, s smokeStep, delta string, hasLog bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	switch s.Do {
	case "health":
		if _, e := r.c.probe(ctx, name, r.t); e != nil {
			return "", e
		}
		return r.shot(ctx, "")
	case "shot":
		return r.shot(ctx, filepath.Join(r.outDir, fmt.Sprintf("%s-%03d-%s.png", name, number, s.Tag)))
	case "sleep":
		return "", runtimeSleep(ctx, time.Duration(*s.Seconds*float64(time.Second)))
	case "open":
		const base = currentPagePath
		if s.ExpectPopup {
			pending, err := r.popupCount(ctx)
			if err != nil {
				return "", fmt.Errorf("cannot read popup queue before open: %w", err)
			}
			if pending != 0 {
				return "", fmt.Errorf("%d popup(s) already pending; will not open or answer bystanders", pending)
			}
		}
		prior, e := os.Stat(r.logPath)
		if e != nil {
			return "", e
		}
		var goPreviousURL string
		if r.selection.session != "" && r.t.Runtime == "movian-go" {
			p, err := r.c.prop(ctx, r.t.URL, base+"url")
			if err == nil && p.hasScalar() && looksLikeNavigationURL(p.Value) {
				goPreviousURL = p.Value
			}
		}
		trace := regexp.MustCompile("(?m)navigator.*?Opening " + regexp.QuoteMeta(s.URL) + `[	 ]*$`)
		if _, e := r.request(ctx, http.MethodGet, "/api/open?"+url.Values{"url": {s.URL}}.Encode(), 302, 0); e != nil {
			return "", e
		}
		for {
			delta, e := smokeLogDelta(r.logPath, prior)
			if e != nil {
				return "", e
			}
			if trace.MatchString(delta) {
				break
			}
			// Older Go /api/open paths did not emit C's exact
			// "Opening <URL>" line. Other navigator logs do not prove
			// dispatch. A verified named Go session can substitute a
			// URL transition, never the page already current before it.
			if goPreviousURL != "" && goPreviousURL != s.URL {
				p, err := r.c.prop(ctx, r.t.URL, base+"url")
				if err == nil && p.hasScalar() && p.Value == s.URL {
					break
				}
			}
			if e := runtimeSleep(ctx, 100*time.Millisecond); e != nil {
				return "", fmt.Errorf("fresh navigation trace not observed: %w", e)
			}
		}
		if e := runtimeSleep(ctx, 300*time.Millisecond); e != nil {
			return "", e
		}
		if s.ExpectPopup {
			return r.expectPopup(ctx, s.URL)
		}
		for {
			p, e := r.c.prop(ctx, r.t.URL, base+"url")
			if e == nil && p.Value == s.URL {
				load, le := r.c.prop(ctx, r.t.URL, base+"model/loading")
				title, te := r.c.prop(ctx, r.t.URL, base+"model/metadata/title")
				pop, pe := r.popupCount(ctx)
				ready := le == nil && (!load.hasScalar() || load.Value == "0")
				quiet := pe == nil && pop == 0
				if ready && quiet && te == nil && title.hasScalar() {
					old, _ := r.c.prop(ctx, r.t.URL, base+"url")
					if old.Value == s.URL {
						return "route, title and loading verified", nil
					}
				}
			}
			if e := runtimeSleep(ctx, 100*time.Millisecond); e != nil {
				return "", fmt.Errorf("page readiness not verified: %w", e)
			}
		}
	case "preview":
		var out, diagnostic bytes.Buffer
		a := append([]string{"preview"}, r.selection.args()...)
		if r.selection.session == "" {
			a = append(a, "--log-file", r.logPath)
		}
		a = append(a, "--fixture", smokeAsset(r.definition, s.Fixture), smokeAsset(r.definition, s.View))
		if code := runRuntimeViews(ctx, a, &out, &diagnostic); code != 0 {
			return "", fmt.Errorf("preview exited %d: %s", code, strings.TrimSpace(diagnostic.String()))
		}
		return "preview view path and render log verified", nil
	case "action":
		for i := 0; i < s.Count; i++ {
			if _, e := runtimeRequest(ctx, r.c, r.t.URL, http.MethodPost, "/api/input/action/"+url.PathEscape(s.Name), 4096, false); e != nil {
				return "", e
			}
		}
		return "action enqueued", nil
	case "reload":
		return r.reload(ctx, *s.JS)
	case "assert_log":
		if !hasLog {
			return "", errors.New("log assertion needs a previous step and --log-file")
		}
		if s.MustMatch != "" && !regexp.MustCompile("(?m)"+s.MustMatch).MatchString(delta) {
			return "", errors.New("required log pattern absent")
		}
		if s.MustNotMatch != "" && regexp.MustCompile("(?m)"+s.MustNotMatch).MatchString(delta) {
			return "", errors.New("forbidden log pattern present")
		}
		return "log assertion matched", nil
	case "assert_prop":
		wait, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		var expected any
		if s.Equals != nil {
			if err := json.Unmarshal(s.Equals, &expected); err != nil {
				return "", err
			}
		}
		for {
			val, e := r.assertionValue(wait, s)
			missingPopupQueue := s.Path == smokePopupPath && errors.Is(e, propertyStatus(http.StatusNotFound))
			if e == nil || missingPopupQueue {
				if missingPopupQueue || (s.Path == smokePopupPath && val == nil) {
					val = float64(0)
				}
				match := false
				switch {
				case s.Absent != nil:
					match = (val == nil) == *s.Absent
				case s.OneOf != nil:
					for _, v := range s.OneOf {
						if reflect.DeepEqual(v, val) {
							match = true
							break
						}
					}
				default:
					match = reflect.DeepEqual(expected, val)
				}
				if match {
					return "property assertion matched", nil
				}
			}
			if e := runtimeSleep(wait, 100*time.Millisecond); e != nil {
				return "", fmt.Errorf("property %q did not satisfy assertion: %w", s.Path, e)
			}
		}
	}
	return "", fmt.Errorf("unsupported verb %q", s.Do)
}

type smokeResult struct {
	Name   string `json:"name"`
	Step   int    `json:"step"`
	Verb   string `json:"verb"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Tests inject a debugger protocol fixture without exposing a CLI bypass.
type smokeCaptureFixtureKey struct{}

func runSmokeCommand(ctx context.Context, args []string, stdout, stderr io.Writer) (code int, handled bool) {
	if len(args) == 0 || args[0] != "smoke" {
		return 0, false
	}
	var failureReason string
	fail := func(code int, e error) (int, bool) {
		failureReason = e.Error()
		fmt.Fprintln(stderr, "mdev smoke:", e)
		return code, true
	}
	if len(args) < 2 || args[1] == "--help" || args[1] == "-h" {
		fmt.Fprintln(stdout, "Usage: mdev smoke list [--json] [--dir PATH]; mdev smoke run NAME|all (--name SESSION | --config FILE --target NAME) [--core DIR] [--binary FILE | --launch-target NAME] [--runtime c|movian-go] [--display X11] [--allow-desktop] [--allow-ui-actions] [--gdb-collector] [--gdb FILE] [--log-file FILE] [--out-dir DIR] [--json]")
		if len(args) < 2 {
			return 2, true
		}
		return 0, true
	}
	cmd := args[1]
	if cmd != "list" && cmd != "run" {
		return fail(2, errors.New("expected list or run"))
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonOut := fs.Bool("json", false, "JSON output")
	dir := fs.String("dir", "", "extra smoke directory")
	coreFlag := fs.String("core", "", "C checkout containing smoke definitions and fixtures")
	var launch smokeLaunch
	var name string
	var selection attachOptions
	var logPath, outDir *string
	var allow *bool
	parse := args[2:]
	if cmd == "run" {
		if len(parse) > 0 && !strings.HasPrefix(parse[0], "-") {
			name = parse[0]
			parse = parse[1:]
		}
		selection.flags(fs, true)
		fs.StringVar(&launch.display, "display", "", "explicit local X11 display for named auto-start")
		fs.BoolVar(&launch.allowDesktop, "allow-desktop", false, "let an agent auto-start the player on the desktop")
		fs.StringVar(&launch.binary, "binary", "", "absolute binary for named auto-start")
		fs.StringVar(&launch.config, "launch-config", "", "registry for named auto-start")
		fs.StringVar(&launch.target, "launch-target", "", "registry target for named auto-start")
		fs.StringVar(&launch.runtime, "runtime", "", "c or movian-go for named auto-start with --binary or --launch-target")
		fs.BoolVar(&launch.collector, "gdb-collector", false, "launch a new named C session under optional Linux GDB")
		fs.StringVar(&launch.debugger, "gdb", "", "explicit GDB executable for a named owned run")
		logPath = fs.String("log-file", "", "local runtime log")
		outDir = fs.String("out-dir", "", "existing directory for PNGs and failure bundles")
		allow = fs.Bool("allow-ui-actions", false, "allow UI changes on the explicitly configured test instance")
	}
	parseErr := fs.Parse(parse)
	var t attachedTarget
	var cleanup func() error
	capture := smokeGDBCapture(gdbWedgeCapture)
	if fixture, ok := ctx.Value(smokeCaptureFixtureKey{}).(smokeGDBCapture); ok && fixture != nil {
		capture = fixture
	}
	var diagnosis smokeDiagnosticTarget
	results := []smokeResult{}
	if cmd == "run" {
		artifactParent := *outDir // before a default screenshot directory is chosen
		defer func() {
			var bundle *smokeFailureBundle
			outcome := "not owned by this smoke; left running"
			hadFailure := code != 0
			if hadFailure {
				// Capture while the failed runtime is still owned, but never
				// reattach in order to retrieve a stack after stopping it.
				bundle = smokeCollectFailure(stderr, t, diagnosis, cleanup != nil, artifactParent, *logPath, results, failureReason, capture)
			}
			if cleanup != nil {
				if err := cleanup(); err != nil {
					outcome = err.Error()
					fmt.Fprintln(stderr, "mdev smoke: could not stop the session this smoke started:", err)
					if code == 0 {
						code = 2
					}
				} else {
					outcome = "owned cleanup completed"
				}
			}
			if !hadFailure && code != 0 {
				// Cleanup itself failed after a passing run; save the evidence
				// but do not try a second capture after cleanup has begun.
				bundle = smokeCollectFailure(stderr, t, smokeDiagnosticTarget{}, cleanup != nil, artifactParent, *logPath, results,
					"normal smoke steps passed; owned cleanup failed", capture)
			}
			smokeFinishFailure(stderr, bundle, code, outcome, diagnosis)
		}()
	}
	if parseErr != nil {
		if errors.Is(parseErr, flag.ErrHelp) {
			return 0, true
		}
		failureReason = parseErr.Error()
		return 2, true
	}
	if cmd == "run" && name == "" && fs.NArg() == 1 {
		name = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return fail(2, errors.New("unexpected arguments"))
	}
	dirs := []string{}
	if cmd == "run" && *coreFlag == "none" {
		launch.core = "none"
	} else if core, _, e := resolveCore(*coreFlag); e == nil {
		launch.core = core
		dirs = append(dirs, filepath.Join(core, "support", "devtools", "smokes"))
	} else if *coreFlag != "" {
		return fail(2, e)
	}
	dirs = append(dirs, filepath.SplitList(os.Getenv("MOVIAN_SMOKES_PATH"))...)
	dirs = append(dirs, filepath.Join(".movian", "smokes"), *dir)
	defs, e := smokeDefinitions(dirs)
	if e != nil {
		return fail(2, e)
	}
	if cmd == "list" {
		if *jsonOut {
			return encode(stdout, stderr, defs), true
		}
		for _, d := range defs {
			fmt.Fprintf(stdout, "%s\t%s\n", d.Name, d.Describe)
		}
		return 0, true
	}
	if name == "" {
		return fail(2, errors.New("run requires a scenario name or all"))
	}
	if e := namedSelectorConflict(fs, "log-file"); e != nil {
		return fail(2, e)
	}
	var selected []smokeDef
	for _, d := range defs {
		if name == "all" || name == d.Name {
			selected = append(selected, d)
		}
	}
	if len(selected) == 0 {
		return fail(2, fmt.Errorf("unknown smoke %q", name))
	}
	if name == "all" {
		smokeOrderSuite(selected)
	}
	explicitRuntime := false
	fs.Visit(func(v *flag.Flag) {
		explicitRuntime = explicitRuntime || v.Name == "runtime"
	})
	if explicitRuntime {
		if launch.runtime != "c" && launch.runtime != "movian-go" {
			return fail(2, errors.New("--runtime must be c or movian-go"))
		}
		if launch.binary == "" && launch.target == "" {
			return fail(2, errors.New("--runtime requires --binary or --launch-target"))
		}
	}
	named := selection.session != ""
	if !named && (launch.binary != "" || launch.target != "" || launch.config != "" || launch.display != "" || launch.allowDesktop || launch.collector || launch.debugger != "") {
		return fail(2, errors.New("launch options require --name"))
	}
	if launch.config != "" && launch.target == "" {
		return fail(2, errors.New("--launch-config requires --launch-target"))
	}
	if launch.binary != "" && launch.target != "" {
		return fail(2, errors.New("--binary and --launch-target are mutually exclusive"))
	}
	if !named {
		t, e = selection.resolve(ctx)
		if e != nil {
			return fail(2, e)
		}
	}
	hasLog := *logPath != "" || named
	needsOutput := false
	for _, d := range selected {
		for _, s := range d.Steps {
			switch s.Do {
			case "preview":
				if !*allow || !hasLog {
					return fail(2, errors.New("preview requires --log-file and --allow-ui-actions"))
				}
			case "open":
				if s.ExpectPopup && !named {
					return fail(2, errors.New("popup teardown requires an owned named test session"))
				}
				if !hasLog {
					return fail(2, errors.New("open requires --log-file to verify fresh navigation"))
				}
				fallthrough
			case "action", "reload":
				jsReload := s.Do == "reload" && *s.JS
				if jsReload && !named && t.Runtime != "movian-go" {
					return fail(2, errors.New("JS reload requires an owned development plugin session"))
				}
				if !*allow {
					return fail(2, errors.New("UI actions require --allow-ui-actions"))
				}
				if s.Do == "reload" && !hasLog && !(jsReload && t.Runtime == "movian-go") {
					return fail(2, errors.New("reload verification requires --log-file"))
				}
			case "assert_log":
				if !hasLog {
					return fail(2, errors.New("assert_log requires --log-file"))
				}
			case "shot":
				needsOutput = true
				if *outDir == "" && !named {
					return fail(2, errors.New("shot requires --out-dir"))
				}
			}
		}
	}

	if named {
		plugins, err := smokeRequiredPlugins(selected)
		if err != nil {
			return fail(2, err)
		}
		t, cleanup, e = smokeNamedSession(ctx, selection, launch, plugins, &diagnosis)
		if e != nil {
			return fail(2, e)
		}
		for _, plugin := range plugins {
			if !slices.Contains(t.Plugins, plugin) && t.PreviewHelper != plugin {
				return fail(2, fmt.Errorf("session %q lacks smoke plugin %q; use another --name or start it with -p DIR (existing session left running)", t.Name, plugin))
			}
		}
		*logPath = t.Log
		ctx = t.pin(ctx)
		if needsOutput && *outDir == "" {
			*outDir, e = os.MkdirTemp(filepath.Dir(t.Profile), "smoke-")
			if e != nil {
				return fail(2, e)
			}
			fmt.Fprintln(stderr, "mdev smoke: screenshots:", *outDir)
		}
	}
	if t.URL == "" || !t.hasWitness() {
		return fail(2, errors.New("run requires a loopback target with configured witnesses"))
	}
	c := t.client()
	defer c.CloseIdleConnections()
	ready, cancel := context.WithTimeout(ctx, 5*time.Second)
	_, e = c.probe(ready, t.Name, t.target)
	cancel()
	if e != nil {
		return fail(2, e)
	}
	reloadPlugins := append([]string(nil), t.Plugins...)
	if t.PreviewHelper != "" {
		// Unlike the normal watch/reload command, smoke explicitly
		// exercises the helper itself (see the js-reload scenario).
		reloadPlugins = append(reloadPlugins, t.PreviewHelper)
	}
	r := smokeRunner{c: c, t: t.target, logPath: *logPath, outDir: *outDir, selection: selection, reloadPlugins: reloadPlugins}
	exit := 0
outer:
	for _, d := range selected {
		r.definition = d.Source
		var delta string
		hasLog := false
		for i, s := range d.Steps {
			var before os.FileInfo
			if *logPath != "" && s.Do != "assert_log" {
				before, e = os.Stat(*logPath)
				if e != nil {
					return fail(2, e)
				}
				if !before.Mode().IsRegular() {
					return fail(2, errors.New("log file must be regular"))
				}
			}
			detail, e := r.step(ctx, d.Name, i+1, s, delta, hasLog)
			if e == nil && before != nil {
				delta, e = smokeLogDelta(*logPath, before)
				hasLog = e == nil
			}
			if e != nil {
				detail = e.Error()
				if exit == 0 {
					exit = 1
				}
				if s.Do == "health" {
					exit = 2
				}
			}
			result := smokeResult{d.Name, i + 1, s.Do, e == nil, detail}
			results = append(results, result)
			if !*jsonOut {
				fmt.Fprintf(stdout, "%s #%d %s ok=%t: %s\n", d.Name, i+1, s.Do, result.OK, detail)
			}
			if e != nil {
				if s.Do == "health" {
					break outer
				}
				break
			}
		}
	}
	if *jsonOut {
		if code := encode(stdout, stderr, results); code != 0 {
			return code, true
		}
	}
	return exit, true
}

// Check keyboard mode before reload can switch it, then check reload
// before preview creates historical staged views.
func smokeOrderSuite(defs []smokeDef) {
	sort.SliceStable(defs, func(i, j int) bool {
		rank := func(name string) int {
			switch name {
			case "health":
				return 0
			case "open-home":
				return 1
			case "keyboard-mode":
				return 2
			case "reload-clean":
				return 3
			default:
				return 4
			}
		}
		return rank(defs[i].Name) < rank(defs[j].Name)
	})
}

func smokeDefinitionBase(definition string) string {
	dir := filepath.Dir(definition)
	root := filepath.Dir(filepath.Dir(filepath.Dir(dir)))
	if dir == filepath.Join(root, "support", "devtools", "smokes") &&
		regularCoreFile(root, "support/configure.inc") && regularCoreFile(root, "src/prop/prop.h") {
		return root
	}
	return dir
}

func smokeRequiredPlugins(definitions []smokeDef) ([]string, error) {
	var roots []string
	for _, d := range definitions {
		if d.Needs.Plugin == nil {
			continue
		}
		path := *d.Needs.Plugin
		if path == "" || hasControl(path) {
			return nil, fmt.Errorf("smoke %q has an invalid needs.plugin", d.Name)
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(smokeDefinitionBase(d.Source), path)
		}
		path, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, fmt.Errorf("smoke %q needs plugin: %w", d.Name, err)
		}
		st, err := os.Stat(path)
		if err != nil || !st.IsDir() {
			return nil, fmt.Errorf("smoke %q needs plugin directory %q", d.Name, path)
		}
		if !slices.Contains(roots, path) {
			roots = append(roots, path)
		}
	}
	return roots, nil
}

func smokeAsset(definition, value string) string {
	if filepath.IsAbs(value) {
		return value
	}
	base := filepath.Join(smokeDefinitionBase(definition), value)
	if info, err := os.Stat(base); err == nil && info.Mode().IsRegular() {
		return base
	}
	if root, _, err := resolveCore(""); err == nil {
		candidate := filepath.Join(root, value)
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return value
}
