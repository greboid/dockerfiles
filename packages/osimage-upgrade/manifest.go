package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Written by the osimage/live melange pipeline.
const manifestDir = "usr/share/osimage-upgrade/live"

var hostManifests = "/" + manifestDir

type manifest struct {
	Payload string   `json:"payload,omitempty"`
	Helpers []string `json:"helpers"`
	Configs []string `json:"configs"`
	Fixed   []string `json:"fixed"`
	// Levels and Deferred are omitted when empty.
	Levels   []string `json:"levels"`
	Deferred []string `json:"deferred"`
	Units    []string `json:"units"`
	Check    []string `json:"check"`
	Probe    string   `json:"probe"`
}

var (
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]*$`)
	unitPattern = regexp.MustCompile(`^[A-Za-z0-9:_.@-]+\.(service|socket)$`)
)

func imagePath(p string) bool {
	return p != "" && !path.IsAbs(p) && path.Clean(p) == p && p != ".." && !strings.HasPrefix(p, "../")
}

func parseManifest(name string, b []byte) (component, error) {
	var m manifest
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return component{}, fmt.Errorf("%s manifest: %w", name, err)
	}
	invalid := func(what string) (component, error) {
		return component{}, fmt.Errorf("%s manifest: invalid %s", name, what)
	}
	exe := m.Payload != ""
	if !exe {
		// Configs-only: the first config stands in for the payload.
		if len(m.Configs) == 0 || len(m.Helpers) > 0 || len(m.Check) > 0 {
			return invalid("configs-only component")
		}
		m.Payload, m.Configs = m.Configs[0], m.Configs[1:]
	}
	if !imagePath(m.Payload) || !strings.HasPrefix(m.Payload, "usr/") {
		return invalid("payload")
	}
	// Helpers and configs are stored beside the executable under their base names.
	seen := map[string]bool{path.Base(m.Payload): true}
	for _, p := range m.Helpers {
		if !imagePath(p) || !strings.HasPrefix(p, "usr/") || seen[path.Base(p)] {
			return invalid("helper " + p)
		}
		seen[path.Base(p)] = true
	}
	for _, p := range m.Configs {
		if !imagePath(p) || seen[path.Base(p)] {
			return invalid("config " + p)
		}
		seen[path.Base(p)] = true
	}
	for _, p := range slices.Concat(m.Fixed, m.Levels, m.Deferred) {
		if !imagePath(p) {
			return invalid("path " + p)
		}
	}
	for _, u := range m.Units {
		if !unitPattern.MatchString(u) {
			return invalid("unit " + u)
		}
	}
	if err := validProbe(m.Probe); err != nil {
		return invalid("probe: " + err.Error())
	}
	return component{
		name:     name,
		exe:      exe,
		payload:  m.Payload,
		helpers:  m.Helpers,
		configs:  m.Configs,
		fixed:    m.Fixed,
		levels:   m.Levels,
		deferred: m.Deferred,
		units:    m.Units,
		check:    m.Check,
		probe:    m.Probe,
	}, nil
}

// lookup reads the manifest of the booted image.
func lookup(name string) (component, error) {
	if !namePattern.MatchString(name) {
		return component{}, fmt.Errorf("invalid package name %q", name)
	}
	b, err := os.ReadFile(filepath.Join(hostManifests, name+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return component{}, fmt.Errorf("%s does not support live updates on the booted image", name)
	}
	if err != nil {
		return component{}, err
	}
	return parseManifest(name, b)
}

// components returns every valid component of the booted image, and an error
// describing any invalid manifests.
func components() ([]component, error) {
	entries, err := os.ReadDir(hostManifests)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []component
	var errs []error
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		c, err := lookup(name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, c)
	}
	return out, errors.Join(errs...)
}

func names() string {
	cs, _ := components()
	var out []string
	for _, c := range cs {
		out = append(out, c.name)
	}
	if len(out) == 0 {
		return "none installed"
	}
	return strings.Join(out, ", ")
}

// A probe is an http(s) URL answering 200, unix:PATH accepting connections,
// or an absolute command run with the unit and main PID appended.
func validProbe(p string) error {
	switch {
	case p == "":
		return nil
	case strings.HasPrefix(p, "http://"), strings.HasPrefix(p, "https://"):
		_, err := url.Parse(p)
		return err
	case strings.HasPrefix(p, "unix:"):
		if !filepath.IsAbs(p[len("unix:"):]) {
			return errors.New("socket path must be absolute")
		}
		return nil
	case strings.TrimSpace(p) != p:
		return errors.New("surrounding whitespace")
	case filepath.IsAbs(strings.Fields(p)[0]):
		return nil
	}
	return errors.New("command must be absolute")
}

func (c component) probeUnit(unit, pid string) error {
	switch {
	case c.probe == "":
		return nil
	case strings.HasPrefix(c.probe, "http://"), strings.HasPrefix(c.probe, "https://"):
		client := http.Client{Timeout: 2 * time.Second}
		res, err := client.Get(c.probe)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %s", c.probe, res.Status)
		}
		return nil
	case strings.HasPrefix(c.probe, "unix:"):
		conn, err := net.DialTimeout("unix", c.probe[len("unix:"):], time.Second)
		if err != nil {
			return err
		}
		return conn.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	f := strings.Fields(c.probe)
	out, err := exec.CommandContext(ctx, f[0], append(f[1:], unit, pid)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", f[0], err, bytes.TrimSpace(out))
	}
	return nil
}
