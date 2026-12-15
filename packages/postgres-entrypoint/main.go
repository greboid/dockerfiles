// postgres-entrypoint creates a PostgreSQL cluster on first start, then
// replaces itself with the requested command.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
)

const socketDir = "/var/run/postgresql"

func main() {
	args := commandLine(os.Args[1:])
	if args[0] == "postgres" && !wantsHelp(args[1:]) {
		if os.Geteuid() == 0 {
			fail(errors.New("refusing to run as root; PostgreSQL needs an unprivileged user"))
		}
		if err := prepare(args[1:]); err != nil {
			fail(err)
		}
	}
	path, err := exec.LookPath(args[0])
	if err != nil {
		fail(err)
	}
	fail(fmt.Errorf("exec %s: %w", path, syscall.Exec(path, args, os.Environ())))
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "postgres-entrypoint: %v\n", err)
	os.Exit(1)
}

// commandLine defaults the command to postgres, also when only options
// were given.
func commandLine(args []string) []string {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return append([]string{"postgres"}, args...)
	}
	return args
}

func wantsHelp(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "-?", "--help", "--describe-config", "-V", "--version":
			return true
		}
	}
	return false
}

// prepare makes sure an initialised cluster exists in PGDATA.
func prepare(serverArgs []string) error {
	cfg, err := configFromEnv()
	if err != nil {
		return err
	}
	if err := cfg.createDirectories(socketDir); err != nil {
		return err
	}
	initialised, err := cfg.initialised()
	if err != nil {
		return err
	}
	if initialised {
		fmt.Print("\nPostgreSQL Database directory appears to contain a database; Skipping initialization\n\n")
		return nil
	}
	if err := cfg.checkPassword(os.Stderr); err != nil {
		return err
	}

	// A stop request must not leave a half-created cluster behind, as the
	// next start would treat it as complete. Finish first, then stop.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP)
	if err := cfg.initialise(serverArgs); err != nil {
		return err
	}
	signal.Stop(stop)
	select {
	case sig := <-stop:
		return fmt.Errorf("initialisation finished, but stopping because of signal: %v", sig)
	default:
	}
	fmt.Print("\nPostgreSQL init process complete; ready for start up.\n\n")
	return nil
}
