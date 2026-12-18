package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRuntimeAttachOperations(t *testing.T) {
	var navigated atomic.Bool
	var forbidden atomic.Bool
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case systemPath:
			fixtureValue(w, "systemname", "runtime-test")
		case navURLPath:
			if navigated.Load() {
				fixtureValue(w, "url", "page:second")
			} else {
				fixture(w, r)
			}
		case navTypePath:
			fixture(w, r)
		case "/api/prop/global/navigators/current/currentpage/model/loading":
			fixtureValue(w, "loading", "(void)")
		case "/api/prop/global/navigators/current/currentpage/model/metadata/title":
			fixtureValue(w, "title", "(void)")
		case "/api/open":
			if r.Method != http.MethodGet || r.URL.Query().Get("url") != "page:second" {
				t.Error(r.URL.String())
			}
			navigated.Store(true)
			w.Header().Set("Location", "/forbidden")
			w.WriteHeader(302)
		case "/api/input/action/ReloadUI", "/api/input/action/Down":
			if r.Method != http.MethodPost {
				t.Error("wrong method", r.Method)
			}
			w.WriteHeader(204)
		case "/api/screenshot/raw":
			w.Write(pic.Bytes())
		case "/forbidden", "/api/screenshot":
			forbidden.Store(true)
			w.WriteHeader(500)
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	cfg := configFile(t, target{Runtime: "movian6", URL: s.URL, ExpectedSystemName: "runtime-test"})
	invoke := func(code int, cmd string, args ...string) string {
		t.Helper()
		argv := append([]string{cmd, "--config", cfg, "--target", "tv"}, args...)
		var out, errs bytes.Buffer
		if rc := runRuntime(context.Background(), argv, &out, &errs); rc != code {
			t.Fatalf("%s: got %d, want %d: %s", cmd, rc, code, errs.String())
		}
		return out.String()
	}
	invoke(0, "open", "page:second")
	invoke(1, "open", "page:second")
	invoke(0, "key", "Down")
	invoke(0, "reload")
	invoke(0, "props", strings.TrimPrefix(navTypePath, "/api/prop/"))
	dest := filepath.Join(t.TempDir(), "frame.png")
	invoke(0, "shot", "--out", dest)
	invoke(3, "shot", "--if-changed", "--out", dest)
	actual, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(actual, pic.Bytes()) {
		t.Fatal("invalid saved frame", err)
	}
	if forbidden.Load() {
		t.Fatal("unexpected redirect or upload endpoint")
	}
}
