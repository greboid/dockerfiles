package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Logs its arguments and environment, then exits with $BUILD_EXIT or $TEST_EXIT.
const fakeMelange = `#!/bin/sh
echo "$*" >> "$FAKE_LOG"
echo "epoch=$SOURCE_DATE_EPOCH secret=${APK_SIGNING_KEY-unset}" >> "$FAKE_LOG"
if [ "$1" = build ]; then
  [ "$BUILD_EXIT" = kill ] && kill -KILL $$
  exit "${BUILD_EXIT:-0}"
fi
exit "${TEST_EXIT:-0}"
`

type fixture struct {
	dir            string
	env            map[string]string
	stdout, stderr bytes.Buffer
	app            app
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir, bin := t.TempDir(), t.TempDir()
	write(t, filepath.Join(bin, "melange"), fakeMelange)
	if err := os.Chmod(filepath.Join(bin, "melange"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_LOG", filepath.Join(bin, "log"))
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_COMMITTER_DATE", "1700000000 +0000")
	t.Chdir(dir)
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v: %s", err, out)
		}
	}
	// Reused by runs that do not test key handling; generating one is slow.
	write(t, keyFile, string(testKey(t)))

	f := &fixture{dir: dir, env: map[string]string{
		"GITHUB_SERVER_URL": "https://example.com",
		"GITHUB_REPOSITORY": "packages/foo",
		"ORG_KEY":           "/org.pub",
	}}
	f.app = app{
		getenv:     func(k string) string { return f.env[k] },
		cgroup:     t.TempDir(),
		retryDelay: time.Millisecond,
		stdout:     &f.stdout,
		stderr:     &f.stderr,
	}
	return f
}

