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

func TestSmokeCLIAttached(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(fixture))
	defer s.Close()
	d := t.TempDir()
	b := `{"name":"test","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"assert_prop","path":"global/navigators/current/currentpage/model/type","one_of":["home",null]},{"do":"sleep","seconds":0}]}`
	if err := os.WriteFile(filepath.Join(d, "test.json"), []byte(b), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := configFile(t, target{Runtime: "movian-go", URL: s.URL, ExpectedProperties: map[string]string{"global/navigators/current/currentpage/model/type": "home"}})
	for _, args := range [][]string{{"smoke", "list", "--dir", d, "--json"}, {"smoke", "run", "test", "--dir", d, "--config", cfg, "--target", "tv", "--json"}} {
		var stdout, stderr bytes.Buffer
		code, ok := runSmokeCommand(context.Background(), args, &stdout, &stderr)
		if code != 0 || !ok || !strings.Contains(stdout.String(), `"name":"test"`) {
			t.Fatalf("%d %t %s %s", code, ok, stdout.String(), stderr.String())
		}
	}
}

func TestSmokeAbsentPropDoesNotReadMissingLeaf(t *testing.T) {
	const parent = "global/navigators/current/currentpage/model/nodes"
	const leaf = parent + "/definitely-missing-issue152"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/prop/"+leaf {
			t.Error("GET would create a missing leaf")
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintln(w, "definitely-missing-issue152 (ref:1 xref:0) is a (void)")
			return
		}
		if r.URL.Path != "/api/prop/"+parent {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintln(w, "nodes (ref:1 xref:0) is a directory\n  *0")
	}))
	defer s.Close()
	c := newClient()
	defer c.CloseIdleConnections()
	r := smokeRunner{c: c, t: target{URL: s.URL}}
	want := true
	if _, err := r.step(context.Background(), "preview-demo", 4, smokeStep{Do: "assert_prop", Path: leaf, Absent: &want}, "", false); err != nil {
		t.Fatal(err)
	}
}

func TestSmokeSuiteBaselineBeforePreviews(t *testing.T) {
	defs := []smokeDef{{Name: "health"}, {Name: "open-home"}, {Name: "preview-demo"}, {Name: "preview-pilot"}, {Name: "reload-clean"}, {Name: "keyboard-mode"}, {Name: "js-reload"}}
	smokeOrderSuite(defs)
	want := []string{"health", "open-home", "keyboard-mode", "reload-clean", "preview-demo", "preview-pilot", "js-reload"}
	for i := range defs {
		if defs[i].Name != want[i] {
			t.Fatalf("baseline must precede previews: index %d = %s, want %s", i, defs[i].Name, want[i])
		}
	}
}

func TestSmokeMissingPropMayMatchNull(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	c := newClient()
	defer c.CloseIdleConnections()
	r := smokeRunner{c: c, t: target{URL: s.URL}}
	step := smokeStep{Do: "assert_prop", Path: "global/userinterfaces/ui/keyboard", OneOf: []any{float64(0), nil}}
	if _, err := r.step(context.Background(), "keyboard-mode", 1, step, "", false); err != nil {
		t.Fatal(err)
	}
}
