package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestProbeHealth(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	status := http.StatusOK
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	t.Setenv("SERVER_PORT", strconv.Itoa(port))
	if probeHealth() != 0 {
		t.Fatal("a 200 from /healthz was a failure")
	}
	status = http.StatusServiceUnavailable
	if probeHealth() != 1 {
		t.Fatal("a 503 from /healthz was a success")
	}

	t.Setenv("SERVER_PORT", "1")
	if probeHealth() != 1 {
		t.Fatal("a closed port was a success")
	}
}

func TestLivez(t *testing.T) {
	rec := httptest.NewRecorder()
	livez(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
}