func write(t *testing.T, name, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testKey(t *testing.T) []byte {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
}

func calls(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(os.Getenv("FAKE_LOG"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func TestBuildsThenTests(t *testing.T) {
	f := setup(t)
	write(t, lintFile, "--lint-require dev,infodir\n--lint-warn usrmerge\n")
	t.Setenv("APK_SIGNING_KEY", "do not pass on")

	if code := f.app.run(t.Context(), nil); code != 0 {
		t.Fatalf("exit %d: %s", code, &f.stderr)
	}
	key := filepath.Join(f.dir, keyFile)
	arch := hostArch(runtime.GOARCH)
	want := "build melange.yaml --arch " + arch + " --namespace packages --git-repo-url https://example.com/packages/foo" +
		" --signing-key " + key + " --keyring-append " + key + ".pub --keyring-append /org.pub" +
		" --lint-require dev,infodir --lint-warn usrmerge --cache-dir ./melange-cache/ --out-dir dist\n" +
		"epoch=1700000000 secret=unset\n" +
		"test melange.yaml --arch " + arch + " --source-dir . --keyring-append " + key + ".pub" +
		" --repository-append " + f.dir + "/dist --keyring-append /org.pub\n" +
		"epoch=1700000000 secret=unset\n"
	if got := calls(t); got != want {
		t.Errorf("melange calls:\n%s\nwant:\n%s", got, want)
	}
}

func TestRecipeInAnotherDirectory(t *testing.T) {
	f := setup(t)
	write(t, "src/bar/lint.args", "--lint-warn usrmerge\n")
	write(t, lintFile, "--lint-warn unrelated\n")
	dist := filepath.Join(f.dir, "dist")
	args := []string{"-n", "-config", "src/bar/melange.yaml", "-git-repo-url", "https://example.com/packages/bar",
		"-repository-append", dist, "-repository-append", "https://example.com/old"}
	if code := f.app.run(t.Context(), args); code != 0 {
		t.Fatalf("exit %d: %s", code, &f.stderr)
	}
	build, test, _ := strings.Cut(f.stdout.String(), "\n")
	repos := "--repository-append " + dist + " --repository-append https://example.com/old"
	if want := repos + " --lint-warn usrmerge --cache-dir"; !strings.Contains(build, want) {
		t.Errorf("build %q lacks %q", build, want)
	}
	if !strings.Contains(build, "--git-repo-url https://example.com/packages/bar ") {
		t.Errorf("wrong repository: %q", build)
	}
	if !strings.Contains(test, "--source-dir src/bar ") || strings.Count(test, dist) != 1 ||
		!strings.Contains(test, "--repository-append https://example.com/old") {
		t.Errorf("test: %q", test)
	}
}

func TestOptionalSettings(t *testing.T) {
	f := setup(t)
	f.env = map[string]string{"GOMODCACHE": "/caches/go"}
	if code := f.app.run(t.Context(), []string{"-n"}); code != 0 {
		t.Fatalf("exit %d: %s", code, &f.stderr)
	}
	out := f.stdout.String()
	if strings.Contains(out, "--git-repo-url") || strings.Count(out, "--keyring-append") != 2 {
		t.Errorf("unset values were passed on:\n%s", out)
	}
	if !strings.Contains(out, "--cache-dir /caches/go ") {
		t.Errorf("GOMODCACHE not used:\n%s", out)
	}
	if calls(t) != "" {
		t.Error("-n ran melange")
	}
}

func TestExitStatus(t *testing.T) {
	for _, tc := range []struct {
		name, build, test string
		want              int
		tested            bool
	}{
		{"build fails", "3", "0", 3, false},
		{"build is killed", "kill", "0", 137, false},
		{"tests fail", "0", "4", testsFailed, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			t.Setenv("BUILD_EXIT", tc.build)
			t.Setenv("TEST_EXIT", tc.test)
			if code := f.app.run(t.Context(), nil); code != tc.want {
				t.Errorf("exit %d, want %d: %s", code, tc.want, &f.stderr)
			}
			if tested := strings.Contains(calls(t), "\ntest "); tested != tc.tested {
				t.Errorf("tests ran = %v, want %v", tested, tc.tested)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	f := setup(t)
	if code := f.app.run(t.Context(), []string{"extra"}); code != 2 {
		t.Errorf("extra argument: exit %d, want 2", code)
	}
	f.env["APK_SIGNING_KEY"] = "not a key"
	if code := f.app.run(t.Context(), nil); code != 1 {
		t.Errorf("bad key: exit %d, want 1", code)
	}
	if strings.Contains(f.stderr.String(), "not a key") {
		t.Error("the key was printed")
	}
	if calls(t) != "" {
		t.Error("melange ran")
	}
}

func TestPrepareKey(t *testing.T) {
	file := filepath.Join(t.TempDir(), "keys", "packages.rsa")

	if source, err := prepareKey(file, ""); err != nil || source != "a throwaway key" {
		t.Fatalf("generate: %q, %v", source, err)
	}
	generated, _ := os.ReadFile(file)
	checkPublic(t, file)

	if _, err := prepareKey(file, ""); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(file); !bytes.Equal(again, generated) {
		t.Error("an existing key was replaced")
	}

	secret := testKey(t)
	if source, err := prepareKey(file, string(bytes.TrimSpace(secret))); err != nil || source != "$APK_SIGNING_KEY" {
		t.Fatalf("secret: %q, %v", source, err)
	}
	if got, _ := os.ReadFile(file); !bytes.Equal(got, secret) {
		t.Error("the secret key was not written")
	}
	checkPublic(t, file)
}

func checkPublic(t *testing.T, file string) {
	t.Helper()
	private, _ := os.ReadFile(file)
	block, _ := pem.Decode(private)
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	public, _ := os.ReadFile(file + ".pub")
	if block, _ = pem.Decode(public); block == nil || block.Type != "PUBLIC KEY" {
		t.Fatalf("not a public key: %s", public)
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !key.PublicKey.Equal(pub) {
		t.Error("the public key does not match")
	}
}

func TestPublicKeyPKCS8(t *testing.T) {
	block, _ := pem.Decode(testKey(t))
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publicKey(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err != nil {
		t.Error(err)
	}
}

func TestMetrics(t *testing.T) {
	dir := t.TempDir()
	if readCgroup(dir).ok {
		t.Error("missing cpu.stat reported as read")
	}
	write(t, filepath.Join(dir, "cpu.stat"), "usage_usec 9\nuser_usec 1500000\nsystem_usec 250000\n")
	write(t, filepath.Join(dir, "memory.peak"), "4096\n")
	before := readCgroup(dir)
	write(t, filepath.Join(dir, "cpu.stat"), "user_usec 4000000\nsystem_usec 1000000\n")

	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	u := measure(cmd.ProcessState, 90*time.Second, before, readCgroup(dir))
	if u.maxRSS <= 0 {
		t.Error("no max RSS")
	}
	u.maxRSS = 1024
	got := formatMetrics(u, `a"b`, "host", 1)
	labels := `{repo="a\"b",host="host",status="1"}`
	want := "ci_build_wall_seconds" + labels + " 90.00\n" +
		"ci_build_user_seconds" + labels + " 2.50\n" +
		"ci_build_system_seconds" + labels + " 0.75\n" +
		"ci_build_max_rss_bytes" + labels + " 1024\n" +
		"ci_build_cgroup_peak_bytes" + labels + " 4096\n"
	if got != want {
		t.Errorf("metrics:\n%s\nwant:\n%s", got, want)
	}

	// Without cgroup counters, melange's own times are used.
	if u := measure(cmd.ProcessState, 0, cgroupStats{}, readCgroup(dir)); u.user != cmd.ProcessState.UserTime() {
		t.Errorf("user time %v, want %v", u.user, cmd.ProcessState.UserTime())
	}
}

func TestMetricsPush(t *testing.T) {
	for _, tc := range []struct {
		name     string
		statuses []int
		requests int
		failed   bool
	}{
		{"accepted", []int{204}, 1, false},
		{"retried", []int{503, 429, 204}, 3, false},
		{"gives up", []int{500, 500, 500, 500}, 4, true},
		{"rejected", []int{400}, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			t.Setenv("BUILD_EXIT", "3")
			var bodies []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/import/prometheus" {
					t.Errorf("%s %s", r.Method, r.URL)
				}
				body, _ := io.ReadAll(r.Body)
				bodies = append(bodies, string(body))
				w.WriteHeader(tc.statuses[min(len(bodies), len(tc.statuses))-1])
			}))
			defer srv.Close()

			if code := f.app.run(t.Context(), []string{"-metrics-url", srv.URL + "/"}); code != 3 {
				t.Errorf("exit %d, want the build's status 3", code)
			}
			if len(bodies) != tc.requests {
				t.Fatalf("%d requests, want %d", len(bodies), tc.requests)
			}
			if !strings.Contains(bodies[0], `ci_build_wall_seconds{repo="packages/foo",`) || !strings.Contains(bodies[0], `status="3"`) {
				t.Errorf("body: %s", bodies[0])
			}
			if failed := strings.Contains(f.stderr.String(), "metrics push failed"); failed != tc.failed {
				t.Errorf("reported failure = %v, want %v", failed, tc.failed)
			}
		})
	}
}

func TestHostArch(t *testing.T) {
	for goarch, want := range map[string]string{"amd64": "x86_64", "arm64": "aarch64", "riscv64": "riscv64"} {
		if got := hostArch(goarch); got != want {
			t.Errorf("hostArch(%q) = %q, want %q", goarch, got, want)
		}
	}
}
