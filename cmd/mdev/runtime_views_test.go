package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestPreviewRejectsSuccessWithoutRenderEvidence(t *testing.T) {
	for _, mode := range []string{"valid", "missing-log", "bad-view", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			view, logPath := filepath.Join(dir, "fixture.view"), filepath.Join(dir, "movian.log")
			fileURL := func(p string) string {
				p = filepath.ToSlash(p)
				if !strings.HasPrefix(p, "/") {
					p = "/" + p
				}
				return "file://" + p
			}
			fixturePath := filepath.Join(dir, "fixture.json")
			if err := os.WriteFile(logPath, nil, 0600); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			route := "page:home"
			base := "/api/prop/global/navigators/current/currentpage/model/"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.URL.Path {
				case "/api/open":
					route = r.URL.Query().Get("url")
					encoded := route[len("viewpreview:show:"):]
					decoded, err := base64.StdEncoding.DecodeString(encoded)
					if err != nil {
						t.Error(err)
					}
					var opts map[string]string
					if err := json.Unmarshal(decoded, &opts); err != nil || opts["view"] != fileURL(view) || opts["fixture"] != fileURL(fixturePath) {
						t.Errorf("invalid preview route: %q %v", decoded, err)
					}
					if mode != "missing-log" {
						f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0600)
						if err != nil {
							t.Error(err)
						} else {
							if mode == "unreadable" {
								fmt.Fprintf(f, "viewpreview: ERROR: view file not found or unreadable: %s\n", fileURL(view))
							} else {
								fmt.Fprintf(f, "viewpreview: showing %s fixture=%s\n", fileURL(view), fileURL(fixturePath))
							}
							if mode == "bad-view" {
								fmt.Fprintf(f, "GLW [ERROR] View error in %s:2\n", view)
							}
							f.Close()
						}
					}
					w.WriteHeader(302)
				case "/api/input/action/ReloadUI":
					w.WriteHeader(204)
				case navURLPath:
					fixtureValue(w, "url", route)
				case navTypePath:
					fixtureValue(w, "type", "raw")
				case systemPath:
					fixtureValue(w, "systemname", "runtime-preview-test")
				case base + "metadata/glwview":
					fixtureValue(w, "glwview", fileURL(view))
				case base + "metadata/title":
					fixtureValue(w, "title", "Test preview")
				case base + "loading":
					fixtureValue(w, "loading", "0")
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			cfg := configFile(t, target{Runtime: "movian6", URL: srv.URL, ExpectedSystemName: "runtime-preview-test"})
			want := 1
			if mode == "valid" {
				want = 0
			}
			_, diagnostic := cli(t, want, "preview", "--config", cfg, "--target", "tv", "--log-file", logPath, "--fixture", fixturePath, view)
			if mode == "unreadable" && !strings.Contains(diagnostic, "file ACL remains in force") {
				t.Fatal(diagnostic)
			}
		})
	}
}
