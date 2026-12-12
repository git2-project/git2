package main

import (
	"net"
	"net/http"
	"strconv"
	"testing"
)

func TestProbeHealth(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	t.Setenv("SERVER_PORT", strconv.Itoa(port))
	if probeHealth() != 0 {
		t.Fatal("a 200 from /healthz was a failure")
	}

	t.Setenv("SERVER_PORT", "1")
	if probeHealth() != 1 {
		t.Fatal("a closed port was a success")
	}
}
