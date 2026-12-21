package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixture = `contents:
  repositories:
    - https://dl-cdn.alpinelinux.org/alpine/v3.24/main
    - https://git.mouse-lake.ts.net/api/packages/packages/alpine/v3.24/main
  packages:
    - os-release=3.24.2-r0
    - sqlite=3.51.1-r2
`

var now = time.Date(2026, 1, 5, 23, 0, 0, 0, time.UTC)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "apko.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

var workflow = map[string]string{
	"GITHUB_SERVER_URL": "https://git.mouse-lake.ts.net",
	"GITHUB_REPOSITORY": "containers/sqlite",
	"ORG_KEY":           "/etc/apk/keys/packages@abc.rsa.pub",
}

func TestRun(t *testing.T) {
	cfg := writeConfig(t, fixture)
	withGH := map[string]string{"GH_USERNAME": "u", "GH_TOKEN": "t"}
	maps.Copy(withGH, workflow)
	tests := []struct {
		name string
		args []string
		env  map[string]string
		want string
		warn string
	}{
		{
			name: "date tags",
			args: nil,
			env:  workflow,
			want: "apko publish -k /etc/apk/keys/packages@abc.rsa.pub CFG git.mouse-lake.ts.net/containers/sqlite:2026.1.5-alpine3.24 git.mouse-lake.ts.net/containers/sqlite:latest",
		},
		{
			name: "version from pin",
			args: []string{"-version-from", "sqlite"},
			env:  workflow,
			want: "apko publish -k /etc/apk/keys/packages@abc.rsa.pub CFG git.mouse-lake.ts.net/containers/sqlite:3.51.1-alpine3.24 git.mouse-lake.ts.net/containers/sqlite:latest",
		},
		{
			name: "mirror with credentials",
			args: []string{"-mirror", "ghcr.io/greboid/dockerfiles/"},
			env:  withGH,
			want: "apko publish -k /etc/apk/keys/packages@abc.rsa.pub CFG git.mouse-lake.ts.net/containers/sqlite:2026.1.5-alpine3.24 git.mouse-lake.ts.net/containers/sqlite:latest ghcr.io/greboid/dockerfiles/sqlite:2026.1.5-alpine3.24 ghcr.io/greboid/dockerfiles/sqlite:latest",
		},
		{
			name: "mirror without credentials",
			args: []string{"-mirror", "ghcr.io/greboid/dockerfiles"},
			env:  workflow,
			want: "apko publish -k /etc/apk/keys/packages@abc.rsa.pub CFG git.mouse-lake.ts.net/containers/sqlite:2026.1.5-alpine3.24 git.mouse-lake.ts.net/containers/sqlite:latest",
			warn: "skipping ghcr.io/greboid/dockerfiles mirror",
		},
		{
			name: "build",
			args: []string{"-build"},
			env:  workflow,
			want: "apko build --arch host -k /etc/apk/keys/packages@abc.rsa.pub CFG sqlite:pr image.tar",
		},
		{
			name: "tags",
			args: []string{"-tag", "dev", "-tag", "dev-1", "-mirror", "ghcr.io/greboid/dockerfiles"},
			env:  withGH,
			want: "apko publish -k /etc/apk/keys/packages@abc.rsa.pub CFG git.mouse-lake.ts.net/containers/sqlite:dev git.mouse-lake.ts.net/containers/sqlite:dev-1 ghcr.io/greboid/dockerfiles/sqlite:dev ghcr.io/greboid/dockerfiles/sqlite:dev-1",
		},
		{
			name: "repository append",
			args: []string{"-repository-append", "https://x/alpine/v3.24/dev", "-repository-append", "https://y/main"},
			env:  workflow,
			want: "apko publish -k /etc/apk/keys/packages@abc.rsa.pub -r https://x/alpine/v3.24/dev -r https://y/main CFG git.mouse-lake.ts.net/containers/sqlite:2026.1.5-alpine3.24 git.mouse-lake.ts.net/containers/sqlite:latest",
		},
		{
			name: "build with repository append",
			args: []string{"-build", "-repository-append", "https://x/alpine/v3.24/dev"},
			env:  workflow,
			want: "apko build --arch host -k /etc/apk/keys/packages@abc.rsa.pub -r https://x/alpine/v3.24/dev CFG sqlite:pr image.tar",
		},
		{
			name: "no key",
			args: []string{"-image", "example.com/a/b"},
			env:  map[string]string{},
			want: "apko publish CFG example.com/a/b:2026.1.5-alpine3.24 example.com/a/b:latest",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"-n", "-config", cfg}, tt.args...)
			if code := run(args, env(tt.env), now, &stdout, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			want := strings.ReplaceAll(tt.want, "CFG", cfg) + "\n"
			if stdout.String() != want {
				t.Errorf("got  %q\nwant %q", stdout.String(), want)
			}
			if tt.warn != "" && !strings.Contains(stderr.String(), tt.warn) {
				t.Errorf("stderr %q does not contain %q", stderr.String(), tt.warn)
			}
		})
	}
}

