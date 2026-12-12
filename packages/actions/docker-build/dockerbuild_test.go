package dockerbuild

import (
	"slices"
	"testing"
)

func TestDaemonPushArgs(t *testing.T) {
	got := daemonPushArgs("example:test")
	want := []string{"push", "--format", "v2s2", "example:test", "docker-daemon:example:test"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
