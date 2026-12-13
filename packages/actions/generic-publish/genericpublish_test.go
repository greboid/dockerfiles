package genericpublish

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
)

func workspace(t *testing.T) string {
	t.Helper()
	ws := t.TempDir()
	for name, content := range map[string]string{"a.iso": "iso", "a.iso.sha256": "sum"} {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

func TestRun(t *testing.T) {
	const files = "a-{version}.iso=a.iso a-{version}.iso.sha256=a.iso.sha256"
	for name, tc := range map[string]struct {
		mode    string
		files   string
		before  map[string]string
		after   map[string]string
		version string // empty when the run must fail
	}{
		"new version": {"", files, nil,
			map[string]string{"1/a-1.iso": "iso", "1/a-1.iso.sha256": "sum"}, "1"},
		"identical files are kept": {"error", files,
			map[string]string{"1/a-1.iso": "iso"},
			map[string]string{"1/a-1.iso": "iso", "1/a-1.iso.sha256": "sum"}, "1"},
		"different file is an error": {"error", files,
			map[string]string{"1/a-1.iso": "old"},
			map[string]string{"1/a-1.iso": "old"}, ""},
		"replace": {"replace", "a.iso",
			map[string]string{"1/a.iso": "old", "1/other": "kept"},
			map[string]string{"1/a.iso": "iso", "1/other": "kept"}, "1"},
		"revision": {"revision", files,
			map[string]string{"1/a-1.iso": "old", "1-r2/a-1-r2.iso": "old"},
			map[string]string{"1/a-1.iso": "old", "1-r2/a-1-r2.iso": "old", "1-r3/a-1-r3.iso": "iso", "1-r3/a-1-r3.iso.sha256": "sum"}, "1-r3"},
	} {
		t.Run(name, func(t *testing.T) {
			stored := map[string]string{}
			maps.Copy(stored, tc.before)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				key, ok := strings.CutPrefix(r.URL.Path, "/api/packages/org/generic/pkg/")
				_, exists := stored[key]
				body, _ := io.ReadAll(r.Body)
				switch {
				case !ok:
					t.Errorf("unexpected path %s", r.URL.Path)
				case r.Method == http.MethodPut && exists:
					w.WriteHeader(http.StatusConflict)
				case r.Method == http.MethodPut:
					stored[key] = string(body)
					w.WriteHeader(http.StatusCreated)
				case !exists:
					w.WriteHeader(http.StatusNotFound)
				case r.Method == http.MethodDelete:
					delete(stored, key)
					w.WriteHeader(http.StatusNoContent)
				default:
					io.WriteString(w, stored[key])
				}
			}))
			defer srv.Close()

			output := filepath.Join(t.TempDir(), "output")
			t.Setenv("FORGEJO_JOB", "")
			t.Setenv("GITHUB_OUTPUT", output)
			t.Setenv("GITHUB_WORKSPACE", workspace(t))
			t.Setenv("GITHUB_SERVER_URL", srv.URL)
			t.Setenv("GITHUB_REPOSITORY", "org/repo")
			err := Run(context.Background(), gha.ContextFromEnv(), slog.New(slog.DiscardHandler),
				Inputs{Package: "pkg", Version: "1", Files: tc.files, OnConflict: tc.mode, Token: "x"})
			if (err == nil) != (tc.version != "") {
				t.Fatalf("err = %v", err)
			}
			if !maps.Equal(stored, tc.after) {
				t.Errorf("stored = %v\nwant     %v", stored, tc.after)
			}
			if tc.version != "" {
				if out, _ := os.ReadFile(output); string(out) != "version="+tc.version+"\n" {
					t.Errorf("output = %q", out)
				}
			}
		})
	}
}

func TestParseFiles(t *testing.T) {
	c := &gha.Context{Workspace: workspace(t)}
	got, err := parseFiles(c, "a.iso* ")
	if err != nil || len(got) != 2 || got[0].name != "a.iso" {
		t.Errorf("got %v, %v", got, err)
	}
	for _, in := range []string{"", "missing", "x=a.iso*", "=a.iso", "x=", "d/x=a.iso", "a.iso a.iso"} {
		if _, err := parseFiles(c, in); err == nil {
			t.Errorf("%q should fail", in)
		}
	}
}

func TestInputErrors(t *testing.T) {
	for _, in := range []Inputs{{}, {Package: "p"}, {Package: "p", Version: "1", OnConflict: "nope"}} {
		if err := Run(context.Background(), &gha.Context{}, slog.New(slog.DiscardHandler), in); err == nil {
			t.Errorf("%+v should fail", in)
		}
	}
}
