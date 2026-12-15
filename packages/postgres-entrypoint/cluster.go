package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"
)

type config struct {
	dataDir    string
	walDir     string
	user       string
	password   string
	database   string
	authMethod string
	initdbArgs []string
	port       string
	clientUser string // PGUSER, when set
}

func configFromEnv() (*config, error) {
	c := &config{
		dataDir:    os.Getenv("PGDATA"),
		walDir:     os.Getenv("POSTGRES_INITDB_WALDIR"),
		user:       envOr("POSTGRES_USER", "postgres"),
		password:   os.Getenv("POSTGRES_PASSWORD"),
		authMethod: os.Getenv("POSTGRES_HOST_AUTH_METHOD"),
		port:       envOr("PGPORT", "5432"),
		clientUser: os.Getenv("PGUSER"),
	}
	c.database = envOr("POSTGRES_DB", c.user)
	if c.dataDir == "" {
		return nil, errors.New("PGDATA is not set")
	}
	var err error
	if c.initdbArgs, err = splitWords(os.Getenv("POSTGRES_INITDB_ARGS")); err != nil {
		return nil, fmt.Errorf("POSTGRES_INITDB_ARGS: %w", err)
	}
	return c, nil
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func (c *config) createDirectories(socketDir string) error {
	if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
		return err
	}
	// Mounted volumes may not allow these; postgres checks what it needs.
	_ = os.Chmod(c.dataDir, 0o700)
	_ = os.MkdirAll(socketDir, 0o775)
	_ = os.Chmod(socketDir, 0o775)
	if c.walDir == "" {
		return nil
	}
	if err := os.MkdirAll(c.walDir, 0o700); err != nil {
		return err
	}
	return os.Chmod(c.walDir, 0o700)
}

func (c *config) initialised() (bool, error) {
	info, err := os.Stat(filepath.Join(c.dataDir, "PG_VERSION"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Size() > 0, nil
}

func (c *config) checkPassword(w io.Writer) error {
	if utf8.RuneCountInString(c.password) >= 100 {
		fmt.Fprintln(w, "WARNING: POSTGRES_PASSWORD is 100 or more characters long, which does not work through PGPASSWORD with psql.")
	}
	if c.authMethod == "trust" {
		fmt.Fprintln(w, "WARNING: POSTGRES_HOST_AUTH_METHOD=trust allows unauthenticated access; not recommended.")
		return nil
	}
	if c.password == "" {
		return errors.New("database is uninitialised and no superuser password is set: " +
			"set POSTGRES_PASSWORD, or POSTGRES_HOST_AUTH_METHOD=trust to allow all connections without a password (not recommended)")
	}
	return nil
}

func (c *config) initialise(serverArgs []string) error {
	if err := c.initdb(); err != nil {
		return err
	}
	// initdb cleans up after itself, but from here on PG_VERSION exists and
	// a restart would skip whatever did not get done.
	if err := c.configure(serverArgs); err != nil {
		return fmt.Errorf("%w\nThe cluster in %s is incomplete: empty it before starting again", err, c.dataDir)
	}
	return nil
}

func (c *config) initdb() error {
	pwfile, err := os.CreateTemp("", "pwfile-")
	if err != nil {
		return err
	}
	defer os.Remove(pwfile.Name())
	_, err = fmt.Fprintln(pwfile, c.password)
	if err = errors.Join(err, pwfile.Close()); err != nil {
		return err
	}
	args := []string{"--username=" + c.user, "--pwfile=" + pwfile.Name()}
	if c.walDir != "" {
		args = append(args, "--waldir", c.walDir)
	}
	return run(command("initdb", append(args, c.initdbArgs...)...))
}

func (c *config) configure(serverArgs []string) (err error) {
	if err := c.allowHosts(serverArgs); err != nil {
		return err
	}

	// Only reachable through the Unix socket while being set up.
	opts := append(append([]string{}, serverArgs...), "-c", "listen_addresses=", "-p", c.port)
	start := command("pg_ctl", "-D", c.dataDir, "-o", shellJoin(opts), "-w", "start")
	start.Env = append(start.Env, "PGUSER="+c.clientUserOr(c.user))
	if err := run(start); err != nil {
		return err
	}
	defer func() {
		stop := command("pg_ctl", "-D", c.dataDir, "-m", "fast", "-w", "stop")
		stop.Env = append(stop.Env, "PGUSER="+c.clientUserOr("postgres"))
		err = errors.Join(err, run(stop))
		reap()
	}()
	return c.createDatabase()
}

func (c *config) clientUserOr(fallback string) string {
	if c.clientUser != "" {
		return c.clientUser
	}
	return fallback
}

// allowHosts lets clients connect from other hosts with the configured
// authentication method, by default the server's password encryption.
func (c *config) allowHosts(serverArgs []string) error {
	method := c.authMethod
	if method == "" {
		cmd := command("postgres", append([]string{"-C", "password_encryption"}, serverArgs...)...)
		cmd.Stdout = nil
		out, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("read password_encryption: %w", err)
		}
		method = strings.TrimSpace(string(out))
	}
	rules := "\n"
	if method == "trust" {
		rules += "# warning trust is enabled for all connections\n"
	}
	rules += "host all all all " + method + "\n"

	f, err := os.OpenFile(filepath.Join(c.dataDir, "pg_hba.conf"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(rules)
	return errors.Join(err, f.Close())
}

func (c *config) createDatabase() error {
	query := c.psql("SELECT 1 FROM pg_database WHERE datname = :'db' ;\n", "--tuples-only")
	query.Stdout = nil
	out, err := query.Output()
	if err != nil {
		return fmt.Errorf("look up database %q: %w", c.database, err)
	}
	if strings.TrimSpace(string(out)) != "" {
		return nil
	}
	return run(c.psql("CREATE DATABASE :\"db\" ;\n"))
}

// psql runs sql against the postgres database over the Unix socket, with
// the psql variable db set to the configured database name.
func (c *config) psql(sql string, args ...string) *exec.Cmd {
	cmd := command("psql", append([]string{
		"-v", "ON_ERROR_STOP=1", "--username", c.user, "--no-password", "--no-psqlrc",
		"--dbname", "postgres", "--set", "db=" + c.database,
	}, args...)...)
	cmd.Stdin = strings.NewReader(sql)
	cmd.Env = append(cmd.Env, "PGHOST=", "PGHOSTADDR=")
	if os.Getenv("PGPASSWORD") == "" {
		cmd.Env = append(cmd.Env, "PGPASSWORD="+c.password)
	}
	return cmd
}

func command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Env = os.Environ()
	// The files themselves, not pipes: the temporary server keeps them open.
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd
}

func run(cmd *exec.Cmd) error {
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(cmd.Path), err)
	}
	return nil
}

// reap collects the temporary server, which is inherited when running as
// PID 1 and would otherwise be left to the real server as a zombie.
func reap() {
	for {
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		if pid <= 0 && !errors.Is(err, syscall.EINTR) {
			return
		}
	}
}
