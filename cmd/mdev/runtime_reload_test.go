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
	for _, mode := range []string{"success", "failure", "watch-ui", "watch-js"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			one, two, three := filepath.Join(root, "one"), filepath.Join(root, "two"), filepath.Join(root, "three")
			logPath := filepath.Join(root, "runtime.log")
			if err := os.WriteFile(logPath, []byte("Reloaded dev plugin "+three+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			probeReady := make(chan struct{}, 1)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/input/action/ReloadData", "/api/input/action/ReloadUI":
					f, e := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0600)
					if e != nil {
						t.Error(e)
						w.WriteHeader(500)
						return
					}
					switch mode {
					case "watch-ui":
						fmt.Fprintf(f, "GLW [ERROR]: Error changed.view:2: bad token\n")
					default:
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
					if r.URL.Path == navTypePath {
						select {
						case probeReady <- struct{}{}:
						default:
						}
					}
				}
			}))
			defer s.Close()
			cfg := configFile(t, target{Runtime: "movian6", URL: s.URL, ExpectedSystemName: "reload-fixture"})
			args := []string{"reload", "--config", cfg, "--target", "tv", "--log-file", logPath, "--settle", "50ms"}
			if mode != "watch-ui" {
				args = append(args, "--js", "--plugin", one, "--plugin", two, "--plugin", three)
			}
			if strings.HasPrefix(mode, "watch-") {
				args[0] = "watch"
				args = append(args, "--dir", root)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			var out, errs bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errs
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(mode, "watch-") {
				name := "changed.view"
				if mode == "watch-js" {
					name = "changed.js"
				}
				select {
				case <-probeReady:
					if err := os.WriteFile(filepath.Join(root, name), []byte("new"), 0600); err != nil {
						cancel()
						_ = cmd.Wait()
						t.Fatal(err)
					}
				case <-ctx.Done():
					_ = cmd.Wait()
					t.Fatal("watch did not start")
				}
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
			want := []string{`"status":"reloaded"`, `"status":"failed"`, "SyntaxError: broken", `"status":"timeout"`}
			if mode == "watch-ui" {
				want = []string{"bad token", `"ok":false`}
			}
			for _, marker := range want {
				if !strings.Contains(out.String(), marker) {
					t.Fatalf("missing %q in %s [%s]", marker, &out, &errs)
				}
			}
		})
	}
}
