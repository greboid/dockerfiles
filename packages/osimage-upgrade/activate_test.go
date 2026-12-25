package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// liveHost fakes a booted image, a staged image and systemd for a
// configs-only component, whose units are only probed.
type liveHost struct {
	t      *testing.T
	root   string
	staged map[string]string
	calls  []string
	// failStart makes the next start fail.
	failStart bool
	oneshot   bool
}

const (
	toolConf     = "usr/libexec/tool/tool.yaml"
	toolUnit     = "usr/lib/systemd/system/tool.service"
	toolLevels   = "usr/libexec/tool/levels"
	toolDropIn   = "usr/lib/systemd/system/docker.service.d/tool.conf"
	toolManifest = manifestDir + "/tool.json"
)

func swap[T any](t *testing.T, p *T, v T) {
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func newLiveHost(t *testing.T) *liveHost {
	dir := t.TempDir()
	h := &liveHost{t: t, root: filepath.Join(dir, "host"), staged: map[string]string{}}
	swap(t, &hostRoot, h.root)
	swap(t, &hostManifests, filepath.Join(h.root, manifestDir))
	swap(t, &runRoot, filepath.Join(dir, "run"))
	swap(t, &cacheRoot, filepath.Join(dir, "cache"))
	swap(t, &liveUnits, filepath.Join(dir, "units"))
	swap(t, &marker, filepath.Join(dir, "marker"))
	swap(t, &finalized, filepath.Join(dir, "finalized"))
	swap(t, &stagedFile, func(_, p string, out io.Writer) error {
		s, ok := h.staged[p]
		if !ok {
			return fmt.Errorf("staged %s missing", p)
		}
		_, err := io.WriteString(out, s)
		return err
	})
	swap(t, &reload, func() error {
		h.calls = append(h.calls, "daemon-reload")
		return nil
	})
	swap(t, &job, func(kind, unit string) error {
		h.calls = append(h.calls, kind+" "+unit)
		if kind == "start" && h.failStart {
			h.failStart = false
			return errors.New("start failed")
		}
		return nil
	})
	swap(t, &inspect, func(string) (unitState, error) {
		if h.oneshot {
			return unitState{active: "active", result: "success", pid: "0", kind: "oneshot"}, nil
		}
		return unitState{active: "active", result: "success", pid: "self"}, nil
	})
	id := fmt.Sprintf(`{"depl_id":"%s","finalization_locked":false}`, strings.Repeat("a", 128))
	h.write(marker, id)
	h.write(finalized, id)
	for p, s := range map[string]string{
		installed:    "P:tool\nV:1\nA:x86_64\nD:certs\n\nP:certs\nV:1\n",
		toolManifest: `{"configs":["` + toolConf + `"],"levels":["` + toolLevels + `"],"deferred":["` + toolDropIn + `"],"units":["tool.service"]}`,
		toolConf:     "one", toolUnit: "unit one", toolLevels: "protocol=1\nstate=5\n", toolDropIn: "drop-in one",
	} {
		h.write(hostPath(p), s)
		h.staged[p] = s
	}
	return h
}

func (h *liveHost) write(p, s string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *liveHost) stage(version string, files map[string]string) {
	h.staged[installed] = "P:tool\nV:" + version + "\nA:x86_64\nD:certs\n\nP:certs\nV:2\n"
	maps.Copy(h.staged, files)
}

func (h *liveHost) activate() error {
	h.t.Helper()
	h.calls = nil
	c, err := lookup("tool")
	if err != nil {
		h.t.Fatal(err)
	}
	return c.activate()
}

func (h *liveHost) liveUnit() string {
	b, err := os.ReadFile(filepath.Join(liveUnits, "tool.service"))
	if err != nil {
		return ""
	}
	return string(b)
}

func (h *liveHost) config() string {
	b, _ := os.ReadFile(filepath.Join(runRoot, "tool/dir/tool.yaml"))
	return string(b)
}

func TestActivateInstallsChangedUnits(t *testing.T) {
	h := newLiveHost(t)
	h.stage("2", map[string]string{toolConf: "two", toolUnit: "unit two", toolLevels: "protocol=1\nstate=6\n", toolDropIn: "drop-in two"})
	if err := h.activate(); err != nil {
		t.Fatal(err)
	}
	if h.config() != "two" || h.liveUnit() != "unit two" {
		t.Fatalf("config %q, unit %q", h.config(), h.liveUnit())
	}
	if want := []string{"stop tool.service", "daemon-reload", "start tool.service"}; !slices.Equal(h.calls, want) {
		t.Fatalf("calls %q", h.calls)
	}

	// A later release with the booted unit needs no override.
	h.stage("3", map[string]string{toolConf: "three", toolUnit: "unit one"})
	if err := h.activate(); err != nil {
		t.Fatal(err)
	}
	if h.config() != "three" || h.liveUnit() != "" {
		t.Fatalf("config %q, unit %q", h.config(), h.liveUnit())
	}
}

func TestActivateOneshot(t *testing.T) {
	h := newLiveHost(t)
	h.oneshot = true
	h.stage("2", map[string]string{toolConf: "two"})
	if err := h.activate(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"stop tool.service", "daemon-reload", "start tool.service"}; h.config() != "two" || !slices.Equal(h.calls, want) {
		t.Fatalf("config %q, calls %q", h.config(), h.calls)
	}
	h.stage("3", map[string]string{toolConf: "three"})
	h.failStart = true
	if err := h.activate(); err == nil || h.config() != "two" {
		t.Fatalf("error %v, config %q", err, h.config())
	}
}

func TestActivateUnitOnlyChange(t *testing.T) {
	h := newLiveHost(t)
	h.stage("2", map[string]string{toolUnit: "unit two"})
	if err := h.activate(); err != nil {
		t.Fatal(err)
	}
	if h.liveUnit() != "unit two" {
		t.Fatalf("unit %q", h.liveUnit())
	}
}

func TestActivateIdenticalFilesDoesNotRestart(t *testing.T) {
	h := newLiveHost(t)
	h.stage("2", nil)
	if err := h.activate(); err != nil {
		t.Fatal(err)
	}
	if len(h.calls) != 0 {
		t.Fatalf("calls %q", h.calls)
	}
}

func TestFailedActivationRestoresUnits(t *testing.T) {
	h := newLiveHost(t)
	h.stage("2", map[string]string{toolConf: "two", toolUnit: "unit two", toolLevels: "protocol=1\nstate=6\n"})
	h.failStart = true
	err := h.activate()
	if err == nil || !strings.Contains(err.Error(), "state 5 → 6") {
		t.Fatalf("error %v", err)
	}
	if h.config() != "one" || h.liveUnit() != "" {
		t.Fatalf("config %q, unit %q", h.config(), h.liveUnit())
	}

	// Rolling back to a live release restores that release's units.
	if err := h.activate(); err != nil {
		t.Fatal(err)
	}
	h.stage("3", map[string]string{toolConf: "three", toolUnit: "unit three"})
	h.failStart = true
	if err := h.activate(); err == nil {
		t.Fatal("activation succeeded")
	}
	if h.config() != "two" || h.liveUnit() != "unit two" {
		t.Fatalf("config %q, unit %q", h.config(), h.liveUnit())
	}
}

func TestActivateUsesStagedManifest(t *testing.T) {
	h := newLiveHost(t)
	probe := filepath.Join(t.TempDir(), "probe")
	ran := probe + ".ran"
	h.write(probe, "#!/bin/sh\ntouch "+ran+"\n")
	if err := os.Chmod(probe, 0o755); err != nil {
		t.Fatal(err)
	}
	h.stage("2", map[string]string{toolManifest: strings.Replace(h.staged[toolManifest], "{", `{"probe":"`+probe+`",`, 1)})
	if err := h.activate(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ran); err != nil {
		t.Fatal("staged probe did not run")
	}
}

func TestActivateRefuses(t *testing.T) {
	edit := func(old, new string) func(*liveHost) {
		return func(h *liveHost) {
			h.stage("2", map[string]string{toolManifest: strings.Replace(h.staged[toolManifest], old, new, 1)})
		}
	}
	for name, stage := range map[string]func(*liveHost){
		"unknown manifest field": edit("{", `{"future":true,`),
		"added unit":             edit(`"tool.service"`, `"tool.service","extra.service"`),
		"added config":           edit(`"`+toolConf+`"`, `"`+toolConf+`","etc/extra"`),
		"fixed path not on host": func(h *liveHost) {
			edit("{", `{"fixed":["usr/bin/new"],`)(h)
			h.staged["usr/bin/new"] = "launcher"
		},
		"lower level":   func(h *liveHost) { h.stage("2", map[string]string{toolLevels: "protocol=1\nstate=4\n"}) },
		"missing level": func(h *liveHost) { h.stage("2", map[string]string{toolLevels: "protocol=1\n"}) },
		"foreign unit": func(h *liveHost) {
			h.stage("2", map[string]string{toolConf: "two"})
			h.write(filepath.Join(liveUnits, "tool.service"), "local")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newLiveHost(t)
			stage(h)
			err := h.activate()
			if _, ok := errors.AsType[ineligibleError](err); !ok {
				t.Fatalf("error %v", err)
			}
			if len(h.calls) != 0 {
				t.Fatalf("calls %q", h.calls)
			}
		})
	}
}

func TestLevelsCompareWithActiveRelease(t *testing.T) {
	h := newLiveHost(t)
	h.stage("2", map[string]string{toolConf: "two", toolLevels: "protocol=1\nstate=6\n"})
	if err := h.activate(); err != nil {
		t.Fatal(err)
	}
	h.stage("3", map[string]string{toolConf: "three", toolLevels: "protocol=1\nstate=5\n"})
	if err := h.activate(); err == nil || !strings.Contains(err.Error(), "lowers state from 6") {
		t.Fatalf("error %v", err)
	}
}
