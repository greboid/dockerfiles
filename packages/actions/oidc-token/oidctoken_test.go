package oidctoken

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
)

func TestRun(t *testing.T) {
	var gotAudience string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAudience = r.URL.Query().Get("audience")
		w.Write([]byte(`{"value":"aaa.bbb.ccc"}`))
	}))
	defer srv.Close()

	output := filepath.Join(t.TempDir(), "output")
	t.Setenv("FORGEJO_JOB", "")
	t.Setenv("GITHUB_OUTPUT", output)
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"?v=1")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "request")

	if err := Run(context.Background(), gha.ContextFromEnv(), slog.New(slog.DiscardHandler), "u:1:abc"); err != nil {
		t.Fatal(err)
	}
	if gotAudience != "u:1:abc" {
		t.Errorf("audience = %q", gotAudience)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "token") || !strings.Contains(string(data), "aaa.bbb.ccc") {
		t.Errorf("output file = %q", data)
	}
}

func TestRunErrors(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	if err := Run(context.Background(), &gha.Context{}, log, ""); err == nil || !strings.Contains(err.Error(), "audience") {
		t.Errorf("missing audience: got %v", err)
	}
	if err := Run(context.Background(), &gha.Context{}, log, "u:1:abc"); err == nil || !strings.Contains(err.Error(), "enable-openid-connect") {
		t.Errorf("missing endpoint: got %v", err)
	}
}
