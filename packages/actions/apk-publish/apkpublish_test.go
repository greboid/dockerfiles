package apkpublish

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
)

const base = "https://git.example.com/api/packages/packages/alpine/"

func TestRepositoryFrom(t *testing.T) {
	recipe := "repositories:\n  - https://dl-cdn.alpinelinux.org/alpine/v3.25/main\n  - " + base + "v3.25/main\n"
	got, err := repositoryFrom(recipe+"  - '"+base+"v3.25/main'\n", base)
	if err != nil || got != base+"v3.25/main" {
		t.Errorf("got %q, %v", got, err)
	}
	for name, bad := range map[string]string{
		"none":         "repositories: []",
		"two releases": recipe + "  - " + base + "v3.24/main\n",
		"not a number": base + "edge/main",
	} {
		if got, err := repositoryFrom(bad, base); err == nil {
			t.Errorf("%s: got %q, want an error", name, got)
		}
	}
}

func TestPackageName(t *testing.T) {
	if got, err := packageName("fuse-overlay-storage-conf-1.0.0-r5.apk"); err != nil || got != "fuse-overlay-storage-conf" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := packageName("nope.apk"); err == nil {
		t.Error("expected an error")
	}
}

func TestOwnerOf(t *testing.T) {
	if got, err := ownerOf(base + "v3.25/main"); err != nil || got != "packages" {
		t.Errorf("got %q, %v", got, err)
	}
	for _, bad := range []string{"", "https://git.example.com", "https://git.example.com/api/packages/o/generic/a/b"} {
		if _, err := ownerOf(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestRun(t *testing.T) {
	const repoPath = "/api/packages/packages/alpine/v3.25/main"
	// The real registry names an upload from its contents; here the
	// contents are the name.
	files := map[string]string{repoPath + "/x86_64/tool-1.0-r0.apk": "old"}
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+path.Base(r.URL.Path))
		body, _ := io.ReadAll(r.Body)
		key := r.URL.Path
		if r.Method == http.MethodPut {
			key += "/x86_64/" + string(body)
		}
		_, exists := files[key]
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(key, "/api/v1/packages/packages/alpine/tool-doc/-/link/tool"):
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && strings.HasSuffix(key, "/api/v1/packages/packages/alpine/tool/-/link/tool"):
			w.WriteHeader(http.StatusBadRequest)
		case r.Method == http.MethodPut && exists:
			w.WriteHeader(http.StatusConflict)
		case r.Method == http.MethodPut:
			files[key] = string(body)
			w.WriteHeader(http.StatusCreated)
		case !exists:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodDelete:
			delete(files, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			io.WriteString(w, files[key])
		}
	}))
	defer srv.Close()

	ws := t.TempDir()
	dist := filepath.Join(ws, "dist", "x86_64")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"tool-1.0-r0.apk", "tool-doc-1.0-r0.apk"} {
		if err := os.WriteFile(filepath.Join(dist, n), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "melange.yaml"), []byte("- "+srv.URL+repoPath+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &gha.Context{Workspace: ws, ServerURL: srv.URL, APIURL: srv.URL + "/api/v1", Repository: "packages/tool"}
	log := slog.New(slog.DiscardHandler)

	if err := Run(context.Background(), c, log, Inputs{Publish: "false"}); err != nil || len(calls) != 0 {
		t.Fatalf("resolving only: %v, calls %v", err, calls)
	}
	if err := Run(context.Background(), c, log, Inputs{Token: "x"}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"PUT main", "DELETE tool-1.0-r0.apk", "PUT main", "PUT main",
		"POST tool", "POST tool",
		"GET tool-1.0-r0.apk", "GET tool-doc-1.0-r0.apk",
	}
	if !slices.Equal(calls, want) {
		t.Errorf("calls = %v\nwant    %v", calls, want)
	}

	if err := Run(context.Background(), c, log, Inputs{Token: "x", Files: "missing/*.apk"}); err == nil {
		t.Error("no matching files should fail")
	}
}
