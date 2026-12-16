package apkpublish

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"maps"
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

func TestStale(t *testing.T) {
	versions := []string{"1.0_git3-r0", "1.0_git10-r0", "1.0_git9-r0", "1.0_git2-r0", "1.0_git9-r0"}
	cases := []struct {
		published string
		keep      int
		want      []string
	}{
		{"1.0_git11-r0", 2, []string{"1.0_git9-r0", "1.0_git3-r0", "1.0_git2-r0"}},
		{"1.0_git11-r0", 1, []string{"1.0_git10-r0", "1.0_git9-r0", "1.0_git3-r0", "1.0_git2-r0"}},
		// The published version stays even when older ones are newer.
		{"1.0_git3-r0", 2, []string{"1.0_git9-r0", "1.0_git2-r0"}},
		{"1.0_git11-r0", 5, nil},
		{"1.0_git11-r0", 6, nil},
	}
	for _, c := range cases {
		if got := stale(versions, c.published, c.keep); !slices.Equal(got, c.want) {
			t.Errorf("stale(%s, %d) = %v, want %v", c.published, c.keep, got, c.want)
		}
	}
}

func TestParseKeep(t *testing.T) {
	for in, want := range map[string]int{"": 0, "0": 0, " 2 ": 2} {
		if got, err := parseKeep(in); err != nil || got != want {
			t.Errorf("parseKeep(%q) = %d, %v", in, got, err)
		}
	}
	for _, bad := range []string{"-1", "two", "1.5"} {
		if _, err := parseKeep(bad); err == nil {
			t.Errorf("parseKeep(%q) should fail", bad)
		}
	}
}

// indexOf builds an APKINDEX.tar.gz listing the apk files in names.
func indexOf(t *testing.T, names []string) []byte {
	t.Helper()
	var index strings.Builder
	for _, n := range names {
		pkg, err := packageName(n)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&index, "P:%s\nV:%s\n\n", pkg, strings.TrimSuffix(strings.TrimPrefix(n, pkg+"-"), ".apk"))
	}
	var out bytes.Buffer
	gw := gzip.NewWriter(&out)
	tw := tar.NewWriter(gw)
	body := index.String()
	if err := tw.WriteHeader(&tar.Header{Name: "APKINDEX", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	io.WriteString(tw, body)
	tw.Close()
	gw.Close()
	return out.Bytes()
}

func TestRunPrune(t *testing.T) {
	const repoPath = "/api/packages/packages/alpine/v3.25/dev"
	files := map[string]bool{}
	for _, n := range []string{"tool-1.0_git1-r0.apk", "tool-1.0_git2-r0.apk", "tool-1.0_git3-r0.apk", "other-9-r0.apk"} {
		files[n] = true
	}
	var deleted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Base(r.URL.Path)
		switch {
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			files[string(body)] = true
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && name == "APKINDEX.tar.gz":
			w.Write(indexOf(t, slices.Sorted(maps.Keys(files))))
		case r.Method == http.MethodGet:
			io.WriteString(w, name)
		case r.Method == http.MethodDelete:
			deleted = append(deleted, name)
			delete(files, name)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ws := t.TempDir()
	dist := filepath.Join(ws, "dist", "x86_64")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "tool-1.0_git4-r0.apk"), []byte("tool-1.0_git4-r0.apk"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &gha.Context{Workspace: ws, ServerURL: srv.URL}
	in := Inputs{Token: "x", Repository: srv.URL + repoPath, Link: "false", Keep: "2"}
	if err := Run(context.Background(), c, slog.New(slog.DiscardHandler), in); err != nil {
		t.Fatal(err)
	}
	if want := []string{"tool-1.0_git2-r0.apk", "tool-1.0_git1-r0.apk"}; !slices.Equal(deleted, want) {
		t.Errorf("deleted %v, want %v", deleted, want)
	}
	if want := []string{"other-9-r0.apk", "tool-1.0_git3-r0.apk", "tool-1.0_git4-r0.apk"}; !slices.Equal(slices.Sorted(maps.Keys(files)), want) {
		t.Errorf("left %v, want %v", slices.Sorted(maps.Keys(files)), want)
	}

	if err := Run(context.Background(), c, slog.New(slog.DiscardHandler), Inputs{Token: "x", Repository: srv.URL + repoPath, Keep: "x"}); err == nil {
		t.Error("a bad keep should fail")
	}
}
