package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestPreviewRejectsSuccessWithoutRenderEvidence(t *testing.T) {
	for _, mode := range []string{"valid", "missing-log", "bad-view"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			view, logPath := filepath.Join(dir, "fixture.view"), filepath.Join(dir, "movian.log")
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
					if err := json.Unmarshal(decoded, &opts); err != nil || opts["view"] != view {
						t.Errorf("invalid preview route: %q %v", decoded, err)
					}
					if mode != "missing-log" {
						f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0600)
						if err != nil {
							t.Error(err)
						} else {
							fmt.Fprintf(f, "viewpreview: showing %s (no fixture)\n", view)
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
					fixtureValue(w, "glwview", view)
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
			cli(t, want, "preview", "--config", cfg, "--target", "tv", "--log-file", logPath, view)
		})
	}
}
