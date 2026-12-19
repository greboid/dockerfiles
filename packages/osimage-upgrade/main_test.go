package main

import (
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	for _, test := range []struct {
		args, bootc                []string
		apply, reboot, passthrough bool
		help                       bool
	}{
		{args: nil},
		{args: []string{"--apply"}, apply: true},
		{args: []string{"--apply", "--quiet"}, bootc: []string{"--quiet"}, apply: true},
		{args: []string{"--reboot"}, reboot: true},
		{args: []string{"--check"}, bootc: []string{"--check"}, passthrough: true},
		{args: []string{"--apply", "--download-only", "-q"}, bootc: []string{"--download-only", "-q", "--apply"}, apply: true, passthrough: true},
		{args: []string{"--quiet", "--help"}, help: true},
	} {
		o, help := parse(test.args)
		if help != test.help {
			t.Errorf("%v: help %v", test.args, help)
			continue
		}
		if help {
			continue
		}
		if o.apply != test.apply || o.reboot != test.reboot || o.passthrough != test.passthrough || !slices.Equal(o.bootc, test.bootc) {
			t.Errorf("%v: got %+v", test.args, o)
		}
	}
}

func TestDetachable(t *testing.T) {
	for _, test := range []struct {
		args     []string
		detached bool
		want     string
	}{
		{args: []string{"--live", "tailscale"}, want: "osimage-upgrade-live-tailscale"},
		{args: []string{"--live", "tailscale"}, detached: true},
		{args: []string{"--live"}, want: "osimage-upgrade-live"},
		{args: []string{"--live"}, detached: true},
		{args: []string{"--live", "a", "b"}, want: "osimage-upgrade-live"},
		{args: []string{"--live", "a", "../x"}},
		{args: []string{"--live", "a", "--apply"}},
		{args: []string{"--live", "../x"}},
		{args: []string{"--apply"}, want: "osimage-upgrade-apply"},
		{args: []string{"--apply", "--quiet"}, want: "osimage-upgrade-apply"},
		{args: []string{"--apply"}, detached: true},
		{args: []string{"--apply", "--check"}},
		{args: []string{"--reboot"}},
		{args: []string{"--scheduled"}},
	} {
		if test.detached {
			t.Setenv(detachedEnv, "1")
		} else {
			t.Setenv(detachedEnv, "")
		}
		if unit, ok := detachable(test.args); unit != test.want || ok != (test.want != "") {
			t.Errorf("%v detached=%v: got %q %v", test.args, test.detached, unit, ok)
		}
	}
	args := detachArgs("/usr/bin/osimage-upgrade", "osimage-upgrade-live-tailscale", []string{"--live", "tailscale"})
	if !slices.Contains(args, "--unit=osimage-upgrade-live-tailscale") || !slices.Equal(args[len(args)-4:], []string{"--", "/usr/bin/osimage-upgrade", "--live", "tailscale"}) {
		t.Errorf("detachArgs: %v", args)
	}
}
