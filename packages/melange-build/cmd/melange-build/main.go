// Command melange-build builds and tests a melange recipe the way the
// packages organisation's workflows do, and reports what the build cost.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const usage = `usage: melange-build [options]

Builds the packages described by melange.yaml into dist, then runs the
recipe's tests against them. Packages are signed with $APK_SIGNING_KEY; when
it is not set, keys/packages.rsa is used, and generated if it is missing.

-version and the -git-* options build a changed copy of the recipe, written
to .melange-build.yaml next to it, for example to build a branch head:

  melange-build -version 1.2.3_git4 -git-branch master -git-commit <sha>

Options:
`

const (
	keyFile  = "keys/packages.rsa"
	lintFile = "lint.args"

	// testsFailed is the exit status when the build passed and its tests did
	// not, so callers can retry only builds.
	testsFailed = 10
)

type options struct {
	config     string
	outDir     string
	arch       string
	namespace  string
	orgKey     string
	metricsURL string
	gitRepoURL string
	repos      []string
	dryRun     bool
	overrides  overrides
}

type app struct {
	getenv func(string) string
	cgroup string
	// retryDelay is the wait before the first metrics retry; it doubles after.
	retryDelay     time.Duration
	stdout, stderr io.Writer
}

func main() {
	a := app{
		getenv:     os.Getenv,
		cgroup:     "/sys/fs/cgroup",
		retryDelay: time.Second,
		stdout:     os.Stdout,
		stderr:     os.Stderr,
	}
	os.Exit(a.run(context.Background(), os.Args[1:]))
}

func (a app) run(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("melange-build", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fs.Usage = func() {
		fmt.Fprint(a.stderr, usage)
		fs.PrintDefaults()
	}
	var o options
	fs.StringVar(&o.config, "config", "melange.yaml", "melange recipe")
	fs.StringVar(&o.outDir, "out-dir", "dist", "directory the packages are written to")
	fs.StringVar(&o.arch, "arch", hostArch(runtime.GOARCH), "architecture to build for")
	fs.StringVar(&o.namespace, "namespace", "packages", "namespace recorded in the packages' SBOMs")
	fs.StringVar(&o.orgKey, "key", a.getenv("ORG_KEY"), "extra keyring file passed to melange (default $ORG_KEY)")
	fs.StringVar(&o.metricsURL, "metrics-url", "", "VictoriaMetrics server to send the build's time and memory use to")
	fs.StringVar(&o.gitRepoURL, "git-repo-url", a.repoURL(), "repository recorded in the packages' SBOMs (default $GITHUB_SERVER_URL/$GITHUB_REPOSITORY)")
	fs.Func("repository-append", "extra package repository for the build and the tests; may be repeated", func(v string) error {
		o.repos = append(o.repos, v)
		return nil
	})
	fs.BoolVar(&o.dryRun, "n", false, "print the melange commands instead of running them")
	fs.StringVar(&o.overrides.version, "version", "", "build this package version instead of the recipe's; the epoch becomes 0")
	fs.StringVar(&o.overrides.repository, "git-repository", "", "repository for the recipe's git-checkout step")
	fs.StringVar(&o.overrides.branch, "git-branch", "", "branch for the recipe's git-checkout step, in place of its tag")
	fs.StringVar(&o.overrides.commit, "git-commit", "", "expected-commit for the recipe's git-checkout step")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 2
	}

	code, err := a.build(ctx, o)
	if err != nil {
		fmt.Fprintf(a.stderr, "melange-build: %v\n", err)
		return 1
	}
	return code
}

// hostArch returns the apk name of a Go architecture.
func hostArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	}
	return goarch
}

// repoURL is the repository a workflow runs for, or empty outside one.
func (a app) repoURL() string {
	server, repo := a.getenv("GITHUB_SERVER_URL"), a.getenv("GITHUB_REPOSITORY")
	if server == "" || repo == "" {
		return ""
	}
	return strings.TrimSuffix(server, "/") + "/" + repo
}

// build returns the exit status, or an error when melange could not run.
func (a app) build(ctx context.Context, o options) (int, error) {
	if o.overrides.any() {
		config, err := writeOverrides(o.config, o.overrides)
		if err != nil {
			return 0, err
		}
		o.config = config
	}
	key, err := filepath.Abs(keyFile)
	if err != nil {
		return 0, err
	}
	lint, err := lintArgs(filepath.Join(filepath.Dir(o.config), lintFile))
	if err != nil {
		return 0, err
	}
	buildCmd := a.buildArgs(o, key, lint)
	testCmd, err := testArgs(o, key)
	if err != nil {
		return 0, err
	}
	if o.dryRun {
		fmt.Fprintln(a.stdout, "melange "+strings.Join(buildCmd, " "))
		fmt.Fprintln(a.stdout, "melange "+strings.Join(testCmd, " "))
		return 0, nil
	}

	epoch, err := commitTime(ctx, filepath.Dir(o.config))
	if err != nil {
		return 0, err
	}
	source, err := prepareKey(key, a.getenv("APK_SIGNING_KEY"))
	if err != nil {
		return 0, err
	}
	fmt.Fprintf(a.stderr, "melange-build: signing with %s\n", source)

	env := append(withoutVar(os.Environ(), "APK_SIGNING_KEY", "SOURCE_DATE_EPOCH"), "SOURCE_DATE_EPOCH="+epoch)

	before := readCgroup(a.cgroup)
	start := time.Now()
	state, err := a.melange(ctx, env, buildCmd)
	if err != nil {
		return 0, err
	}
	code := exitCode(state)
	u := measure(state, time.Since(start), before, readCgroup(a.cgroup))
	a.report(ctx, o.metricsURL, u, code)
	if code != 0 {
		fmt.Fprintf(a.stderr, "melange-build: build failed with status %d\n", code)
		return code, nil
	}

	if state, err = a.melange(ctx, env, testCmd); err != nil {
		return 0, err
	}
	if code = exitCode(state); code != 0 {
		fmt.Fprintf(a.stderr, "melange-build: tests failed with status %d\n", code)
		return testsFailed, nil
	}
	return 0, nil
}

func (a app) buildArgs(o options, key string, lint []string) []string {
	argv := []string{"build", o.config, "--arch", o.arch, "--namespace", o.namespace}
	if o.gitRepoURL != "" {
		argv = append(argv, "--git-repo-url", o.gitRepoURL)
	}
	argv = append(argv, "--signing-key", key, "--keyring-append", key+".pub")
	if o.orgKey != "" {
		argv = append(argv, "--keyring-append", o.orgKey)
	}
	for _, r := range o.repos {
		argv = append(argv, "--repository-append", r)
	}
	argv = append(argv, lint...)
	cache := a.getenv("GOMODCACHE")
	if cache == "" {
		cache = "./melange-cache/"
	}
	return append(argv, "--cache-dir", cache, "--out-dir", o.outDir)
}

func testArgs(o options, key string) ([]string, error) {
	repo, err := filepath.Abs(o.outDir)
	if err != nil {
		return nil, err
	}
	argv := []string{
		"test", o.config, "--arch", o.arch,
		"--source-dir", filepath.Dir(o.config),
		"--keyring-append", key + ".pub",
		"--repository-append", repo,
	}
	if o.orgKey != "" {
		argv = append(argv, "--keyring-append", o.orgKey)
	}
	for _, r := range o.repos {
		if r != repo {
			argv = append(argv, "--repository-append", r)
		}
	}
	return argv, nil
}

func (a app) melange(ctx context.Context, env, argv []string) (*os.ProcessState, error) {
	fmt.Fprintln(a.stderr, "melange "+strings.Join(argv, " "))
	cmd := exec.CommandContext(ctx, "melange", argv...)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = a.stdout, a.stderr
	err := cmd.Run()
	if _, ok := errors.AsType[*exec.ExitError](err); err != nil && !ok {
		return nil, err
	}
	return cmd.ProcessState, nil
}

func exitCode(s *os.ProcessState) int {
	if ws, ok := s.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return s.ExitCode()
}

// lintArgs reads a recipe's optional extra melange build arguments.
func lintArgs(name string) ([]string, error) {
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return strings.Fields(string(data)), err
}

func commitTime(ctx context.Context, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "log", "-1", "--format=%ct")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("read the last commit's time: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func withoutVar(env []string, names ...string) []string {
	var out []string
next:
	for _, kv := range env {
		for _, n := range names {
			if strings.HasPrefix(kv, n+"=") {
				continue next
			}
		}
		out = append(out, kv)
	}
	return out
}
