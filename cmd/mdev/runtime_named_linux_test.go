package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"testing"
)

func TestNamedSessionOwnedHTTPPortFallback(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(fixture))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	port, _ := strconv.Atoi(u.Port())
	if got := runtimeOwnedHTTPPort(context.Background(), os.Getpid()); got != port {
		t.Fatalf("owned ephemeral listener: got %d want %d", got, port)
	}
}
