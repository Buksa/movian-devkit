package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeSchemeOnlyRoute(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case navURLPath:
			fixtureValue(w, "url", "settings:")
		case systemPath:
			fixtureValue(w, "systemname", "fixture")
		default:
			fixture(w, r)
		}
	}))
	defer s.Close()
	conf := configFile(t, target{Runtime: "movian6", URL: s.URL, ExpectedSystemName: "fixture"})
	result, _ := cli(t, 0, "probe", "--config", conf, "--target", "tv")
	if !strings.Contains(result, `"navigation_scheme":"settings"`) {
		t.Fatal(result)
	}
	cli(t, 0, "prop", "--config", conf, "--target", "tv", "global/app/systemname")
	for _, invalid := range []string{"settings", ":", "0:", "with space:"} {
		if looksLikeNavigationURL(invalid) {
			t.Fatalf("accepted %q", invalid)
		}
	}
}
