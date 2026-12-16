package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const recipe = `# kept
package:
  name: foo
  version: 1.2.3
  epoch: 4
pipeline:
  - uses: git-checkout
    with:
      expected-commit: aaaa
      repository: https://github.com/greboid/foo
      tag: v${{package.version}}
  - uses: go/build
    with:
      packages: ./
`

func TestOverridesRecipe(t *testing.T) {
	f := setup(t)
	write(t, "melange.yaml", recipe)
	args := []string{"-n", "-version", "1.2.3_git5", "-git-repository", "https://git.example.com/greboid/foo",
		"-git-branch", "master", "-git-commit", "bbbb"}
	if code := f.app.run(t.Context(), args); code != 0 {
		t.Fatalf("exit %d: %s", code, &f.stderr)
	}
	build, test, _ := strings.Cut(f.stdout.String(), "\n")
	if !strings.HasPrefix(build, "melange build "+overrideFile+" ") || !strings.HasPrefix(test, "melange test "+overrideFile+" ") {
		t.Errorf("the override file is not built:\n%s", f.stdout.String())
	}
	data, err := os.ReadFile(overrideFile)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{"# kept", "version: 1.2.3_git5\n", "epoch: 0\n", "expected-commit: bbbb\n",
		"repository: https://git.example.com/greboid/foo\n", "branch: master\n", "packages: ./\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("override lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "tag:") {
		t.Errorf("the tag was kept:\n%s", got)
	}
	if orig, _ := os.ReadFile("melange.yaml"); string(orig) != recipe {
		t.Error("the recipe was changed")
	}
}

func TestOverridesInAnotherDirectory(t *testing.T) {
	f := setup(t)
	write(t, "src/bar/melange.yaml", recipe)
	if code := f.app.run(t.Context(), []string{"-n", "-config", "src/bar/melange.yaml", "-version", "2"}); code != 0 {
		t.Fatalf("exit %d: %s", code, &f.stderr)
	}
	written := filepath.Join("src/bar", overrideFile)
	if !strings.Contains(f.stdout.String(), "build "+written+" ") || !strings.Contains(f.stdout.String(), "--source-dir src/bar ") {
		t.Errorf("got:\n%s", f.stdout.String())
	}
	data, _ := os.ReadFile(written)
	if !strings.Contains(string(data), "version: \"2\"") && !strings.Contains(string(data), "version: '2'") {
		t.Errorf("a numeric-looking version must stay a string:\n%s", data)
	}
	if !strings.Contains(string(data), "tag: v${{package.version}}") {
		t.Errorf("checkout changed without -git options:\n%s", data)
	}
}

func TestApplyOverrides(t *testing.T) {
	two := `package: {name: foo, version: "1"}
pipeline:
  - uses: git-checkout
    with: {repository: https://a, tag: "v${{package.version}}"}
  - uses: git-checkout
    with: {repository: https://b, tag: v1.0.0, destination: b}
`
	out, err := applyOverrides([]byte(two), overrides{commit: "cccc"})
	if err != nil {
		t.Fatal(err)
	}
	first, second, _ := strings.Cut(string(out), "https://b")
	if !strings.Contains(first, "expected-commit: cccc}") || strings.Contains(second, "cccc") {
		t.Errorf("the templated checkout was not chosen:\n%s", out)
	}

	for name, tc := range map[string]struct {
		recipe string
		ov     overrides
		want   string
	}{
		"no checkout":   {"package: {name: foo}\npipeline:\n  - runs: x\n", overrides{branch: "m"}, "no git-checkout step"},
		"no pipeline":   {"package: {name: foo}\n", overrides{branch: "m"}, "no pipeline"},
		"no package":    {"pipeline: []\n", overrides{version: "1"}, "no package section"},
		"two untagged":  {"pipeline:\n  - uses: git-checkout\n    with: {tag: a}\n  - uses: git-checkout\n    with: {tag: b}\n", overrides{commit: "c"}, "2 git-checkout steps"},
		"no with block": {"pipeline:\n  - uses: git-checkout\n", overrides{commit: "c"}, "no with: block"},
	} {
		if _, err := applyOverrides([]byte(tc.recipe), tc.ov); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

func TestOverrideErrors(t *testing.T) {
	f := setup(t)
	write(t, "melange.yaml", "package: {name: foo}\npipeline:\n  - runs: x\n")
	if code := f.app.run(t.Context(), []string{"-git-branch", "master"}); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(f.stderr.String(), "no git-checkout step") {
		t.Errorf("stderr: %s", &f.stderr)
	}
	if calls(t) != "" {
		t.Error("melange ran")
	}
}
