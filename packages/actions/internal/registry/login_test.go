package registry

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseChallenge(t *testing.T) {
	scheme, p := parseChallenge(`Bearer realm="https://auth.example/token",service="registry.example",scope="repository:a/b:pull,push"`)
	if scheme != "bearer" {
		t.Errorf("scheme %q", scheme)
	}
	want := map[string]string{"realm": "https://auth.example/token", "service": "registry.example", "scope": "repository:a/b:pull,push"}
	for k, v := range want {
		if p[k] != v {
			t.Errorf("%s = %q, want %q", k, p[k], v)
		}
	}
	scheme, p = parseChallenge(`Basic realm="Registry"`)
	if scheme != "basic" || p["realm"] != "Registry" {
		t.Errorf("basic challenge parsed as %q %v", scheme, p)
	}
}

func TestNormalizeAndKeys(t *testing.T) {
	cases := map[string]string{
		"":                           "docker.io",
		"https://ghcr.io/owner/repo": "ghcr.io",
		"host:5000/x":                "host:5000",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	if authKey("docker.io") != "https://index.docker.io/v1/" || apiHost("index.docker.io") != "registry-1.docker.io" {
		t.Error("docker hub mapping wrong")
	}
	if authKey("git.example") != "git.example" || apiHost("git.example") != "git.example" {
		t.Error("non docker hub registry should map to itself")
	}
}

func basicServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); ok && u == "user" && p == "pass" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="Registry"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
}

func TestVerifyBasic(t *testing.T) {
	srv := basicServer(t)
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "https://")

	if err := Verify(context.Background(), srv.Client(), host, "user", "pass"); err != nil {
		t.Fatalf("valid credentials: %v", err)
	}
	if err := Verify(context.Background(), srv.Client(), host, "user", "wrong"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("invalid credentials: got %v", err)
	}
}

func TestVerifyBearer(t *testing.T) {
	var srv *httptest.Server
	var gotService string
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			gotService = r.URL.Query().Get("service")
			if u, p, ok := r.BasicAuth(); !ok || u != "user" || p != "pass" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"token":"tok"}`))
		case "/v2/":
			if r.Header.Get("Authorization") == "Bearer tok" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="svc"`)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "https://")

	if err := Verify(context.Background(), srv.Client(), host, "user", "pass"); err != nil {
		t.Fatalf("valid credentials: %v", err)
	}
	if gotService != "svc" {
		t.Errorf("service param %q, want svc", gotService)
	}
	if err := Verify(context.Background(), srv.Client(), host, "user", "wrong"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("invalid credentials: got %v", err)
	}
}

func TestVerifyUnexpectedStatus(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	err := Verify(context.Background(), srv.Client(), strings.TrimPrefix(srv.URL, "https://"), "u", "p")
	if err == nil || errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected a status error, got %v", err)
	}
}

func TestStoreMerges(t *testing.T) {
	authfile := filepath.Join(t.TempDir(), "config.json")
	existing := `{"auths":{"other.example":{"auth":"eDp5"}},"credHelpers":{"x":"y"}}`
	if err := os.WriteFile(authfile, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Store(authfile, "docker.io", "user", "pass"); err != nil {
		t.Fatal(err)
	}
	if err := Store(authfile, "https://git.example/owner", "a", "b"); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(authfile)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Auths       map[string]struct{ Auth string } `json:"auths"`
		CredHelpers map[string]string                `json:"credHelpers"`
	}
	if err := json.Unmarshal(b, &config); err != nil {
		t.Fatal(err)
	}
	if config.Auths["other.example"].Auth != "eDp5" || config.CredHelpers["x"] != "y" {
		t.Errorf("existing entries not preserved: %s", b)
	}
	if config.Auths["https://index.docker.io/v1/"].Auth != "dXNlcjpwYXNz" {
		t.Errorf("docker hub entry missing or wrong: %s", b)
	}
	if config.Auths["git.example"].Auth != "YTpi" {
		t.Errorf("git.example entry missing or wrong: %s", b)
	}
}

func TestStoreCreatesFile(t *testing.T) {
	authfile := filepath.Join(t.TempDir(), "sub", "config.json")
	if err := Store(authfile, "ghcr.io", "u", "p"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(authfile)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}
