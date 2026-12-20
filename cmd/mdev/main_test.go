package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	navURLPath  = "/api/prop/global/navigators/current/currentpage/url"
	navTypePath = "/api/prop/global/navigators/current/currentpage/model/type"
	missingPath = "/api/prop/global/devkit_missing"
	systemPath  = "/api/prop/global/app/systemname"
)

func fixtureValue(w http.ResponseWriter, name, value string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "%s (ref:4 xref:1) is a %s\n", name, value)
}

func fixture(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case navURLPath:
		fixtureValue(w, "url", "page:home?dummy=private")
	case navTypePath:
		fixtureValue(w, "type", "home")
	case missingPath:
		fixtureValue(w, "devkit_missing", "(void)")
	case systemPath:
		fixtureValue(w, "systemname", "")
	default:
		http.NotFound(w, r)
	}
}

func configFile(t *testing.T, tar target) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.json")
	config, err := json.Marshal(registry{Version: 1, Targets: map[string]target{"tv": tar}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, config, 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func cli(t *testing.T, codeWant int, args ...string) (string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	if code := run(context.Background(), args, strings.NewReader("in put"), &out, &errs); code != codeWant {
		t.Fatalf("code=%d want=%d stdout=%q stderr=%q", code, codeWant, out.String(), errs.String())
	}
	return out.String(), errs.String()
}

func TestDoctorMakesNoRequest(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer s.Close()
	f := configFile(t, target{Runtime: "movian-go", URL: s.URL})
	out, _ := cli(t, 0, "doctor", "--config", f, "--target", "tv")
	if requests.Load() != 0 || !strings.Contains(out, `"connection_attempted":false`) {
		t.Fatal(out)
	}
}

func TestProbeAndProperty(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(fixture))
	defer s.Close()
	f := configFile(t, target{Runtime: "movian-go", URL: s.URL})
	base := []string{"--config", f, "--target", "tv"}
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	out, _ := cli(t, 0, append([]string{"probe"}, base...)...)
	if !strings.Contains(out, `"identity":"not_checked"`) || !strings.Contains(out, `"runtime_attested":false`) ||
		!strings.Contains(out, `"navigation_type":"home"`) || strings.Contains(out, "private") {
		t.Fatal(out)
	}
	p := strings.TrimPrefix(navTypePath, "/api/prop/")
	cli(t, 2, append(append([]string{"prop"}, base...), p)...)
	out, errOut := cli(t, 0, append(append([]string{"prop"}, base...), "--allow-unverified", p)...)
	if !strings.Contains(out, `"value":"home"`) || !strings.Contains(errOut, "not authenticated") {
		t.Fatalf("%s %s", out, errOut)
	}
	out, errOut = cli(t, 1, append(append([]string{"prop"}, base...), "--allow-unverified", "global/devkit_missing")...)
	if out != "" || !strings.Contains(errOut, "no readable value") {
		t.Fatalf("%s %s", out, errOut)
	}
}

func TestIdentityWitnesses(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(fixture))
	defer s.Close()
	matching := strings.TrimPrefix(navTypePath, "/api/prop/")
	f := configFile(t, target{Runtime: "m7", URL: s.URL, ExpectedProperties: map[string]string{matching: "home"}})
	out, _ := cli(t, 0, "probe", "--config", f, "--target", "tv")
	if !strings.Contains(out, `"identity":"configured_witnesses_matched"`) || !strings.Contains(out, `"runtime_attested":false`) {
		t.Fatal(out)
	}
	cli(t, 0, "prop", "--config", f, "--target", "tv", matching)
	f = configFile(t, target{Runtime: "movian6", URL: s.URL, ExpectedProperties: map[string]string{matching: "movies"}})
	out, errOut := cli(t, 1, "prop", "--config", f, "--target", "tv", "--allow-unverified", matching)
	if out != "" || !strings.Contains(errOut, "identity witness did not match") {
		t.Fatalf("%s %s", out, errOut)
	}
	f = configFile(t, target{Runtime: "movian-go", URL: s.URL, ExpectedSystemName: "Not empty"})
	cli(t, 1, "probe", "--config", f, "--target", "tv")
}

func TestForeignResponsesRejected(t *testing.T) {
	for _, tc := range []struct {
		name  string
		serve http.HandlerFunc
		want  string
	}{
		{"html200", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>") }, "expected text/plain"},
		{"empty200", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(200)
		}, "empty or invalid"},
		{"wrong property", func(w http.ResponseWriter, r *http.Request) { fixtureValue(w, "other", "home") }, "different property"},
		{"void navigation", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == navURLPath {
				fixtureValue(w, "url", "(void)")
				return
			}
			fixture(w, r)
		}, "not recognizable"},
		{"oversize", func(w http.ResponseWriter, r *http.Request) {
			fixtureValue(w, "url", strings.Repeat("x", maxPropBytes))
		}, "too large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(tc.serve)
			defer s.Close()
			out, errOut := cli(t, 1, "probe", "--config", configFile(t, target{Runtime: "movian-go", URL: s.URL}), "--target", "tv")
			if out != "" || !strings.Contains(errOut, tc.want) {
				t.Fatalf("%s %s", out, errOut)
			}
		})
	}
}

