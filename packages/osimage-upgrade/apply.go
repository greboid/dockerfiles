package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A package installing deferredDir/NAME only affects the next boot, which
// enters the staged deployment, so its changes need no reboot now.
const deferredDir = "usr/share/osimage-upgrade/deferred"

// deferredPackages can wait like marked packages: nothing keeps them running,
// and those from Alpine cannot ship a marker.
var deferredPackages = []string{"bootc", "git", "nano", "skopeo"}

func deferred(name string, p apk) bool {
	return slices.Contains(deferredPackages, name) || strings.Contains("\n"+p.files, "\nF:"+deferredDir+"\nR:"+name+"\n")
}

// imageFiles are image-level files outside any APK (apko accounts) that only
// take effect on reboot.
var imageFiles = []string{"etc/passwd", "etc/group"}

var cmdline = "/proc/cmdline"

func bootedDeployment() (string, error) {
	b, err := os.ReadFile(cmdline)
	if err != nil {
		return "", err
	}
	for f := range strings.FieldsSeq(string(b)) {
		v, ok := strings.CutPrefix(f, "composefs.digest=")
		if !ok {
			continue
		}
		_, id, _ := strings.Cut(v, ":")
		if digestPattern.MatchString(id) {
			return id, nil
		}
	}
	return "", errors.New("booted composefs digest not found in kernel command line")
}

// rebootReason describes the first package change between the booted and
// staged images that is not covered by a live component, or "" if none.
// pending reports whether a deferred package changed.
func rebootReason(stagedDB, hostDB []byte, live map[string]bool) (reason string, pending bool) {
	staged, host := packages(stagedDB), packages(hostDB)
	names := map[string]bool{}
	for n := range staged {
		names[n] = true
	}
	for n := range host {
		names[n] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	slices.Sort(sorted)
	for _, n := range sorted {
		s, inStaged := staged[n]
		h, inHost := host[n]
		switch {
		case !inStaged:
			return fmt.Sprintf("%s removed", n), pending
		case !inHost:
			return fmt.Sprintf("%s added", n), pending
		case s.version == h.version && s.checksum == h.checksum:
		case sameFiles(s, h):
		case deferred(n, s) && deferred(n, h):
			pending = true
		case !live[n]:
			return fmt.Sprintf("%s %s → %s", n, h.version, s.version), pending
		}
	}
	return "", pending
}

// Deferred changes reboot once they have waited this long, so boot-only
// fixes still arrive when nothing else forces a reboot.
const maxDeferral = 7 * 24 * time.Hour

var deferredSince = filepath.Join(cacheRoot, "deferred-since")

// deferralExpired records when deferred changes were first seen pending and
// reports whether they have waited longer than maxDeferral.
func deferralExpired(pending bool, now time.Time) (bool, error) {
	if !pending {
		err := os.Remove(deferredSince)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return false, err
	}
	b, err := os.ReadFile(deferredSince)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(deferredSince), 0o755); err != nil {
			return false, err
		}
		return false, os.WriteFile(deferredSince, []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o644)
	}
	if err != nil {
		return false, err
	}
	since, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	if err != nil {
		return false, fmt.Errorf("%s: %w", deferredSince, err)
	}
	return now.Sub(since) > maxDeferral, nil
}

// sameFiles reports whether a rebuilt package installs identical files;
// apko runs no package scripts, so the files are its whole effect.
func sameFiles(a, b apk) bool {
	return a.verifiable && b.verifiable && a.files == b.files
}

// applyLive activates the staged deployment's changes without rebooting.
// It returns why a reboot is needed instead, or "" when the changes are live.
func applyLive(id string) string {
	cs, err := components()
	if err != nil {
		return err.Error()
	}
	live := map[string]bool{}
	for _, c := range cs {
		live[c.name] = true
	}
	var db bytes.Buffer
	if err := stagedFile(id, installed, &db); err != nil {
		return err.Error()
	}
	host, err := os.ReadFile(hostPath(installed))
	if err != nil {
		return err.Error()
	}
	reason, pending := rebootReason(db.Bytes(), host, live)
	if reason != "" {
		return reason
	}
	expired, err := deferralExpired(pending, time.Now())
	if err != nil {
		return err.Error()
	}
	if expired {
		return "deferred boot changes pending for more than " + maxDeferral.String()
	}
	booted, err := bootedDeployment()
	if err != nil {
		return err.Error()
	}
	for _, p := range imageFiles {
		var a, b bytes.Buffer
		if err := stagedFile(booted, p, &a); err != nil {
			return err.Error()
		}
		if err := stagedFile(id, p, &b); err != nil {
			return err.Error()
		}
		if !bytes.Equal(a.Bytes(), b.Bytes()) {
			return p + " changed"
		}
	}
	// Components without changes return early, as do ones already active.
	for _, c := range cs {
		if err := runActivate(c); err != nil {
			return fmt.Sprintf("live %s update failed: %v", c.name, err)
		}
	}
	return ""
}
