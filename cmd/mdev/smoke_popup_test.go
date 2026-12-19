package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestSmokePopupLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name     string
		wantOpen int32
		wantPost int32
		wantOK   bool
	}{
		{"parked", 1, 1, true},
		{"preexisting", 0, 0, false},
		{"unreadable", 0, 0, false},
		{"finished", 1, 0, false},
		{"ambiguous", 1, 0, false},
		{"no-trace", 1, 0, false},
		{"no-popup", 1, 0, false},
		{"post-refused", 1, 1, false},
		{"not-drained", 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "runtime.log")
			if err := os.WriteFile(log, []byte("old unrelated log\n"), 0600); err != nil {
				t.Fatal(err)
			}
			var opened, posted, n atomic.Int32
			if tc.name == "preexisting" {
				n.Store(1)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				switch req.URL.Path {
				case "/api/open":
					opened.Add(1)
					if tc.name != "no-trace" {
						f, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0600)
						if err != nil {
							t.Error(err)
							w.WriteHeader(http.StatusInternalServerError)
							return
						}
						_, err = fmt.Fprintln(f, "navigator [DEBUG]: Opening popuptest:blocking")
						f.Close()
						if err != nil {
							t.Error(err)
						}
					}
					if tc.name != "no-popup" {
						n.Store(1)
					}
					if tc.name == "ambiguous" {
						n.Store(2)
					}
					w.WriteHeader(http.StatusFound)
				case "/api/prop/" + currentPagePath + "url":
					fixtureValue(w, "url", "popuptest:blocking")
				case "/api/prop/" + currentPagePath + "model/type":
					fixtureValue(w, "type", "(void)")
				case "/api/prop/" + currentPagePath + "model/loading":
					loading := "(void)"
					if tc.name == "finished" {
						loading = "0"
					}
					fixtureValue(w, "loading", loading)
				case "/api/prop/" + smokePopupPath:
					if tc.name == "unreadable" {
						fmt.Fprintln(w, "bad body")
					} else if count := n.Load(); count == 0 {
						w.WriteHeader(http.StatusNotFound)
					} else {
						fixtureValue(w, "popups", "directory")
						for i := int32(0); i < count; i++ {
							fmt.Fprintln(w, "  <unnamed>")
						}
					}
				case "/api/prop/" + smokePopupPath + "/*0/eventSink":
					posted.Add(1)
					if req.Method != http.MethodPost || req.FormValue("action") != "Cancel" {
						t.Errorf("unexpected teardown %s action=%q", req.Method, req.FormValue("action"))
					}
					if tc.name == "post-refused" {
						w.WriteHeader(http.StatusForbidden)
					} else if tc.name != "not-drained" {
						n.Store(0)
					}
				default:
					t.Errorf("unexpected request: %s", req.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			c := newClient()
			defer c.CloseIdleConnections()
			r := smokeRunner{c: c, t: target{URL: server.URL}, logPath: log}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			if tc.wantOK {
				// Keep waits that must succeed tolerant of loaded CI workers.
				cancel()
				ctx, cancel = context.WithTimeout(context.Background(), 4*time.Second)
			}
			defer cancel()
			detail, err := r.step(ctx, "popup", 1, smokeStep{Do: "open", URL: "popuptest:blocking", ExpectPopup: true}, "", false)
			if (err == nil) != tc.wantOK || opened.Load() != tc.wantOpen || posted.Load() != tc.wantPost {
				t.Fatalf("success=%v open=%d post=%d, want %v/%d/%d: %s %v", err == nil, opened.Load(), posted.Load(), tc.wantOK, tc.wantOpen, tc.wantPost, detail, err)
			}
		})
	}
}
