package gosetup

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
)

func TestInstallDir(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	t.Setenv("GOENV", "off")
	for _, tt := range []struct{ name, gobin, gopath, home, want string }{
		{"default", "", "", "/home/x", "/home/x/go/bin"},
		{"gopath", "", "/a:/b", "/home/x", "/a/bin"},
		{"gobin", "/c", "/a", "/home/x", "/c"},
		{"no home", "", "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GOBIN", tt.gobin)
			t.Setenv("GOPATH", tt.gopath)
			t.Setenv("HOME", tt.home)
			if got := installDir(goBin, runtime.GOROOT()); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestExportPrefersToolchainOverInstallDir(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go on PATH")
	}
	pathFile := filepath.Join(t.TempDir(), "path")
	t.Setenv("FORGEJO_JOB", "")
	t.Setenv("GITHUB_PATH", pathFile)
	t.Setenv("GITHUB_ENV", "")
	t.Setenv("GITHUB_OUTPUT", "")
	t.Setenv("GOBIN", "/installed")
	binDir := filepath.Dir(goBin)
	if err := export(gha.ContextFromEnv(), binDir, runtime.GOROOT(), "1.2.3", gha.ConfigureLogging("test", false)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(pathFile)
	if err != nil {
		t.Fatal(err)
	}
	// The runner puts later lines first on PATH.
	if want := "/installed\n" + binDir + "\n"; string(got) != want {
		t.Errorf("got %q, want %q", strings.TrimSpace(string(got)), want)
	}
}
