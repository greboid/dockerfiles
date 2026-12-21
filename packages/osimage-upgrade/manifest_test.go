package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseManifest(t *testing.T) {
	c, err := parseManifest("tool", []byte(`{"payload":"usr/libexec/tool/tool","fixed":["usr/bin/tool"],"units":["tool.service"],"check":["--help"],"probe":"/usr/bin/tool live-probe"}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"usr/bin/tool"}
	if !slices.Equal(c.fixed, want) || c.payload != "usr/libexec/tool/tool" || !slices.Equal(c.units, []string{"tool.service"}) {
		t.Fatalf("parsed %+v", c)
	}
	// Output of the osimage/live melange pipeline.
	generated := `{"payload":"usr/libexec/docker-cli-compose/docker-compose","configs":[],"fixed":["usr/libexec/docker/cli-plugins/docker-compose"],"units":[],"check":["--help"],"probe":""}`
	if _, err := parseManifest("docker-cli-compose", []byte(generated)); err != nil {
		t.Fatal(err)
	}
	generated = `{"payload":"usr/libexec/docker-engine/dockerd","helpers":["usr/libexec/docker-engine/docker-proxy"],"configs":[],"fixed":["usr/bin/dockerd","usr/bin/docker-proxy"],"units":["docker.socket","docker.service"],"check":["--version"],"probe":""}`
	if _, err := parseManifest("docker-engine", []byte(generated)); err != nil {
		t.Fatal(err)
	}
	multi, err := parseManifest("tool", []byte(`{"payload":"usr/libexec/tool/tool","helpers":["usr/libexec/tool/tool-helper"]}`))
	if err != nil || !slices.Equal(multi.helpers, []string{"usr/libexec/tool/tool-helper"}) {
		t.Fatalf("parsed %+v, %v", multi, err)
	}
	sock, err := parseManifest("tool", []byte(`{"payload":"usr/libexec/tool/tool","units":["tool.socket","tool.service"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(sock.metaPaths(), "usr/lib/systemd/system/tool.socket") {
		t.Fatalf("socket unit not kept with the release: %v", sock.metaPaths())
	}
	for _, bad := range []string{
		`{"payload":"usr/libexec/tool/tool","units":["tool.timer"]}`,
		`{"payload":"usr/libexec/tool/tool","helpers":["etc/tool-helper"]}`,
		`{"payload":"usr/libexec/tool/tool","helpers":["usr/bin/tool"]}`,
		`{"payload":"usr/libexec/tool/tool","helpers":["usr/libexec/tool/x"],"configs":["etc/x"]}`,
		`{}`,
		`{"payload":"/usr/libexec/tool/tool"}`,
		`{"payload":"usr/../etc/tool"}`,
		`{"payload":"etc/tool"}`,
		`{"payload":"usr/libexec/tool/tool","configs":["etc/tool/tool"]}`,
		`{"payload":"usr/libexec/tool/tool","fixed":["../x"]}`,
		`{"payload":"usr/libexec/tool/tool","levels":["../x"]}`,
		`{"payload":"usr/libexec/tool/tool","deferred":["/x"]}`,
		`{"payload":"usr/libexec/tool/tool","units":["../tool.service"]}`,
		`{"payload":"usr/libexec/tool/tool","probe":"tool probe"}`,
		`{"payload":"usr/libexec/tool/tool","probe":" "}`,
		`{"payload":"usr/libexec/tool/tool","probe":"unix:tool.sock"}`,
		`{"payload":"usr/libexec/tool/tool","extra":true}`,
	} {
		if _, err := parseManifest("tool", []byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestComponentsFromManifests(t *testing.T) {
	dir := t.TempDir()
	old := hostManifests
	hostManifests = dir
	t.Cleanup(func() { hostManifests = old })
	if names() != "none installed" {
		t.Fatalf("names %q", names())
	}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("b.json", `{"payload":"usr/libexec/b/b"}`)
	write("a.json", `{"payload":"usr/libexec/a/a"}`)
	write("bad.json", `{}`)
	write("notes.txt", ``)
	cs, err := components()
	if err == nil || len(cs) != 2 || cs[0].name != "a" || cs[1].name != "b" {
		t.Fatalf("components %+v, %v", cs, err)
	}
	if _, err := lookup("../a"); err == nil {
		t.Fatal("looked up a path")
	}
	if _, err := lookup("missing"); err == nil {
		t.Fatal("looked up a missing manifest")
	}
}

func TestProbes(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer ok.Close()
	fail := httptest.NewServer(http.NotFoundHandler())
	defer fail.Close()
	sock := filepath.Join(t.TempDir(), "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	script := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntest \"$*\" = \"live unit.service 1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		probe string
		ok    bool
	}{
		{"", true},
		{ok.URL, true},
		{fail.URL, false},
		{"unix:" + sock, true},
		{"unix:" + sock + ".missing", false},
		{script + " live", true},
		{script + " other", false},
		{"/bin/true", true},
		{"/bin/false", false},
	} {
		err := component{probe: test.probe}.probeUnit("unit.service", "1")
		if (err == nil) != test.ok {
			t.Errorf("%q: %v", test.probe, err)
		}
	}
}

func TestParseConfigsOnlyManifest(t *testing.T) {
	generated := `{"payload":"","configs":["usr/libexec/vector-config-journald/journald.yaml","usr/libexec/vector-config-journald/extra.yaml"],"fixed":[],"units":["vector-journald.service"],"check":[],"probe":""}`
	c, err := parseManifest("vector-config-journald", []byte(generated))
	if err != nil {
		t.Fatal(err)
	}
	if c.exe || c.payload != "usr/libexec/vector-config-journald/journald.yaml" || !slices.Equal(c.configs, []string{"usr/libexec/vector-config-journald/extra.yaml"}) {
		t.Fatalf("parsed %+v", c)
	}
	exe, err := parseManifest("tool", []byte(`{"payload":"usr/libexec/tool/tool"}`))
	if err != nil || !exe.exe {
		t.Fatalf("parsed %+v, %v", exe, err)
	}
	for _, bad := range []string{
		`{"configs":[]}`,
		`{"configs":["usr/libexec/x/a.yaml"],"check":["--help"]}`,
		`{"configs":["usr/libexec/x/a.yaml"],"helpers":["usr/libexec/x/h"]}`,
		`{"configs":["etc/x/a.yaml"]}`,
	} {
		if _, err := parseManifest("x", []byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