func TestRedirectNotFollowedAndDeadline(t *testing.T) {
	var hits atomic.Int32
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dst.URL, http.StatusFound)
	}))
	defer src.Close()
	_, errOut := cli(t, 1, "probe", "--config", configFile(t, target{Runtime: "movian-go", URL: src.URL}), "--target", "tv")
	if hits.Load() != 0 || !strings.Contains(errOut, "HTTP 302") {
		t.Fatal(errOut)
	}
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	f := configFile(t, target{Runtime: "movian-go", URL: slow.URL})
	before := time.Now()
	_, errOut = cli(t, 1, "probe", "--timeout", "30ms", "--config", f, "--target", "tv")
	if time.Since(before) > time.Second || !strings.Contains(errOut, "deadline") {
		t.Fatal(errOut)
	}
}

func TestExtendedDeadlineAllowsSlowResponseHeaders(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == navURLPath {
			delay := time.NewTimer(6 * time.Second)
			defer delay.Stop()
			select {
			case <-delay.C:
			case <-r.Context().Done():
				return
			}
		}
		fixture(w, r)
	}))
	defer s.Close()

	out, _ := cli(t, 0, "probe", "--timeout", "10s", "--config",
		configFile(t, target{Runtime: "movian-go", URL: s.URL}), "--target", "tv")
	if !strings.Contains(out, `"navigation_type":"home"`) {
		t.Fatal(out)
	}
}

func TestStrictConfig(t *testing.T) {
	valid := `{"version":1,"targets":{"tv":{"runtime":"movian-go","url":"http://127.0.0.1:42000"}}}`
	for _, s := range []string{
		strings.Replace(valid, "127.0.0.1", "192.0.2.10", 1),
		strings.Replace(valid, "127.0.0.1", "localhost", 1),
		strings.Replace(valid, "127.0.0.1", "untrusted@127.0.0.1", 1),
		strings.Replace(valid, ":42000", ":42000/api", 1),
		strings.Replace(valid, ":42000", ":42000/?q=x", 1),
		strings.Replace(valid, ":42000", ":42000/#", 1),
		strings.Replace(valid, ":42000", "", 1),
		strings.Replace(valid, `"version":1`, `"version":2`, 1),
		strings.Replace(valid, `"version":1`, `"version":1,"version":1`, 1),
		strings.Replace(valid, `"version":1`, `"Version":1`, 1),
		strings.Replace(valid, `"tv"`, `".invalid"`, 1),
		`{"version":1,"targets":{}}`,
		strings.Replace(valid, `"runtime":"movian-go"`, `"runtime":"movian-go","expected_properties":{"global/test":"1","global/test":"2"}`, 1),
		strings.Replace(valid, `"runtime":"movian-go"`, `"runtime":"movian-go","expected_properties":{"global/test":"(void)"}`, 1),
		strings.Replace(valid, `"runtime":"movian-go"`, `"runtime":"movian-go","expected_properties":{"global/test":1}`, 1),
		strings.Replace(valid, `"runtime":"movian-go"`, `"runtime":"movian-go","unexpected":1`, 1),
		valid + "{}",
	} {
		f := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(f, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		cli(t, 2, "doctor", "--config", f, "--target", "tv")
	}
	f := configFile(t, target{Runtime: "movian6", URL: "http://[::1]:42000/"})
	out, _ := cli(t, 0, "doctor", "--config", f, "--target", "tv")
	if !strings.Contains(out, `"configured_url":"http://[::1]:42000"`) {
		t.Fatal(out)
	}
	cli(t, 2, "doctor", "--config", f, "--target", "unset")
}

func TestLegacyForwarding(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	p := filepath.Join(t.TempDir(), "fixture with spaces")
	body := "#!/bin/sh\nread -r line || :\nprintf '<%s>\\n' \"$line\" \"$@\"\nprintf 'err only\\n' >&2\nexit 23\n"
	if err := os.WriteFile(p, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	f := configFile(t, target{Runtime: "movian6", LegacyExecutable: p})
	out, errOut := cli(t, 23, "legacy", "--config", f, "--target", "tv", "--", "--someflag", "two words", "", ";", "$HOME")
	if want := "<in put>\n<--someflag>\n<two words>\n<>\n<;>\n<$HOME>\n"; out != want || errOut != "err only\n" {
		t.Fatalf("stdout=%q stderr=%q", out, errOut)
	}
}

func buildTestMdev(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("build and invoke application")
	}
	guardTestProcesses(t)
	binary := filepath.Join(t.TempDir(), "mdev")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	b := exec.Command("go", "build", "-buildvcs=false", "-o", binary, ".")
	if output, err := b.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, output)
	}
	return binary
}

func TestEntryPoint(t *testing.T) {
	binary := buildTestMdev(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second*5)
	defer cancel()
	s := httptest.NewServer(http.HandlerFunc(fixture))
	defer s.Close()
	f := configFile(t, target{Runtime: "movian-go", URL: s.URL})
	cmd := exec.CommandContext(ctx, binary, "probe", "--config", f, "--target", "tv")
	cmd.Stdin = strings.NewReader("")
	cmd.Stderr = io.Discard
	output, err := cmd.Output()
	if err != nil || !strings.Contains(string(output), `"navigation_type":"home"`) {
		t.Fatalf("entry point: %v %q", err, output)
	}
}
