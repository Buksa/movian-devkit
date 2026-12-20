package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type doctorFixture struct {
	root, analyzer, depfile, source, header, metadata string
}

func newDoctorFixture(t *testing.T, script string) doctorFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX analyzer fixture")
	}
	root := t.TempDir()
	f := doctorFixture{
		root: root, analyzer: filepath.Join(root, "build.debug", "movian-analyze"), depfile: filepath.Join(root, "build.debug", "src", "a.d"),
		source: filepath.Join(root, "src", "a.c"), header: filepath.Join(root, "src", "a header.h"), metadata: filepath.Join(root, "meta.json"),
	}
	// Backdate inputs deterministically; mutations use forward timestamps so
	// tests never depend on filesystem timestamp granularity or sleeps.
	old := time.Now().Add(-time.Hour)
	write := func(path, text string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "Makefile"), "MOVIAN_ANALYZE_CORE_OBJS = \\\n ${BUILDDIR}/src/a.o\n", 0600)
	write(filepath.Join(root, "support", "configure.inc"), "", 0600)
	write(filepath.Join(root, "src", "prop", "prop.h"), "", 0600)
	write(f.source, "", 0600)
	write(f.header, "", 0600)
	write(f.depfile, "build.debug/src/a.o: src/a.c \\\n src/a\\ header.h\nsrc/a\\ header.h:\n", 0600)
	write(filepath.Join(root, "res", "ecmascript", "modules", "movian", "page.js"), "", 0600)
	write(f.metadata, `{"glw":{"widgets":[{"name":"label","registered":true,"aliases":["alias"]},{"name":"unsupported"}],"functions":[{"name":"foo"}]},"js":{"modules":[{"name":"movian/page","source":{"file":"res/ecmascript/modules/movian/page.js","line":1}}]}}`, 0600)

	script = "#!/bin/sh\n# " + doctorSelectionPrefix + "[src/a.o]\n" + script
	if err := os.WriteFile(f.analyzer, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return f
}

const doctorFakeAnalyzer = `test "$2" = --root && test "$4" = --skin && test -f "$6" || exit 5
case "$1" in
  --tokens)
    printf '{"tokens":[]}\n'
    exit 0 ;;
  --check|--js) ;;
  *) exit 6 ;;
esac
if grep -Eq '@|=>|widget\(' "$6"; then
  if [ "$C_ANALYZER" = 1 ]; then
    printf '{"file":"%s","line":2,"error":"Deliberate syntax error"}\n' "$6"
  else
    printf '{"ok":false,"file":"%s","line":2,"error":"Deliberate syntax error"}\n' "$6"
  fi
  exit 1
fi
printf '{"ok":true}\n'
`

func (f doctorFixture) run(bin string) ([]byte, error) {
	return exec.Command(bin, "lsp", "doctor", "--core", f.root, "--metadata", f.metadata, "--analyzer", f.analyzer).CombinedOutput()
}

func TestNativeLSPDoctorAcceptsCAnalyzerRejection(t *testing.T) {
	t.Setenv("C_ANALYZER", "1")
	f := newDoctorFixture(t, doctorFakeAnalyzer)
	out, err := f.run(buildTestMdev(t))
	if err != nil {
		t.Fatalf("doctor: %v, output: %s", err, out)
	}
	for _, want := range []string{"OK movian-analyze", "NOT CHECKED metadata generator freshness", "OK lsp analyzer .view", "OK lsp analyzer .js", "OK lsp completion", "OK lsp initialize/shutdown"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("missing %q: %s", want, out)
		}
	}
}

func TestNativeLSPDoctorUsesTemporarySnapshot(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	f := newDoctorFixture(t, `case "$6" in
  "$TMPDIR"/mdev-lsp-doctor-*/*) ;;
  *) exit 42 ;;
esac
`+doctorFakeAnalyzer)
	out, err := f.run(buildTestMdev(t))
	if err != nil {
		t.Fatalf("doctor: %v, output: %s", err, out)
	}
	files, err := os.ReadDir(tmp)
	if err != nil || len(files) != 0 {
		t.Fatalf("temporary fixture leak: %v, %v", files, err)
	}
}

