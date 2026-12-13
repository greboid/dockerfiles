package pkgreg

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
)

// registry is a fake that answers like Forgejo: 201 for a new file, 409
// for an existing one. fail maps a call number to a forced status.
type registry struct {
	files map[string]string
	calls []string
	fail  map[int]int
}

func (r *registry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.calls = append(r.calls, req.Method)
	if status := r.fail[len(r.calls)]; status != 0 {
		w.WriteHeader(status)
		return
	}
	if req.Header.Get("Authorization") != "token secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	old, exists := r.files[req.URL.Path]
	switch {
	case req.Method == http.MethodPut && exists:
		w.WriteHeader(http.StatusConflict)
	case req.Method == http.MethodPut:
		r.files[req.URL.Path] = string(body)
		w.WriteHeader(http.StatusCreated)
	case !exists:
		w.WriteHeader(http.StatusNotFound)
	case req.Method == http.MethodDelete:
		delete(r.files, req.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	default:
		io.WriteString(w, old)
	}
}

func setup(t *testing.T, r *registry) (*Client, string, string) {
	t.Helper()
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	c, err := New(context.Background(), &gha.Context{}, slog.New(slog.DiscardHandler), "secret", "")
	if err != nil {
		t.Fatal(err)
	}
	c.delay = 0
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	return c, srv.URL + "/f", path
}

func TestReplace(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		fail  map[int]int
		calls []string
	}{
		"new file is not deleted first": {map[string]string{}, nil, []string{"PUT"}},
		"existing file is replaced":     {map[string]string{"/f": "old"}, nil, []string{"PUT", "DELETE", "PUT"}},
		"server errors are retried":     {map[string]string{}, map[int]int{1: 502}, []string{"PUT", "PUT"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := &registry{files: tc.files, fail: tc.fail}
			c, url, path := setup(t, r)
			if err := c.Replace(context.Background(), url, url, path); err != nil {
				t.Fatal(err)
			}
			if r.files["/f"] != "new" || !slices.Equal(r.calls, tc.calls) {
				t.Errorf("files = %v, calls = %v", r.files, r.calls)
			}
		})
	}
}

func TestFailedUploadKeepsExisting(t *testing.T) {
	r := &registry{files: map[string]string{"/f": "old"}, fail: map[int]int{1: 500, 2: 500, 3: 500, 4: 500}}
	c, url, path := setup(t, r)
	if err := c.Replace(context.Background(), url, url, path); err == nil {
		t.Fatal("expected an error")
	}
	if r.files["/f"] != "old" || slices.Contains(r.calls, "DELETE") {
		t.Errorf("files = %v, calls = %v", r.files, r.calls)
	}
}

func TestClientErrorsAreNotRetried(t *testing.T) {
	r := &registry{files: map[string]string{}, fail: map[int]int{1: 403}}
	c, url, path := setup(t, r)
	if err := c.Upload(context.Background(), url, path); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("got %v", err)
	}
	if len(r.calls) != 1 {
		t.Errorf("calls = %v", r.calls)
	}
}

func TestVerify(t *testing.T) {
	r := &registry{files: map[string]string{"/f": "new"}}
	c, url, path := setup(t, r)
	if err := c.Verify(context.Background(), url, path); err != nil {
		t.Error(err)
	}
	r.files["/f"] = "other"
	if err := c.Verify(context.Background(), url, path); err == nil {
		t.Error("a mismatch should fail")
	}
}

func TestNewNeedsToken(t *testing.T) {
	if _, err := New(context.Background(), &gha.Context{}, slog.New(slog.DiscardHandler), "", ""); err == nil {
		t.Error("expected an error")
	}
}
