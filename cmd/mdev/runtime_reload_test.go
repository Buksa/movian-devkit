package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReloadWatchVerifiesFreshLog(t *testing.T) {
	binary := buildTestMdev(t)
	for _, mode := range []string{"success", "failure"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			one, two, three := filepath.Join(root, "one"), filepath.Join(root, "two"), filepath.Join(root, "three")
			logPath := filepath.Join(root, "runtime.log")
			if err := os.WriteFile(logPath, []byte("Reloaded dev plugin "+three+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/input/action/ReloadData", "/api/input/action/ReloadUI":
					f, e := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0600)
					if e != nil {
						t.Error(e)
						w.WriteHeader(500)
						return
					}
					{
						fmt.Fprintf(f, "Reloaded dev plugin file://%s\nReloaded dev plugin: %s\n", filepath.ToSlash(one), two)
						if mode == "success" {
							fmt.Fprintf(f, "Reloaded dev plugin %s\n", three)
						} else {
							fmt.Fprintf(f, "Unable to compile %s -- SyntaxError: broken\nReloaded dev plugin %s\n", filepath.Join(two, "entry.js"), three+"-extra")
						}
					}
					f.Close()
					w.WriteHeader(204)
				case systemPath:
					fixtureValue(w, "systemname", "reload-fixture")
				default:
					fixture(w, r)

				}
			}))
			defer s.Close()
			cfg := configFile(t, target{Runtime: "movian6", URL: s.URL, ExpectedSystemName: "reload-fixture"})
			args := []string{"reload", "--config", cfg, "--target", "tv", "--log-file", logPath, "--settle", "50ms"}
			args = append(args, "--js", "--plugin", one, "--plugin", two, "--plugin", three)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			var out, errs bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errs
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			err := cmd.Wait()
			if mode == "success" {
				if err != nil || strings.Count(out.String(), `"status":"reloaded"`) != 3 {
					t.Fatalf("%v %s %s", err, &out, &errs)
				}
				return
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatalf("%v %s %s", err, &out, &errs)
			}
			want := []string{`"status":"reloaded"`, `"status":"failed"`, "SyntaxError: broken", `"status":"timeout"`, "plugin not loaded at start? check the log"}
			for _, marker := range want {
				if !strings.Contains(out.String(), marker) {
					t.Fatalf("missing %q in %s [%s]", marker, &out, &errs)
				}
			}
		})
	}
}

type reloadTestOutput chan string

func (o reloadTestOutput) Write(p []byte) (int, error) {
	o <- string(p)
	return len(p), nil
}

func TestReloadExplicitWithoutLog(t *testing.T) {
	binary := buildTestMdev(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/input/action/ReloadData" {
			w.WriteHeader(204)
			return
		}
		fixture(w, r)
	}))
	defer srv.Close()
	cfg := configFile(t, target{Runtime: "movian-go", URL: srv.URL, ExpectedProperties: map[string]string{"global/navigators/current/currentpage/model/type": "home"}})
	out, err := exec.Command(binary, "reload", "--config", cfg, "--target", "tv", "--js").CombinedOutput()
	if err != nil || !strings.Contains(string(out), `"verified":false`) || !strings.Contains(string(out), "ReloadData") {
		t.Fatalf("%v %s", err, out)
	}
}

func TestWatchReloadContinuesAndUsesLastResult(t *testing.T) {
	for _, mode := range []string{"recovery", "last-failure", "no-log"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			log := filepath.Join(root, "runtime.log")
			if err := os.WriteFile(log, nil, 0600); err != nil {
				t.Fatal(err)
			}
			ready := make(chan struct{}, 1)
			calls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/api/input/action/ReloadData" {
					calls++
					f, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0600)
					if err != nil {
						t.Error(err)
						w.WriteHeader(500)
						return
					}
					if (mode == "recovery" && calls == 1) || (mode == "last-failure" && calls == 2) {
						fmt.Fprintf(f, "Unable to compile %s -- fixture error\n", filepath.Join(root, "entry.js"))
					} else {
						fmt.Fprintf(f, "Reloaded dev plugin %s\n", root)
					}
					f.Close()
					w.WriteHeader(204)
					return
				}
				fixture(w, r)
				if r.URL.Path == navTypePath {
					select {
					case ready <- struct{}{}:
					default:
					}
				}
			}))
			defer s.Close()
			cfg := configFile(t, target{Runtime: "movian6", URL: s.URL, ExpectedProperties: map[string]string{"global/navigators/current/currentpage/model/type": "home"}})
			args := []string{"watch", "--js", "--dir", root, "--config", cfg, "--target", "tv", "--settle", "50ms"}
			if mode != "no-log" {
				args = append(args, "--log-file", log, "--plugin", root)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			lines := make(reloadTestOutput, 4)
			done := make(chan int, 1)
			var errs bytes.Buffer
			go func() { done <- run(ctx, args, strings.NewReader(""), lines, &errs) }()
			select {
			case <-ready:
			case code := <-done:
				t.Fatalf("exited before initial probe: %d %s", code, &errs)
			case <-ctx.Done():
				t.Fatal("watch did not start")
			}
			for i, want := range map[string][]string{
				"recovery":     {`"status":"failed"`, `"status":"reloaded"`},
				"last-failure": {`"status":"reloaded"`, `"status":"failed"`},
				"no-log":       {`"verified":false`},
			}[mode] {
				if err := os.WriteFile(filepath.Join(root, "entry.js"), bytes.Repeat([]byte("x"), i+1), 0600); err != nil {
					t.Fatal(err)
				}
				select {
				case line := <-lines:
					if !strings.Contains(line, want) {
						t.Fatalf("want %q: %s", want, line)
					}
				case code := <-done:
					t.Fatalf("watch exited during edit loop: %d %s", code, &errs)
				case <-ctx.Done():
					t.Fatal("watch missed an edit")
				}
			}
			if mode == "last-failure" {
				// An idle scan must not erase the previous failed outcome.
				time.Sleep(600 * time.Millisecond)
			}
			cancel()
			want := 0
			if mode == "last-failure" {
				want = 1
			}
			if rc := <-done; rc != want {
				t.Fatalf("exit=%d want=%d %s", rc, want, &errs)
			}
		})
	}
}

