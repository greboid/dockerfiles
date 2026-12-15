package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type call struct {
	Name  string
	Args  []string
	Stdin string
	Env   map[string]string
}

// TestMain doubles as the PostgreSQL tools, which the tests put on PATH as
// symlinks to the test binary.
func TestMain(m *testing.M) {
	name := filepath.Base(os.Args[0])
	if !slices.Contains([]string{"initdb", "pg_ctl", "postgres", "psql"}, name) {
		os.Exit(m.Run())
	}
	c := call{Name: name, Args: os.Args[1:], Env: map[string]string{}}
	for _, k := range []string{"PGUSER", "PGPASSWORD", "PGHOST"} {
		c.Env[k] = os.Getenv(k)
	}
	data := os.Getenv("PGDATA")
	switch name {
	case "initdb":
		for _, arg := range c.Args {
			if file, ok := strings.CutPrefix(arg, "--pwfile="); ok {
				b, _ := os.ReadFile(file)
				c.Stdin = string(b)
			}
		}
		_ = os.WriteFile(filepath.Join(data, "PG_VERSION"), []byte("18\n"), 0o600)
		_ = os.WriteFile(filepath.Join(data, "pg_hba.conf"), []byte("# default\n"), 0o600)
	case "postgres":
		_, _ = os.Stdout.WriteString("scram-sha-256\n")
	case "psql":
		b, _ := io.ReadAll(os.Stdin)
		c.Stdin = string(b)
		if strings.HasPrefix(c.Stdin, "SELECT") {
			_, _ = os.Stdout.WriteString(os.Getenv("FAKE_DB_EXISTS") + "\n")
		}
	}
	f, _ := os.OpenFile(os.Getenv("FAKE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	_ = json.NewEncoder(f).Encode(c)
	if strings.Contains(os.Getenv("FAKE_FAIL"), name) {
		os.Exit(3)
	}
	os.Exit(0)
}

// setup returns the data directory and a function listing the tool calls.
func setup(t *testing.T, env map[string]string) (string, func() []call) {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"initdb", "pg_ctl", "postgres", "psql"} {
		if err := os.Symlink(exe, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	data, log := filepath.Join(dir, "data"), filepath.Join(dir, "log")
	for _, k := range []string{"POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_DB", "POSTGRES_HOST_AUTH_METHOD",
		"POSTGRES_INITDB_ARGS", "POSTGRES_INITDB_WALDIR", "PGPORT", "PGUSER", "PGPASSWORD", "PGHOST", "FAKE_FAIL", "FAKE_DB_EXISTS"} {
		t.Setenv(k, env[k])
	}
	t.Setenv("PATH", dir)
	t.Setenv("PGDATA", data)
	t.Setenv("FAKE_LOG", log)
	return data, func() []call {
		b, err := os.ReadFile(log)
		if err != nil {
			return nil
		}
		var calls []call
		for d := json.NewDecoder(bytes.NewReader(b)); d.More(); {
			var c call
			if err := d.Decode(&c); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, c)
		}
		return calls
	}
}

func initialise(t *testing.T, serverArgs ...string) error {
	t.Helper()
	cfg, err := configFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.createDirectories(filepath.Join(t.TempDir(), "run")); err != nil {
		t.Fatal(err)
	}
	return cfg.initialise(serverArgs)
}

func names(calls []call) string {
	var n []string
	for _, c := range calls {
		n = append(n, c.Name)
	}
	return strings.Join(n, " ")
}

func TestInitialise(t *testing.T) {
	wal := filepath.Join(t.TempDir(), "wal")
	data, calls := setup(t, map[string]string{
		"POSTGRES_USER": "app", "POSTGRES_PASSWORD": "s3'cret $x", "POSTGRES_DB": "my db", "PGUSER": "postgres",
		"POSTGRES_INITDB_ARGS": `--locale="en_US.utf8" --data-checksums`, "POSTGRES_INITDB_WALDIR": wal, "PGPORT": "6000",
	})
	if err := initialise(t, "-c", "shared_preload_libraries=it's"); err != nil {
		t.Fatal(err)
	}
	got := calls()
	if n := names(got); n != "initdb postgres pg_ctl psql psql pg_ctl" {
		t.Fatalf("calls: %s", n)
	}

	initdb := got[0]
	if initdb.Args[0] != "--username=app" || initdb.Stdin != "s3'cret $x\n" ||
		!slices.Equal(initdb.Args[2:], []string{"--waldir", wal, "--locale=en_US.utf8", "--data-checksums"}) {
		t.Errorf("initdb: %+v", initdb)
	}
	pwfile := strings.TrimPrefix(initdb.Args[1], "--pwfile=")
	if _, err := os.Stat(pwfile); !os.IsNotExist(err) {
		t.Errorf("password file left behind: %v", err)
	}
	if !slices.Equal(got[1].Args, []string{"-C", "password_encryption", "-c", "shared_preload_libraries=it's"}) {
		t.Errorf("postgres: %q", got[1].Args)
	}
	start := got[2]
	if want := []string{"-D", data, "-o", `'-c' 'shared_preload_libraries=it'\''s' '-c' 'listen_addresses=' '-p' '6000'`, "-w", "start"}; !slices.Equal(start.Args, want) {
		t.Errorf("start: %q", start.Args)
	}
	for _, c := range got[3:5] {
		if !slices.Contains(c.Args, "db=my db") || !slices.Contains(c.Args, "app") ||
			c.Env["PGPASSWORD"] != "s3'cret $x" || c.Env["PGHOST"] != "" {
			t.Errorf("psql: %+v", c)
		}
	}
	if !strings.HasPrefix(got[4].Stdin, "CREATE DATABASE") {
		t.Errorf("create: %q", got[4].Stdin)
	}
	if !slices.Equal(got[5].Args, []string{"-D", data, "-m", "fast", "-w", "stop"}) {
		t.Errorf("stop: %q", got[5].Args)
	}

	hba, _ := os.ReadFile(filepath.Join(data, "pg_hba.conf"))
	if string(hba) != "# default\n\nhost all all all scram-sha-256\n" {
		t.Errorf("pg_hba.conf: %q", hba)
	}
	if info, err := os.Stat(data); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("data directory: %v %v", info, err)
	}
}

func TestInitialiseExistingDatabaseAndTrust(t *testing.T) {
	data, calls := setup(t, map[string]string{"POSTGRES_HOST_AUTH_METHOD": "trust", "FAKE_DB_EXISTS": "1"})
	if err := initialise(t); err != nil {
		t.Fatal(err)
	}
	if n := names(calls()); n != "initdb pg_ctl psql pg_ctl" {
		t.Errorf("calls: %s", n)
	}
	hba, _ := os.ReadFile(filepath.Join(data, "pg_hba.conf"))
	if !strings.HasSuffix(string(hba), "\n# warning trust is enabled for all connections\nhost all all all trust\n") {
		t.Errorf("pg_hba.conf: %q", hba)
	}
}

func TestInitialiseFailures(t *testing.T) {
	for tool, want := range map[string]string{
		"initdb": "initdb",
		"psql":   "initdb postgres pg_ctl psql pg_ctl", // the server is still stopped
	} {
		t.Run(tool, func(t *testing.T) {
			_, calls := setup(t, map[string]string{"POSTGRES_PASSWORD": "x", "FAKE_FAIL": tool})
			err := initialise(t)
			if err == nil {
				t.Fatal("no error")
			}
			if incomplete := strings.Contains(err.Error(), "incomplete"); incomplete != (tool != "initdb") {
				t.Errorf("error: %v", err)
			}
			if n := names(calls()); n != want {
				t.Errorf("calls: %s, want %s", n, want)
			}
		})
	}
}

func TestInitialised(t *testing.T) {
	c := &config{dataDir: t.TempDir()}
	version := filepath.Join(c.dataDir, "PG_VERSION")
	for _, tc := range []struct {
		content *string
		want    bool
	}{{nil, false}, {new(""), false}, {new("18\n"), true}} {
		if tc.content != nil {
			if err := os.WriteFile(version, []byte(*tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := c.initialised(); err != nil || got != tc.want {
			t.Errorf("got %v, %v; want %v", got, err, tc.want)
		}
	}
}

func TestCheckPassword(t *testing.T) {
	for _, tc := range []struct {
		password, method string
		fails            bool
		warning          string
	}{
		{"", "", true, ""},
		{"", "md5", true, ""},
		{"", "trust", false, "unauthenticated"},
		{"secret", "", false, ""},
		{strings.Repeat("é", 99), "", false, ""},
		{strings.Repeat("x", 100), "", false, "100 or more"},
	} {
		var w bytes.Buffer
		err := (&config{password: tc.password, authMethod: tc.method}).checkPassword(&w)
		if (err != nil) != tc.fails || !strings.Contains(w.String(), tc.warning) || (tc.warning == "") != (w.Len() == 0) {
			t.Errorf("%d characters, %q: %v, %q", len(tc.password), tc.method, err, w.String())
		}
	}
}

func TestConfigDefaults(t *testing.T) {
	setup(t, nil)
	c, err := configFromEnv()
	if err != nil || c.user != "postgres" || c.database != "postgres" || c.port != "5432" {
		t.Errorf("%+v, %v", c, err)
	}
	t.Setenv("POSTGRES_USER", "app")
	if c, _ := configFromEnv(); c.database != "app" {
		t.Errorf("database should default to the user, got %q", c.database)
	}
	t.Setenv("PGDATA", "")
	if _, err := configFromEnv(); err == nil {
		t.Error("missing PGDATA accepted")
	}
}

func TestCommandLine(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{nil, []string{"postgres"}},
		{[]string{"-c", "a=b"}, []string{"postgres", "-c", "a=b"}},
		{[]string{"postgres", "-c", "a=b"}, []string{"postgres", "-c", "a=b"}},
		{[]string{"psql", "-l"}, []string{"psql", "-l"}},
	} {
		if got := commandLine(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
	if !wantsHelp([]string{"-c", "a=b", "--version"}) || wantsHelp([]string{"-c", "a=b"}) {
		t.Error("help options not recognised")
	}
}

func TestSplitWords(t *testing.T) {
	for in, want := range map[string][]string{
		"":                            nil,
		"  --a  --b\t--c\n":           {"--a", "--b", "--c"},
		`--x='a b' "c d" e\ f`:        {"--x=a b", "c d", "e f"},
		`'' ""`:                       {"", ""},
		`"a\"b\n" 'a\b'`:              {`a"b\n`, `a\b`},
		`--lc-collate=C --locale='é'`: {"--lc-collate=C", "--locale=é"},
	} {
		if got, err := splitWords(in); err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`'a`, `"a`, `a\`} {
		if _, err := splitWords(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}
