package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRebootReason(t *testing.T) {
	host := "P:drover\nV:1\nC:a\n\nP:kernel\nV:1\nC:k\nF:boot\nR:vmlinuz\nZ:Q1old=\n\n"
	live := map[string]bool{"drover": true}
	for _, test := range []struct {
		staged, want string
	}{
		{host, ""},
		{"P:drover\nV:2\nC:b\n\nP:kernel\nV:1\nC:k\n\n", ""},
		{"P:drover\nV:1\nC:a\n\nP:kernel\nV:1\nC:x\nF:boot\nR:vmlinuz\nZ:Q1new=\n\n", "kernel 1 → 1"},
		{"P:drover\nV:2\nC:b\n\nP:kernel\nV:2\nC:x\nF:boot\nR:vmlinuz\nZ:Q1new=\n\n", "kernel 1 → 2"},
		{"P:drover\nV:1\nC:a\n\n", "kernel removed"},
		{host + "P:extra\nV:1\n\n", "extra added"},
	} {
		if got, _ := rebootReason([]byte(test.staged), []byte(host), live); got != test.want {
			t.Errorf("%q: got %q, want %q", test.staged, got, test.want)
		}
	}
}

func TestBootedDeployment(t *testing.T) {
	digest := strings.Repeat("ab", 64)
	p := filepath.Join(t.TempDir(), "cmdline")
	old := cmdline
	cmdline = p
	t.Cleanup(func() { cmdline = old })
	for _, test := range []struct {
		line, want string
	}{
		{"root=x composefs.digest=sha512:" + digest + " rw\n", digest},
		{"root=x composefs.digest=sha512:abc rw\n", ""},
		{"root=x rw\n", ""},
	} {
		if err := os.WriteFile(p, []byte(test.line), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := bootedDeployment()
		if got != test.want || (err == nil) != (test.want != "") {
			t.Errorf("%q: got %q, %v", test.line, got, err)
		}
	}
}

func TestRebootReasonIdenticalFiles(t *testing.T) {
	files := "F:usr/lib/systemd/system\nR:docker.service\nZ:Q1aaa=\nR:docker.socket\na:0:0:0755\nZ:Q1bbb=\n"
	host := "P:docker-systemd\nV:1-r0\nC:x\n" + files + "\n"
	for _, test := range []struct {
		staged, want string
	}{
		{"P:docker-systemd\nV:2-r0\nC:y\n" + files + "\n", ""},
		{"P:docker-systemd\nV:2-r0\nC:y\n" + strings.Replace(files, "Q1bbb", "Q1ccc", 1) + "\n", "docker-systemd 1-r0 → 2-r0"},
		{"P:docker-systemd\nV:2-r0\nC:y\n" + strings.Replace(files, "a:0:0:0755\n", "", 1) + "\n", "docker-systemd 1-r0 → 2-r0"},
		{"P:docker-systemd\nV:2-r0\nC:y\n" + files + "R:extra\nZ:Q1ddd=\n\n", "docker-systemd 1-r0 → 2-r0"},
	} {
		if got, _ := rebootReason([]byte(test.staged), []byte(host), nil); got != test.want {
			t.Errorf("%q: got %q, want %q", test.staged, got, test.want)
		}
	}
	// Without a checksum for every file the contents cannot be compared.
	unverified := "F:usr/bin\nR:tool\n"
	host = "P:tool\nV:1\nC:x\n" + unverified + "\n"
	staged := "P:tool\nV:2\nC:y\n" + unverified + "\n"
	if got, _ := rebootReason([]byte(staged), []byte(host), nil); got != "tool 1 → 2" {
		t.Errorf("unverified: got %q", got)
	}
	meta := "P:meta\nV:1\nC:x\nD:a=1\n\n"
	if got, _ := rebootReason([]byte("P:meta\nV:2\nC:y\nD:a=2\n\n"), []byte(meta), nil); got != "" {
		t.Errorf("meta: got %q", got)
	}
}

func TestRebootReasonDeferred(t *testing.T) {
	marker := "F:usr/share/osimage-upgrade/deferred\nR:osimage-boot\n"
	host := "P:osimage-boot\nV:1\nC:x\nF:usr/libexec\nR:osimage-bless\nZ:Q1a=\n" + marker + "\n"
	staged := "P:osimage-boot\nV:2\nC:y\nF:usr/libexec\nR:osimage-bless\nZ:Q1b=\n" + marker + "\n"
	if got, _ := rebootReason([]byte(staged), []byte(host), nil); got != "" {
		t.Errorf("deferred: got %q", got)
	}
	unmarked := "P:osimage-boot\nV:2\nC:y\nF:usr/libexec\nR:osimage-bless\nZ:Q1b=\n\n"
	if got, _ := rebootReason([]byte(unmarked), []byte(host), nil); got != "osimage-boot 1 → 2" {
		t.Errorf("marker dropped: got %q", got)
	}
	other := strings.ReplaceAll(staged, "P:osimage-boot", "P:other")
	otherHost := strings.ReplaceAll(host, "P:osimage-boot", "P:other")
	if got, _ := rebootReason([]byte(other), []byte(otherHost), nil); got != "other 1 → 2" {
		t.Errorf("another package's marker: got %q", got)
	}
}

func TestRebootReasonDeferredPackages(t *testing.T) {
	db := func(name, v string) []byte {
		return []byte("P:" + name + "\nV:" + v + "\nC:" + v + "\nF:usr/bin\nR:" + name + "\nZ:Q1" + v + "=\n\n")
	}
	for _, name := range deferredPackages {
		if got, pending := rebootReason(db(name, "2"), db(name, "1"), nil); got != "" || !pending {
			t.Errorf("%s: got %q, pending %v", name, got, pending)
		}
	}
}

func TestRebootReasonIgnoresVar(t *testing.T) {
	files := "F:usr/bin\nR:dbus-daemon\na:0:0:0755\nZ:Q1aaa=\n"
	sbom := func(v string) string {
		return "F:var\nF:var/lib/db/sbom\nR:dbus-" + v + ".spdx.json\nZ:Q1" + v + "=\n"
	}
	host := "P:dbus\nV:1-r1\nC:x\n" + files + sbom("1-r1") + "\n"
	staged := "P:dbus\nV:1-r2\nC:y\n" + files + sbom("1-r2") + "\n"
	if got, _ := rebootReason([]byte(staged), []byte(host), nil); got != "" {
		t.Errorf("sbom only: got %q", got)
	}
	changed := "P:dbus\nV:1-r2\nC:y\n" + strings.Replace(files, "Q1aaa", "Q1bbb", 1) + sbom("1-r2") + "\n"
	if got, _ := rebootReason([]byte(changed), []byte(host), nil); got != "dbus 1-r1 → 1-r2" {
		t.Errorf("usr changed: got %q", got)
	}
	// A /usr directory after /var is compared again.
	after := "P:dbus\nV:1-r2\nC:y\n" + sbom("1-r2") + strings.Replace(files, "Q1aaa", "Q1bbb", 1) + "\n"
	if got, _ := rebootReason([]byte(after), []byte(host), nil); got != "dbus 1-r1 → 1-r2" {
		t.Errorf("usr after var: got %q", got)
	}
}

func TestDeferralExpired(t *testing.T) {
	old := deferredSince
	deferredSince = filepath.Join(t.TempDir(), "sub", "deferred-since")
	t.Cleanup(func() { deferredSince = old })
	start := time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)
	for _, step := range []struct {
		pending bool
		at      time.Time
		want    bool
	}{
		{true, start, false},
		{true, start.Add(6 * 24 * time.Hour), false},
		{true, start.Add(8 * 24 * time.Hour), true},
		{false, start.Add(9 * 24 * time.Hour), false},
		{true, start.Add(10 * 24 * time.Hour), false},
	} {
		got, err := deferralExpired(step.pending, step.at)
		if err != nil || got != step.want {
			t.Errorf("%+v: got %v, %v", step, got, err)
		}
	}
	if _, err := deferralExpired(false, start); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(deferredSince); !os.IsNotExist(err) {
		t.Errorf("record not cleared: %v", err)
	}
}
