package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCompareCandidateWithBootedPackages(t *testing.T) {
	host := []byte("P:drover\nV:A\nA:x86_64\nD:tool=1\n\nP:tool\nV:1\np:so:libtool.so.1=1 cmd:tool=1\n\n")
	for _, test := range []struct {
		arch, deps string
		ok         bool
	}{
		{"x86_64", "tool=1", true}, {"x86_64", "tool=2", false}, {"x86_64", "tool", true}, {"x86_64", "missing", false}, {"x86_64", "tool>1", false}, {"x86_64", "!tool", false}, {"x86_64", "other=1", false}, {"aarch64", "tool=1", false},
		{"x86_64", "tool=1 so:libtool.so.1 cmd:tool", true}, {"x86_64", "so:libother.so.1", false}, {"x86_64", "so:libtool.so.1>=1", false},
	} {
		staged := []byte("P:drover\nV:C\nA:" + test.arch + "\nD:" + test.deps + "\n\nP:tool\nV:2\n")
		version, err := compatible("drover", staged, host)
		if (err == nil) != test.ok || (test.ok && version != "C") {
			t.Errorf("%+v: version %q, error %v", test, version, err)
		}
	}
}
func TestComposefsDeploymentID(t *testing.T) {
	for _, value := range []string{"", strings.Repeat("a", 64), strings.Repeat("z", 128), "../" + strings.Repeat("0", 128)} {
		if digestPattern.MatchString(value) {
			t.Errorf("accepted invalid deployment ID %q", value)
		}
	}
	if !digestPattern.MatchString(strings.Repeat("f0", 64)) {
		t.Fatal("rejected SHA-512 deployment ID")
	}
}

func TestGenerationCoversHelpersAndConfigs(t *testing.T) {
	c := component{name: "tool", payload: "usr/libexec/tool/tool", helpers: []string{"usr/libexec/tool/tool-helper"}, configs: []string{"etc/tool/tool.yaml"}}
	dir := t.TempDir()
	bin := filepath.Join(dir, "tool")
	helper := filepath.Join(dir, "tool-helper")
	cfg := filepath.Join(dir, "tool.yaml")
	if got := c.configsFor(bin); len(got) != 1 || got[0] != cfg {
		t.Fatalf("configsFor %v", got)
	}
	if got := c.helpersFor(bin); len(got) != 1 || got[0] != helper {
		t.Fatalf("helpersFor %v", got)
	}
	if got := c.configsFor(c.builtin()); len(got) != 1 || got[0] != "/etc/tool/tool.yaml" {
		t.Fatalf("builtin configsFor %v", got)
	}
	if got := c.helpersFor(c.builtin()); len(got) != 1 || got[0] != "/usr/libexec/tool/tool-helper" {
		t.Fatalf("builtin helpersFor %v", got)
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(bin, "binary")
	write(helper, "helper")
	write(cfg, "a")
	seen := map[string]bool{}
	for _, change := range []func(){func() {}, func() { write(cfg, "b") }, func() { write(helper, "helper2") }} {
		change()
		gen, err := c.generation(bin)
		if err != nil {
			t.Fatal(err)
		}
		if seen[gen] || len(gen) != 64 {
			t.Fatalf("generation %q repeated or malformed", gen)
		}
		seen[gen] = true
	}
}

func TestGenerationWithoutHelpersIsUnchanged(t *testing.T) {
	// Generations cached by earlier releases must still match.
	c := component{name: "tool", payload: "usr/libexec/tool/tool"}
	bin := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	gen, err := c.generation(bin)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	fmt.Fprintf(h, "tool\x00%x\n", sha256.Sum256([]byte("binary")))
	if want := hex.EncodeToString(h.Sum(nil)); gen != want {
		t.Fatalf("generation %s, want %s", gen, want)
	}
}

func TestActiveVersionOfBuiltin(t *testing.T) {
	c := component{name: "tool", payload: "usr/libexec/tool/tool-" + t.Name()}
	if v := c.activeVersion([]byte("P:tool\nV:1-r0\n")); v != "1-r0" {
		t.Fatalf("activeVersion %q", v)
	}
}

func TestStopOrderStopsSocketsFirst(t *testing.T) {
	got := stopOrder([]string{"a.socket", "a.service", "b.socket", "b.service"})
	want := []string{"b.socket", "a.socket", "b.service", "a.service"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestSelectBinaryMaintainsDir(t *testing.T) {
	old := runRoot
	runRoot = t.TempDir()
	t.Cleanup(func() { runRoot = old })
	c := component{name: "tool", exe: true, payload: "usr/libexec/tool/tool"}
	if err := os.MkdirAll(c.run(), 0o755); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		target, err := os.Readlink(filepath.Join(c.run(), name))
		if err != nil {
			return ""
		}
		return target
	}
	live := "/var/lib/osimage-upgrade/tool/abc/tool"
	if err := c.selectBinary(live); err != nil {
		t.Fatal(err)
	}
	if read("current") != live || read("dir") != filepath.Dir(live) {
		t.Fatalf("live: current %q dir %q", read("current"), read("dir"))
	}
	if err := c.selectBinary(c.builtin()); err != nil {
		t.Fatal(err)
	}
	// /etc symlinks resolve through dir, so it falls back to the image copy.
	if read("current") != "" || read("dir") != "/usr/libexec/tool" {
		t.Fatalf("builtin: current %q dir %q", read("current"), read("dir"))
	}
}