func TestReloadStopsEarlyAndKeepsCompileErrorPrecedence(t *testing.T) {
	root := t.TempDir()
	log := filepath.Join(root, "runtime.log")
	if err := os.WriteFile(log, nil, 0600); err != nil {
		t.Fatal(err)
	}
	errorWritten := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			close(errorWritten)
			return
		}
		fmt.Fprintf(f, "Reloaded dev plugin %s\n", root)
		go func() {
			defer close(errorWritten)
			defer f.Close()
			time.Sleep(20 * time.Millisecond)
			fmt.Fprintf(f, "Unable to compile %s -- fixture error\n", filepath.Join(root, "entry.js"))
		}()
		w.WriteHeader(204)
	}))
	defer s.Close()
	c := newClient()
	defer c.CloseIdleConnections()
	var out, errs bytes.Buffer
	start := time.Now()
	rc := runtimeReload(context.Background(), c, target{URL: s.URL}, log, "ReloadData", []string{root}, 3*time.Second, &out, &errs)
	<-errorWritten
	if rc != 1 || !strings.Contains(out.String(), `"status":"failed"`) || time.Since(start) >= 2*time.Second {
		t.Fatalf("rc=%d elapsed=%s %s %s", rc, time.Since(start), &out, &errs)
	}
}

// Lines recorded from Movian Go 8.4.6 and C M7, with shortened paths; the
// "synthetic" rows follow the engines' log formats but were not recorded.
func TestReloadUIViewOpenFailures(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		fail       bool
	}{
		{"go missing view", `2026/12/26 22:28:36 GLW             [ERROR]: Unable to open "file:///w/p/views/top.view" -- open /w/p/views/top.view: no such file or directory`, true},
		{"go missing include", `2026/12/26 22:28:43 GLW             [ERROR]: View error in file:///w/p/views/inc.view:1: Unable to open "file:///w/p/views/part.view" -- open /w/p/views/part.view: no such file or directory`, true},
		{"c missing view", `22:27:46.007: GLW             [ERROR]: Error file:///w/p/views/top.view:0: Unable to open "file:///w/p/views/top.view" -- No such file or directory`, true},
		{"c missing include", `22:27:52.443: GLW             [ERROR]: Error file:///w/p/views/inc.view:1: Unable to open "file:///w/p/views/part.view" -- No such file or directory`, true},
		{"go missing view inside an archive", `2026/12/26 22:30:09 GLW             [ERROR]: Unable to open "zip:///w/other.zip/views/gone.view" -- Entry not found in archive`, true},
		{"c missing view inside an archive", `22:30:09.125: GLW             [ERROR]: Error zip:///w/other.zip/views/gone.view:0: Unable to open "zip:///w/other.zip/views/gone.view" -- Entry not found in archive`, true},
		{"synthetic missing image", `22:30:09.125: GLW             [ERROR]: Unable to load image file:///w/p/views/gone.png -- No such file or directory`, false},
		{"synthetic other subsystem", `22:30:09.125: plugins         [ERROR]: Unable to open "/w/p.zip" -- No such file or directory`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "runtime.log")
			if err := os.WriteFile(log, nil, 0600); err != nil {
				t.Fatal(err)
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := os.WriteFile(log, []byte(tc.line+"\n"), 0600); err != nil {
					t.Error(err)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer s.Close()
			c := newClient()
			defer c.CloseIdleConnections()
			var out, errs bytes.Buffer
			rc := runtimeReload(context.Background(), c, target{URL: s.URL}, log, "ReloadUI", nil, 10*time.Millisecond, &out, &errs)
			if (rc != 0) != tc.fail || tc.fail && !strings.Contains(out.String(), ".view") {
				t.Fatalf("exit %d, want failure %v: %s %s", rc, tc.fail, &out, &errs)
			}
		})
	}
}
