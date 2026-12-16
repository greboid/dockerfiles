package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProbeHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
		case "/redirect":
			http.Redirect(w, r, "http://unreachable.invalid/", http.StatusFound)
		case "/slow":
			time.Sleep(200 * time.Millisecond)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	tests := []struct {
		path    string
		timeout time.Duration
		ok      bool
	}{
		{"/ok", time.Second, true},
		{"/redirect", time.Second, true},
		{"/bad", time.Second, false},
		{"/slow", 50 * time.Millisecond, false},
	}
	for _, tt := range tests {
		err := probe(srv.URL+tt.path, tt.timeout, false)
		if (err == nil) != tt.ok {
			t.Errorf("%s: got %v, want ok=%v", tt.path, err, tt.ok)
		}
	}
}

func TestProbeHTTPS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	if err := probe(srv.URL, time.Second, false); err == nil {
		t.Error("untrusted certificate accepted without -insecure")
	}
	if err := probe(srv.URL, time.Second, true); err != nil {
		t.Errorf("with -insecure: %v", err)
	}
}

func TestProbeTCP(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := probe("tcp://"+addr, time.Second, false); err != nil {
		t.Errorf("open port: %v", err)
	}
	_ = l.Close()
	if err := probe("tcp://"+addr, time.Second, false); err == nil {
		t.Error("closed port reported healthy")
	}
}

func TestProbeInvalid(t *testing.T) {
	for _, target := range []string{"udp://127.0.0.1:53", "tcp://127.0.0.1", "127.0.0.1:80"} {
		if err := probe(target, time.Second, false); err == nil {
			t.Errorf("%s: no error", target)
		}
	}
	if err := probe("ftp://x", time.Second, false); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Errorf("ftp: got %v", err)
	}
}