func TestRunErrors(t *testing.T) {
	tests := []struct {
		name   string
		config string
		args   []string
		env    map[string]string
		want   string
	}{
		{"no workflow env", fixture, nil, map[string]string{}, "pass -image"},
		{"missing pin", fixture, []string{"-version-from", "redis"}, workflow, "no redis=<version> pin"},
		{"no release", "contents:\n  repositories: [https://example.com/repo]\n", nil, workflow, "no Alpine release"},
		{"mixed releases", "contents:\n  repositories:\n    - https://x/alpine/v3.23/main\n    - https://x/alpine/v3.24/main\n", nil, workflow, "mix Alpine releases"},
		{"positional argument", fixture, []string{"extra"}, workflow, "usage:"},
		{"tag with build", fixture, []string{"-build", "-tag", "dev"}, workflow, "-tag cannot be used with -build"},
		{"empty tag", fixture, []string{"-tag", ""}, workflow, "empty value"},
		{"override unknown package", fixture, []string{"-override", "redis=1-r0"}, workflow, "no redis in contents.packages"},
		{"override without version", fixture, []string{"-override", "sqlite"}, workflow, "not <package>=<version>"},
		{"override without packages", "contents:\n  repositories: [https://x/alpine/v3.24/main]\n", []string{"-override", "a=1"}, workflow, "no contents.packages"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"-n", "-config", writeConfig(t, tt.config)}, tt.args...)
			if code := run(args, env(tt.env), now, &stdout, &stderr); code == 0 {
				t.Fatalf("exit 0, stdout %q", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr %q does not contain %q", stderr.String(), tt.want)
			}
		})
	}
}

func TestOverride(t *testing.T) {
	cfg := writeConfig(t, `# comment kept
contents:
  repositories:
    - https://git.mouse-lake.ts.net/api/packages/packages/alpine/v3.24/main
  packages:
    - os-release=3.24.2-r0
    - sqlite=3.51.1-r2@packages
    - sqlite-doc
entrypoint:
  command: /usr/bin/sqlite3
`)
	var stdout, stderr bytes.Buffer
	args := []string{"-n", "-config", cfg, "-version-from", "sqlite", "-override", "sqlite=3.51.1_git4-r0", "-override", "sqlite-doc=1-r0",
		"-repository-append", "https://git.mouse-lake.ts.net/api/packages/packages/alpine/v3.24/dev"}
	if code := run(args, env(workflow), now, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	written := filepath.Join(filepath.Dir(cfg), ".apko-publish.yaml")
	want := "apko publish -k /etc/apk/keys/packages@abc.rsa.pub -r https://git.mouse-lake.ts.net/api/packages/packages/alpine/v3.24/dev " + written +
		" git.mouse-lake.ts.net/containers/sqlite:3.51.1_git4-alpine3.24 git.mouse-lake.ts.net/containers/sqlite:latest\n"
	if stdout.String() != want {
		t.Errorf("got  %q\nwant %q", stdout.String(), want)
	}
	data, err := os.ReadFile(written)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"# comment kept", "- os-release=3.24.2-r0", "- sqlite=3.51.1_git4-r0\n", "- sqlite-doc=1-r0", "command: /usr/bin/sqlite3"} {
		if !strings.Contains(string(data), s) {
			t.Errorf("override file lacks %q:\n%s", s, data)
		}
	}
	if strings.Contains(string(data), "@packages") {
		t.Errorf("override kept the old tag:\n%s", data)
	}
	if orig, _ := os.ReadFile(cfg); strings.Contains(string(orig), "git4") {
		t.Error("the original config was changed")
	}
}
