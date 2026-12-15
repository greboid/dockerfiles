// sqlite-backup writes a consistent copy of live SQLite databases next to
// them, so that a file based backup can pick the copies up.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func main() {
	timeout := flag.Duration("timeout", 5*time.Second, "how long to wait for a locked database")
	suffix := flag.String("suffix", ".bak", "suffix added to a database's name for its copy")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: sqlite-backup [options] <database or pattern>...")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() == 0 || *suffix == "" {
		flag.Usage()
		os.Exit(2)
	}

	databases, err := find(flag.Args())
	for _, db := range databases {
		if berr := backup(db, db+*suffix, *timeout); berr != nil {
			err = errors.Join(err, berr)
			continue
		}
		fmt.Printf("backed up %s to %s\n", db, db+*suffix)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "sqlite-backup: %v\n", err)
		os.Exit(1)
	}
	if len(databases) == 0 {
		fmt.Println("no databases found")
	}
}

// find expands args to the files they match. A pattern may match nothing,
// but a plain path has to exist.
func find(args []string) ([]string, error) {
	var files []string
	var errs error
	for _, arg := range args {
		matches, err := filepath.Glob(arg)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("%s: %w", arg, err))
			continue
		}
		found := false
		for _, match := range matches {
			if info, err := os.Stat(match); err == nil && info.Mode().IsRegular() {
				files = append(files, match)
				found = true
			}
		}
		if !found && !strings.ContainsAny(arg, `*?[`) {
			errs = errors.Join(errs, fmt.Errorf("%s: no such file", arg))
		}
	}
	return files, errs
}

func backup(db, dest string, timeout time.Duration) error {
	// An absolute path cannot be mistaken for an option.
	path, err := filepath.Abs(db)
	if err != nil {
		return err
	}
	if dest, err = filepath.Abs(dest); err != nil {
		return err
	}
	cmd := exec.Command("sqlite3", "-bail", "-cmd", ".timeout "+strconv.FormatInt(timeout.Milliseconds(), 10),
		path, ".backup "+quote(dest))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", db, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// quote quotes an argument of a sqlite3 dot-command.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
