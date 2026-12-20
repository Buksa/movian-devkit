package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSmokeReloadEvidence(t *testing.T) {
	d := t.TempDir()
	one := filepath.Join(d, "one")
	two := filepath.Join(d, "two")
	cases := []struct {
		name, runtime string
		js            bool
		stale, fresh  string
		want          string
		wantFailure   bool
	}{
		{name: "both", js: true, fresh: fmt.Sprintf("Reloaded dev plugin %s\nReloaded dev plugin %s\n", one, two), want: "JS reload:"},
		{name: "missing", js: true, stale: "Reloaded dev plugin " + two + "\n", fresh: "Reloaded dev plugin " + one + "\n", want: two + ": timeout", wantFailure: true},
		{name: "compile", js: true, fresh: fmt.Sprintf("Reloaded dev plugin %s\nReloaded dev plugin %s\nUnable to compile %s -- SyntaxError\n", one, two, filepath.Join(two, "entry.js")), want: two + ": failed", wantFailure: true},
		{name: "go-with-fresh-evidence", runtime: "movian-go", js: true, fresh: fmt.Sprintf("Reloaded dev plugin %s\nReloaded dev plugin %s\n", one, two), want: "JS reload:"},
		{name: "go", runtime: "movian-go", js: true, want: "Movian Go reports no reload evidence after ReloadData", wantFailure: true},
		{name: "ui", want: "no GLW errors in fresh log"},
		{name: "ui-error", fresh: "GLW |E| Error test.view:3: broken\n", want: "GLW errors after ReloadUI", wantFailure: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			log := filepath.Join(t.TempDir(), "movian.log")
			if err := os.WriteFile(log, []byte(tc.stale), 0600); err != nil {
				t.Fatal(err)
			}
			action := "ReloadUI"
			if tc.js {
				action = "ReloadData"
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/input/action/"+action {
					t.Errorf("incorrect reload request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				f, err := os.OpenFile(log, os.O_WRONLY|os.O_APPEND, 0600)
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				_, err = f.WriteString(tc.fresh)
				f.Close()
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer srv.Close()
			c := newClient()
			defer c.CloseIdleConnections()
			r := smokeRunner{
				c: c, t: target{URL: srv.URL, Runtime: tc.runtime}, logPath: log,
				selection: attachOptions{session: "fake"}, reloadPlugins: []string{one, two},
			}
			detail, err := r.step(context.Background(), "reload", 1, smokeStep{Do: "reload", JS: &tc.js}, "", false)
			if (err != nil) != tc.wantFailure {
				t.Fatalf("unexpected status %v: %s", err, detail)
			}
			if err != nil {
				detail = err.Error()
			}
			if !strings.Contains(detail, tc.want) {
				t.Fatalf("missing %q: %s", tc.want, detail)
			}
			if tc.name == "both" && (!strings.Contains(detail, one+": reloaded") || !strings.Contains(detail, two+": reloaded")) {
				t.Fatalf("missing per-plugin evidence: %s", detail)
			}
		})
	}
}

func TestSmokeReloadAttachedGoDiagnostic(t *testing.T) {
	d := t.TempDir()
	content := `{"name":"js-check","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"reload","js":true}]}`
	if err := os.WriteFile(filepath.Join(d, "js-check.json"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			t.Error("unverifiable reload dispatched to a nonowned session")
		}
		fixture(w, r)
	}))
	defer s.Close()
	cfg := configFile(t, target{Runtime: "movian-go", URL: s.URL, ExpectedProperties: map[string]string{"global/navigators/current/currentpage/model/type": "home"}})
	args := []string{"smoke", "run", "js-check", "--dir", d, "--config", cfg, "--target", "tv", "--allow-ui-actions", "--json"}
	var out, errs bytes.Buffer
	rc, handled := runSmokeCommand(context.Background(), args, &out, &errs)
	if !handled || rc != 1 || !strings.Contains(out.String(), "Movian Go ReloadData not sent: no owned development plugin list") {
		t.Fatalf("expected clear JS assertion failure: rc=%d %s %s", rc, &out, &errs)
	}
}
