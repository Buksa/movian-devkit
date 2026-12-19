package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPropertyDirectoryScalarContext(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		wantScalar     bool
		wantChildren   int
	}{
		{"bare", "type (ref:4 xref:1) is a directory\n", true, 0},
		{"subscriber-metadata", "type (ref:4 xref:1) is a directory\nValue Subscribers:\n  inspector\n", true, 0},
		{"has-children", "type (ref:4 xref:1) is a directory\n  something\n", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := parseProperty([]byte(tc.response), currentPagePath+"model/type")
			if err != nil || p.hasScalar() != tc.wantScalar || p.hasValue() || !p.isDirectory() || len(p.Children) != tc.wantChildren {
				t.Fatalf("unexpected scalar or tree interpretation: %+v %v", p, err)
			}
			if got := smokeValue("global/nodes", p); got != float64(tc.wantChildren) {
				t.Fatalf("smoke tree count changed: %v", got)
			}
		})
	}
}

func TestDirectoryPageNavigation(t *testing.T) {
	const route = "devkitlive:home"
	log := filepath.Join(t.TempDir(), "movian.log")
	if err := os.WriteFile(log, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var opened atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/open":
			if r.URL.Query().Get("url") != route {
				http.Error(w, "unexpected route", http.StatusBadRequest)
				return
			}
			f, err := os.OpenFile(log, os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				http.Error(w, "missing fixture log", http.StatusInternalServerError)
				return
			}
			_, err = f.WriteString("navigator |I| Opening " + route + "\n")
			_ = f.Close()
			if err != nil {
				http.Error(w, "could not write fixture log", http.StatusInternalServerError)
				return
			}
			opened.Store(true)
			w.WriteHeader(http.StatusFound)
		case navURLPath:
			if opened.Load() {
				fixtureValue(w, "url", route)
			} else {
				fixtureValue(w, "url", "page:home")
			}
		case navTypePath:
			if opened.Load() {
				fixtureValue(w, "type", "directory")
			} else {
				fixtureValue(w, "type", "home")
			}
		case "/api/prop/" + currentPagePath + "model/loading":
			fixtureValue(w, "loading", "0")
		case "/api/prop/" + currentPagePath + "model/metadata/title":
			fixtureValue(w, "title", "directory")
		case "/api/prop/global/popups":
			fixtureValue(w, "popups", "directory")
		case systemPath:
			fixtureValue(w, "systemname", "Directory Fixture")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	target := target{Runtime: "movian6", URL: server.URL, ExpectedSystemName: "Directory Fixture"}
	config := configFile(t, target)
	t.Run("open", func(t *testing.T) {
		opened.Store(false)
		out, _ := cli(t, 0, "open", "--config", config, "--target", "tv", "--timeout", "1500ms", route)
		if !strings.Contains(out, `"url":"devkitlive:home"`) ||
			!strings.Contains(out, `"type":"directory"`) || !strings.Contains(out, `"title":"directory"`) {
			t.Fatalf("unexpected page: %s", out)
		}
	})
	t.Run("probe", func(t *testing.T) {
		opened.Store(true)
		out, _ := cli(t, 0, "probe", "--config", config, "--target", "tv")
		if !strings.Contains(out, `"navigation_type":"directory"`) ||
			!strings.Contains(out, `"identity":"configured_witnesses_matched"`) {
			t.Fatalf("unexpected probe: %s", out)
		}
	})
	t.Run("smoke", func(t *testing.T) {
		opened.Store(false)
		c := newClient()
		defer c.CloseIdleConnections()
		r := smokeRunner{c: c, t: target, logPath: log}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		for _, s := range []smokeStep{
			{Do: "open", URL: route},
			{Do: "assert_prop", Path: currentPagePath + "model/type", Equals: []byte(`"directory"`)},
			{Do: "assert_prop", Path: "global/popups", Equals: []byte("0")},
		} {
			if _, err := r.step(ctx, "directory", 1, s, "", false); err != nil {
				t.Fatalf("%s %s: %v", s.Do, s.Path, err)
			}
		}
	})
}
