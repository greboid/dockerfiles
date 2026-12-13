package gobuild

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
)

func TestRunPath(t *testing.T) {
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	script := "#!/bin/sh\n[ \"$1\" = version ] || echo \"$PWD $*\" >> " + calls + "\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(ws, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for dir, name := range map[string]string{".": "root", "sub": "tool"} {
		if err := os.WriteFile(filepath.Join(ws, dir, "go.mod"), []byte("module example.com/"+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := &gha.Context{Workspace: ws}
	for _, tc := range []struct {
		in          Inputs
		dir, output string
	}{
		{Inputs{}, ws, "root"},
		{Inputs{Path: "."}, ws, "root"},
		{Inputs{Path: "sub"}, ws + "/sub", "tool"},
		{Inputs{Path: "sub", Output: "bin/x"}, ws + "/sub", "bin/x"},
	} {
		os.Remove(calls)
		if err := Run(t.Context(), c, slog.New(slog.DiscardHandler), tc.in); err != nil {
			t.Fatalf("%+v: %v", tc.in, err)
		}
		got, _ := os.ReadFile(calls)
		if !strings.HasPrefix(string(got), tc.dir+" build ") || !strings.Contains(string(got), " -o "+ws+"/"+tc.output+" .") {
			t.Errorf("%+v ran %q", tc.in, got)
		}
	}
	if err := Run(t.Context(), c, slog.New(slog.DiscardHandler), Inputs{Path: "missing"}); err == nil {
		t.Error("a path without go.mod passed")
	}
}
