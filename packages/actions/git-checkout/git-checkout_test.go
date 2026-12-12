package gitcheckout

import (
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.mouse-lake.ts.net/packages/actions/internal/gha"
)

func TestCandidateRefs(t *testing.T) {
	sha := strings.Repeat("a", 40)

	cases := []struct {
		ref  string
		want []string
	}{
		{"refs/heads/main", []string{"refs/heads/main", sha}},
		{"refs/tags/v1.2.3", []string{"refs/tags/v1.2.3", sha}},
		{"refs/pull/7/merge", []string{"refs/pull/7/merge", "refs/pull/7/head", sha}},
		{"refs/pull/7/head", []string{"refs/pull/7/head", "refs/pull/7/merge", sha}},
		{"main", []string{"main", "refs/heads/main", "refs/tags/main", sha}},
		{"feature/x", []string{"feature/x", "refs/heads/feature/x", "refs/tags/feature/x", sha}},
	}
	for _, c := range cases {
		if got := candidateRefs(c.ref, "", sha); !reflect.DeepEqual(got, c.want) {
			t.Errorf("candidateRefs(%q) = %v want %v", c.ref, got, c.want)
		}
	}

	got := candidateRefs("refs/pull/9/merge", "pr-branch", sha)
	want := []string{"refs/pull/9/merge", "refs/pull/9/head", "refs/heads/pr-branch", sha}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("with HEAD_REF: got %v want %v", got, want)
	}

	if got := candidateRefs("", "", ""); got != nil {
		t.Errorf("empty ref and sha should give no candidates, got %v", got)
	}
}

func TestIsCommitSHA(t *testing.T) {
	if !isCommitSHA(strings.Repeat("0", 40)) {
		t.Error("40-hex should be a SHA")
	}
	if !isCommitSHA(strings.Repeat("0", 64)) {
		t.Error("64-hex (sha256 repos) should be a SHA")
	}
	for _, s := range []string{"", "abc", strings.Repeat("g", 40), strings.Repeat("0", 39)} {
		if isCommitSHA(s) {
			t.Errorf("%q should not be a SHA", s)
		}
	}
}

func TestSanitizeRef(t *testing.T) {
	if got := sanitizeRef("refs/pull/12/merge"); got != "refs_pull_12_merge" {
		t.Errorf("got %q", got)
	}
}

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{
		"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false",
	}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestRunCreatesCheckedOutTag(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "owner", "repo.git")
	gitCmd(t, root, "init", "-q", "-b", "main", src)
	gitCmd(t, src, "commit", "-q", "--allow-empty", "-m", "one")
	gitCmd(t, src, "tag", "v0.9.0")
	gitCmd(t, src, "commit", "-q", "--allow-empty", "-m", "two")
	gitCmd(t, src, "tag", "v1.0.0")
	gitCmd(t, src, "tag", "-a", "-m", "annotated", "v1.0.1")
	head := gitCmd(t, src, "rev-parse", "HEAD")

	for _, tc := range []struct{ ref, depth, tags string }{
		{"refs/tags/v1.0.0", "1", "v1.0.0"},
		{"refs/tags/v1.0.1", "1", "v1.0.1"},
		{"refs/heads/main", "1", ""},
		{"refs/tags/v1.0.0", "0", "v0.9.0\nv1.0.0\nv1.0.1"},
	} {
		t.Run(tc.ref+" depth "+tc.depth, func(t *testing.T) {
			dest := t.TempDir()
			c := &gha.Context{ServerURL: "file://" + root, Repository: "owner/repo", Workspace: dest}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			if err := Run(c, log, Inputs{Ref: tc.ref, FetchDepth: tc.depth}); err != nil {
				t.Fatal(err)
			}
			if got := gitCmd(t, dest, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD = %s, want %s", got, head)
			}
			if err := os.MkdirAll(filepath.Join(dest, ".actions", "go"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dest, ".actions", "go", "file"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if got := gitCmd(t, dest, "status", "--porcelain"); got != "" {
				t.Errorf("status = %q, want clean", got)
			}
			if got := gitCmd(t, dest, "tag"); got != tc.tags {
				t.Errorf("tags = %q, want %q", got, tc.tags)
			}
		})
	}
}

func TestRunOtherRepository(t *testing.T) {
	root := t.TempDir()
	heads := map[string]string{}
	for name, branch := range map[string]string{"own": "main", "other": "trunk"} {
		src := filepath.Join(root, "owner", name+".git")
		gitCmd(t, root, "init", "-q", "-b", branch, src)
		gitCmd(t, src, "commit", "-q", "--allow-empty", "-m", name)
		heads[name] = gitCmd(t, src, "rev-parse", "HEAD")
		gitCmd(t, src, "tag", "v1.0.0")
	}

	for _, tc := range []struct{ repository, ref, want string }{
		{"", "", "own"},
		{"owner/own", "", "own"},
		{"owner/other", "", "other"},
		{"owner/other", "trunk", "other"},
		{"owner/other", "refs/tags/v1.0.0", "other"},
	} {
		t.Run(tc.repository+" "+tc.ref, func(t *testing.T) {
			dest := t.TempDir()
			c := &gha.Context{
				ServerURL: "file://" + root, Repository: "owner/own", Workspace: dest,
				Ref: "refs/heads/main", SHA: heads["own"],
			}
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			if err := Run(c, log, Inputs{Repository: tc.repository, Ref: tc.ref}); err != nil {
				t.Fatal(err)
			}
			if got := gitCmd(t, dest, "rev-parse", "HEAD"); got != heads[tc.want] {
				t.Errorf("HEAD = %s, want %s of %s", got, heads[tc.want], tc.want)
			}
		})
	}
}
