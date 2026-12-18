package main

import (
	"bytes"
	"context"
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