func TestNativeLSPDoctorAcceptsSymlinkedPrerequisites(t *testing.T) {
	f := newDoctorFixture(t, doctorFakeAnalyzer)
	alias := filepath.Join(t.TempDir(), "build path")
	doctorMust(t, os.Symlink(f.root, alias))

	// The compiler recorded its original spelling of the checkout. Passing
	// either spelling to the CLI must not change source or header checks.
	escape := func(path string) string {
		return strings.ReplaceAll(filepath.ToSlash(path), " ", "\\ ")
	}
	writeDepfile := func(prereqs ...string) {
		t.Helper()
		rule := "build.debug/src/a.o:"
		for _, path := range prereqs {
			rule += " " + escape(path)
		}
		doctorMust(t, os.WriteFile(f.depfile, []byte(rule+"\n"), 0600))
	}
	source := filepath.Join(alias, "src", "a.c")
	header := filepath.Join(alias, "src", "a header.h")
	writeDepfile(source, header)
	bin := buildTestMdev(t)
	for _, root := range []string{f.root, alias} {
		v := f
		v.root = root
		out, err := v.run(bin)
		if err != nil || !bytes.Contains(out, []byte("OK movian-analyze")) {
			t.Fatalf("doctor with --core %s: %v, output: %s", root, err, out)
		}
	}
	doctorTouchFuture(t, f.header)
	if out, err := f.run(bin); err == nil || !bytes.Contains(out, []byte("a header.h (git checkout")) {
		t.Fatalf("doctor did not check symlinked header freshness: %v, output: %s", err, out)
	}
	doctorMust(t, os.Remove(f.header))
	if out, err := f.run(bin); err == nil || !bytes.Contains(out, []byte("build input missing")) {
		t.Fatalf("doctor ignored a removed dependency behind a symlink: %v, output: %s", err, out)
	}
	writeDepfile(header)
	if out, err := f.run(bin); err == nil || !bytes.Contains(out, []byte("missing source prerequisite")) {
		t.Fatalf("doctor accepted a rule missing its source: %v, output: %s", err, out)
	}
}

func TestNativeLSPDoctorRejectsStaleBuildAndBrokenProbes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX analyzer fixture")
	}
	bin := buildTestMdev(t)
	for _, test := range []struct {
		name, want string
		mutate     func(*testing.T, doctorFixture)
	}{
		{"newer-source", "older than", func(t *testing.T, f doctorFixture) { doctorTouchFuture(t, f.source) }},
		{"newer-dependency", "a header.h", func(t *testing.T, f doctorFixture) { doctorTouchFuture(t, f.header) }},
		{"removed-dependency", "build input missing", func(t *testing.T, f doctorFixture) { doctorMust(t, os.Remove(f.header)) }},
		{"missing-depfile", "unreadable depfile", func(t *testing.T, f doctorFixture) { doctorMust(t, os.Remove(f.depfile)) }},
		{"empty-depfile", "missing source prerequisite", func(t *testing.T, f doctorFixture) {
			doctorMust(t, os.WriteFile(f.depfile, []byte("build.debug/src/a.o:\n"), 0600))
		}},
		{"different-selection", "embedded object selection does not match", func(t *testing.T, f doctorFixture) {
			p, err := os.ReadFile(f.analyzer)
			doctorMust(t, err)
			doctorMust(t, os.WriteFile(f.analyzer, bytes.ReplaceAll(p, []byte("[src/a.o]"), []byte("[src/b.o]")), 0700))
		}},
		{"missing-analyzer", "analyzer binary not found", func(t *testing.T, f doctorFixture) { doctorMust(t, os.Remove(f.analyzer)) }},
		{"unusable-analyzer", "analyzer is not executable", func(t *testing.T, f doctorFixture) { doctorMust(t, os.Chmod(f.analyzer, 0600)) }},
		{"invalid-accepted", "expected source \"movian-glw\"", func(t *testing.T, f doctorFixture) {
			doctorMust(t, os.WriteFile(f.analyzer, []byte("#!/bin/sh\n# "+doctorSelectionPrefix+"[src/a.o]\nif [ \"$1\" = --tokens ]; then printf '{\"tokens\":[]}\\n'; else printf '{\"ok\":true}\\n'; fi\n"), 0700))
		}},
		{"broken-analyzer-output", "returned invalid JSON", func(t *testing.T, f doctorFixture) {
			doctorMust(t, os.WriteFile(f.analyzer, []byte("#!/bin/sh\n# "+doctorSelectionPrefix+"[src/a.o]\nprintf 'malformed result\\n'\n"), 0700))
		}},
		{"missing-metadata", "lsp metadata", func(t *testing.T, f doctorFixture) { doctorMust(t, os.Remove(f.metadata)) }},
		{"incomplete-metadata", "missing GLW widgets, GLW functions, or JS modules", func(t *testing.T, f doctorFixture) {
			doctorMust(t, os.WriteFile(f.metadata, []byte("{}"), 0600))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newDoctorFixture(t, doctorFakeAnalyzer)
			test.mutate(t, f)
			out, err := f.run(bin)
			if ex, ok := err.(*exec.ExitError); !ok || ex.ExitCode() != 1 || !strings.Contains(string(out), test.want) {
				t.Fatalf("expected exit 1 and %q, got %v\n%s", test.want, err, out)
			}
		})
	}
}

func doctorTouchFuture(t *testing.T, path string) {
	t.Helper()
	future := time.Now().Add(time.Hour)
	doctorMust(t, os.Chtimes(path, future, future))
}

func doctorMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
