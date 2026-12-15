package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func sqlite(t *testing.T, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is not installed")
	}
	out, err := exec.Command("sqlite3", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("sqlite3: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.db"), filepath.Join(dir, "b.db")
	for _, f := range []string{a, b, b + ".bak"} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "dir.db"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		arg   string
		want  []string
		fails bool
	}{
		{"*.db", []string{a, b}, false},
		{"a.db", []string{a}, false},
		{"*.sqlite", nil, false},
		{"missing.db", nil, true},
		{"dir.db", nil, true},
		{"[", nil, true},
	} {
		got, err := find([]string{filepath.Join(dir, tc.arg)})
		if !slices.Equal(got, tc.want) || (err != nil) != tc.fails {
			t.Errorf("%s: got %q, %v", tc.arg, got, err)
		}
	}
}

func TestBackup(t *testing.T) {
	for _, name := range []string{"plain.db", `it's a "test" \n.db`} {
		db := filepath.Join(t.TempDir(), name)
		sqlite(t, db, "PRAGMA journal_mode=WAL; CREATE TABLE t(i); INSERT INTO t VALUES (1);")
		// Repeated, as each backup replaces the previous copy.
		for _, want := range []string{"1", "2"} {
			if err := backup(db, db+".bak", time.Second); err != nil {
				t.Fatal(err)
			}
			if got := sqlite(t, db+".bak", "SELECT count(*) FROM t;"); got != want {
				t.Errorf("%s: copy has %s rows, want %s", name, got, want)
			}
			sqlite(t, db, "INSERT INTO t VALUES (2);")
		}
	}
}

func TestBackupFailures(t *testing.T) {
	sqlite(t, "--version")
	dir := t.TempDir()
	corrupt := filepath.Join(dir, "corrupt.db")
	if err := os.WriteFile(corrupt, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := backup(corrupt, corrupt+".bak", time.Second); err == nil {
		t.Error("corrupt database: no error")
	}
	db := filepath.Join(dir, "a.db")
	sqlite(t, db, "CREATE TABLE t(i);")
	if err := backup(db, filepath.Join(dir, "missing", "a.bak"), time.Second); err == nil {
		t.Error("unwritable destination: no error")
	}
}
