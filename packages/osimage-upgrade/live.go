package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tests change these.
var (
	runRoot   = "/run/osimage-upgrade"
	cacheRoot = "/var/lib/osimage-upgrade"
	hostRoot  = "/"
	// liveUnits overrides the units in usr/lib and is empty after a reboot.
	liveUnits = "/run/systemd/system"
	marker    = "/run/composefs/staged-deployment"
	finalized = "/run/osimage-upgrade.finalized"
)

const (
	installed = "usr/lib/apk/db/installed"
	reader    = "/usr/libexec/osimage-composefs-read"
	unitDir   = "usr/lib/systemd/system"
	// metaDir holds a live release's manifest, units and levels, at their
	// image paths, beside its executable.
	metaDir = ".image"
)

func hostPath(p string) string { return filepath.Join(hostRoot, p) }

// component describes a package whose executable or configs can be replaced
// from the staged image without rebooting.
type component struct {
	name    string   // APK package; also names the run and cache directories
	exe     bool     // false for a configs-only component, whose payload is its first config
	payload string   // image path of the executable the launcher falls back to
	helpers []string // image paths of further executables run from beside it
	configs []string // image paths copied next to the live executable
	fixed   []string // image paths that must match the booted image
	levels  []string // image paths of key=integer files that must not go down
	// deferred lists image paths whose changes can wait for the next reboot.
	deferred []string
	units    []string // start order; see stopOrder
	check    []string // candidate preflight arguments; {dir} is its directory
	probe    string   // see validProbe
}

func (c component) run() string     { return filepath.Join(runRoot, c.name) }
func (c component) cache() string   { return filepath.Join(cacheRoot, c.name) }
func (c component) journal() string { return filepath.Join(c.run(), "transaction") }
func (c component) builtin() string { return hostPath(c.payload) }

var digestPattern = regexp.MustCompile("^[0-9a-f]{128}$")

func staged() (string, error) {
	b, err := os.ReadFile(marker)
	if err != nil {
		return "", fmt.Errorf("read staged deployment: %w", err)
	}
	f, err := os.ReadFile(finalized)
	if err != nil || !bytes.Equal(b, f) {
		return "", errors.New("stage and finalize the deployment with osimage-upgrade first")
	}
	var m struct {
		ID     string `json:"depl_id"`
		Locked *bool  `json:"finalization_locked"`
	}
	if err = json.Unmarshal(b, &m); err != nil || !digestPattern.MatchString(m.ID) || m.Locked == nil || *m.Locked {
		return "", errors.New("invalid or download-only staged deployment")
	}
	return m.ID, nil
}

type apk struct {
	version, arch, deps, checksum string
	provides                      []string // names without versions
	files                         string   // F, M, R, a and Z lines
	verifiable                    bool     // every file has a checksum
}

func packages(b []byte) map[string]apk {
	all := map[string]apk{}
	for record := range strings.SplitSeq(string(b), "\n\n") {
		var name string
		p := apk{verifiable: true}
		pending, inVar := false, false
		for line := range strings.SplitSeq(record, "\n") {
			if len(line) < 2 {
				continue
			}
			switch line[:2] {
			case "P:":
				name = line[2:]
			case "V:":
				p.version = line[2:]
			case "A:":
				p.arch = line[2:]
			case "D:":
				p.deps = line[2:]
			case "C:":
				p.checksum = line[2:]
			case "F:":
				// bootc seeds /var only at install, so its contents (such as
				// per-build SBOMs) never reach a running host.
				dir := line[2:]
				inVar = dir == "var" || strings.HasPrefix(dir, "var/")
				if !inVar {
					p.files += line + "\n"
				}
			case "M:", "a:":
				if !inVar {
					p.files += line + "\n"
				}
			case "R:":
				if inVar {
					continue
				}
				if pending {
					p.verifiable = false
				}
				pending = true
				p.files += line + "\n"
			case "Z:":
				if inVar {
					continue
				}
				pending = false
				p.files += line + "\n"
			case "p:":
				for v := range strings.FieldsSeq(line[2:]) {
					name, _, _ := strings.Cut(v, "=")
					p.provides = append(p.provides, name)
				}
			}
		}
		if pending {
			p.verifiable = false
		}
		if name != "" {
			all[name] = p
		}
	}
	return all
}

func compatible(name string, db, hostDB []byte) (string, error) {
	target, host := packages(db)[name], packages(hostDB)
	if target.version == "" || target.arch != "x86_64" || host[name].arch != target.arch {
		return "", fmt.Errorf("missing or incompatible %s APK metadata", name)
	}
	provided := map[string]bool{}
	for _, p := range host {
		for _, v := range p.provides {
			provided[v] = true
		}
	}
	for dep := range strings.FieldsSeq(target.deps) {
		dname, version, ok := strings.Cut(dep, "=")
		// Unversioned virtual deps (so:, cmd:, pc:) only need a host provider;
		// a soname fixes the ABI. So do unversioned package deps, as the package
		// declares that any version will do.
		if !ok && !strings.ContainsAny(dep, "<>~!") {
			if !provided[dep] && host[dep].version == "" {
				return "", fmt.Errorf("staged %s requires %s, not provided by the booted host", name, dep)
			}
			continue
		}
		if !ok || version == "" || host[dname].version != version {
			return "", fmt.Errorf("staged %s requires %s, booted host has %s=%s", name, dep, dname, host[dname].version)
		}
	}
	return target.version, nil
}

// stagedFile is replaced by tests.
var stagedFile = func(id, p string, out io.Writer) error {
	c := exec.Command(reader, id, p)
	c.Stdout = out
	c.Stderr = os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("read staged %s: %w", p, err)
	}
	return nil
}

// meta returns where the release run from bin keeps image path p. Releases
// cached by earlier updaters have no metadata, as theirs matched the booted image.
func (c component) meta(bin, p string) string {
	if c.hasMeta(bin) {
		return filepath.Join(filepath.Dir(bin), metaDir, p)
	}
	return hostPath(p)
}

func (c component) hasMeta(bin string) bool {
	if bin == c.builtin() {
		return false
	}
	_, err := os.Stat(filepath.Join(filepath.Dir(bin), metaDir))
	return err == nil
}

// at returns the component as described by the release run from bin.
func (c component) at(bin string) (component, error) {
	if !c.hasMeta(bin) {
		return c, nil
	}
	b, err := os.ReadFile(c.meta(bin, c.manifest()))
	if err != nil {
		return component{}, err
	}
	return parseManifest(c.name, b)
}

func (c component) manifest() string { return path.Join(manifestDir, c.name+".json") }

func (c component) metaPaths() []string {
	out := []string{c.manifest()}
	for _, u := range c.units {
		out = append(out, path.Join(unitDir, u))
	}
	return append(out, c.levels...)
}

// generation identifies an executable together with its helpers, configs and metadata.
func (c component) generation(bin string) (string, error) {
	h := sha256.New()
	files := append(append([]string{bin}, c.helpersFor(bin)...), c.configsFor(bin)...)
	for i, p := range files {
		sum, err := fileHash(p)
		if err != nil {
			return "", err
		}
		name := path.Base(c.payload)
		if i > 0 {
			name = filepath.Base(p)
		}
		fmt.Fprintf(h, "%s\x00%s\n", name, sum)
	}
	if bin == c.builtin() || c.hasMeta(bin) {
		r, err := c.at(bin)
		if err != nil {
			return "", err
		}
		for _, p := range r.metaPaths() {
			sum, err := fileHash(c.meta(bin, p))
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "%s\x00%s\n", p, sum)
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// beside returns where the image paths used with bin are stored.
func (c component) beside(bin string, paths []string) []string {
	var out []string
	for _, p := range paths {
		if bin == c.builtin() {
			out = append(out, hostPath(p))
		} else {
			out = append(out, filepath.Join(filepath.Dir(bin), path.Base(p)))
		}
	}
	return out
}

func (c component) configsFor(bin string) []string { return c.beside(bin, c.configs) }
func (c component) helpersFor(bin string) []string { return c.beside(bin, c.helpers) }

type release struct {
	Path, Version, Deployment string
	// raised lists the levels higher than the active release's.
	raised []string
}

var errCurrent = errors.New("already active")

// ineligibleError reports that the staged version cannot run on the booted
// image and needs a reboot.
type ineligibleError struct{ error }

// activeVersion returns the APK version of the selected executable, or "" when
// unknown, in which case the staged files are compared instead.
func (c component) activeVersion(hostDB []byte) string {
	cur, err := c.current()
	if err != nil {
		return ""
	}
	if cur == c.builtin() {
		return packages(hostDB)[c.name].version
	}
	b, err := os.ReadFile(c.run() + "/release")
	var r release
	if err != nil || json.Unmarshal(b, &r) != nil || r.Path != cur {
		return ""
	}
	return r.Version
}

func (c component) prepare(id string) (release, error) {
	var db bytes.Buffer
	if err := stagedFile(id, installed, &db); err != nil {
		return release{}, err
	}
	host, err := os.ReadFile(hostPath(installed))
	if err != nil {
		return release{}, err
	}
	if active := c.activeVersion(host); active != "" && active == packages(db.Bytes())[c.name].version {
		fmt.Printf("%s %s already active; no live update needed\n", c.name, active)
		return release{}, errCurrent
	}
	version, err := compatible(c.name, db.Bytes(), host)
	if err != nil {
		return release{}, ineligibleError{err}
	}
	var manifest bytes.Buffer
	if err := stagedFile(id, c.manifest(), &manifest); err != nil {
		return release{}, err
	}
	next, err := parseManifest(c.name, manifest.Bytes())
	if err != nil {
		return release{}, ineligibleError{fmt.Errorf("staged %w", err)}
	}
	if err := c.sameLayout(next); err != nil {
		return release{}, ineligibleError{err}
	}
	for _, p := range next.fixed {
		same, err := matchesHost(id, p)
		if err != nil {
			return release{}, err
		}
		if !same {
			return release{}, ineligibleError{fmt.Errorf("%s differs from the booted image; reboot required", p)}
		}
	}
	for _, p := range next.deferred {
		same, err := matchesHost(id, p)
		if err != nil {
			return release{}, err
		}
		if !same {
			fmt.Fprintf(os.Stderr, "warning: %s changed; the change takes effect at the next reboot\n", p)
		}
	}
	active, err := c.current()
	if err != nil {
		return release{}, err
	}
	raised, err := c.compareLevels(id, next, active)
	if err != nil {
		return release{}, err
	}
	if err := c.ownsUnits(active); err != nil {
		return release{}, err
	}
	tmp, err := os.MkdirTemp(c.cache(), ".candidate-")
	if err != nil {
		return release{}, err
	}
	defer os.RemoveAll(tmp)
	if err := os.Chmod(tmp, 0o755); err != nil {
		return release{}, err
	}
	copyTo := func(p, dest string, mode os.FileMode) (string, error) {
		f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return "", err
		}
		err = stagedFile(id, p, f)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		return dest, err
	}
	copyFile := func(p string, mode os.FileMode) (string, error) {
		return copyTo(p, filepath.Join(tmp, path.Base(p)), mode)
	}
	mode := os.FileMode(0o644)
	if c.exe {
		mode = 0o755
	}
	bin, err := copyFile(c.payload, mode)
	if err != nil {
		return release{}, err
	}
	for _, p := range c.helpers {
		if _, err := copyFile(p, 0o755); err != nil {
			return release{}, err
		}
	}
	for _, p := range c.configs {
		if _, err := copyFile(p, 0o644); err != nil {
			return release{}, err
		}
	}
	for _, p := range next.metaPaths() {
		if err := os.MkdirAll(filepath.Join(tmp, metaDir, path.Dir(p)), 0o755); err != nil {
			return release{}, err
		}
		if _, err := copyTo(p, filepath.Join(tmp, metaDir, p), 0o644); err != nil {
			return release{}, err
		}
	}
	gen, err := c.generation(bin)
	if err != nil {
		return release{}, err
	}
	if next.exe && len(next.check) > 0 {
		var args []string
		for _, a := range next.check {
			args = append(args, strings.ReplaceAll(a, "{dir}", tmp))
		}
		if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
			return release{}, fmt.Errorf("candidate preflight: %w\n%s", err, out)
		}
	}
	dir := filepath.Join(c.cache(), gen)
	dest := filepath.Join(dir, path.Base(c.payload))
	// Keep the inode when the same generation is already active.
	if _, err = os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		err = os.Rename(tmp, dir)
	} else if err == nil {
		existing, e := c.generation(dest)
		if e != nil {
			return release{}, e
		}
		if existing != gen {
			return release{}, fmt.Errorf("cached generation %s has changed", dir)
		}
	}
	if err != nil {
		return release{}, err
	}
	fmt.Printf("Staged %s %s from %s\n", c.name, version, id)
	return release{dest, version, id, raised}, nil
}

// sameLayout reports changes that need launchers, /etc symlinks or unit
// enablement that only the image provides.
func (c component) sameLayout(next component) error {
	same := func(a, b []string) bool {
		return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
	}
	switch {
	case c.exe != next.exe || c.payload != next.payload:
		return fmt.Errorf("staged %s has a different payload; reboot required", c.name)
	case !same(c.helpers, next.helpers):
		return fmt.Errorf("staged %s adds or removes executables; reboot required", c.name)
	case !same(c.configs, next.configs):
		return fmt.Errorf("staged %s adds or removes configs; reboot required", c.name)
	case !same(c.units, next.units):
		return fmt.Errorf("staged %s adds or removes units; reboot required", c.name)
	}
	return nil
}

func matchesHost(id, p string) (bool, error) {
	var b bytes.Buffer
	if err := stagedFile(id, p, &b); err != nil {
		return false, err
	}
	h, err := os.ReadFile(hostPath(p))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil && bytes.Equal(h, b.Bytes()), err
}

func parseLevels(b []byte) (map[string]int, error) {
	out := map[string]int{}
	for line := range strings.Lines(string(b)) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("invalid level %q", line)
		}
		out[k] = n
	}
	return out, nil
}

// compareLevels refuses levels lower than those of the release run from
// active, whose data the candidate could not read, and returns the raised ones.
func (c component) compareLevels(id string, next component, active string) ([]string, error) {
	var raised []string
	for _, p := range next.levels {
		var b bytes.Buffer
		if err := stagedFile(id, p, &b); err != nil {
			return nil, err
		}
		staged, err := parseLevels(b.Bytes())
		if err != nil {
			return nil, ineligibleError{fmt.Errorf("staged %s: %w", p, err)}
		}
		h, err := os.ReadFile(c.meta(active, p))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		have, err := parseLevels(h)
		if err != nil {
			return nil, ineligibleError{fmt.Errorf("active %s: %w", p, err)}
		}
		for _, k := range slices.Sorted(maps.Keys(have)) {
			v, ok := staged[k]
			if !ok || v < have[k] {
				return nil, ineligibleError{fmt.Errorf("staged %s lowers %s from %d", p, k, have[k])}
			}
			if v > have[k] {
				raised = append(raised, fmt.Sprintf("%s %d → %d", k, have[k], v))
			}
		}
	}
	return raised, nil
}

// ownsUnits refuses to replace units in liveUnits that the release run from
// active did not install.
func (c component) ownsUnits(active string) error {
	for _, u := range c.units {
		p := filepath.Join(liveUnits, u)
		b, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if c.hasMeta(active) {
			want, err := os.ReadFile(c.meta(active, path.Join(unitDir, u)))
			if err != nil {
				return err
			}
			if bytes.Equal(b, want) {
				continue
			}
		}
		return ineligibleError{fmt.Errorf("%s was not installed by osimage-upgrade", p)}
	}
	return nil
}

// installUnits makes systemd use the units of the release run from bin.
func (c component) installUnits(bin string) error {
	if len(c.units) == 0 {
		return nil
	}
	if err := os.MkdirAll(liveUnits, 0o755); err != nil {
		return err
	}
	for _, u := range c.units {
		p := path.Join(unitDir, u)
		dest := filepath.Join(liveUnits, u)
		if !c.hasMeta(bin) {
			if err := os.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			continue
		}
		b, err := os.ReadFile(c.meta(bin, p))
		if err != nil {
			return err
		}
		if h, err := os.ReadFile(hostPath(p)); err == nil && bytes.Equal(h, b) {
			if err := os.Remove(dest); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			continue
		}
		if err := os.WriteFile(dest+".new", b, 0o644); err != nil {
			return err
		}
		if err := os.Rename(dest+".new", dest); err != nil {
			return err
		}
	}
	// Reload even when nothing changed, as an interrupted run may not have.
	return systemctl("daemon-reload")
}

func fileHash(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

func (c component) current() (string, error) {
	target, err := os.Readlink(c.run() + "/current")
	if errors.Is(err, os.ErrNotExist) {
		return c.builtin(), nil
	}
	return target, err
}

// selectBinary selects p for the launcher through current, and its directory
// for config symlinks in /etc through dir.
func (c component) selectBinary(p string) error {
	if err := c.link("dir", filepath.Dir(p)); err != nil {
		return err
	}
	if p == c.builtin() {
		err := os.Remove(c.run() + "/current")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return c.link("current", p)
}

// link atomically points the named entry of the run directory at target.
func (c component) link(name, target string) error {
	pending := filepath.Join(c.run(), name+".next")
	if err := os.Remove(pending); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Symlink(target, pending); err != nil {
		return err
	}
	return os.Rename(pending, filepath.Join(c.run(), name))
}

// systemctl and property are replaced by tests.
var systemctl = func(args ...string) error {
	c := exec.Command("systemctl", args...)
	c.Stderr = os.Stderr
	c.Stdout = os.Stdout
	return c.Run()
}
var property = func(unit, key string) (string, error) {
	b, err := exec.Command("systemctl", "show", "--value", "--property="+key, unit).Output()
	return strings.TrimSpace(string(b)), err
}

type transaction struct {
	Previous string
	Units    []string
}

func (c component) snapshot() (transaction, error) {
	prev, err := c.current()
	t := transaction{Previous: prev}
	if err != nil {
		return t, err
	}
	for _, u := range c.units {
		s, err := property(u, "ActiveState")
		if err != nil {
			return t, err
		}
		switch s {
		case "active":
			t.Units = append(t.Units, u)
		case "inactive":
		default:
			return t, fmt.Errorf("%s is %s; retry when settled", u, s)
		}
	}
	return t, nil
}

// stopOrder reverses the start order, stopping sockets first so a connection
// cannot activate a service mid-swap.
func stopOrder(units []string) []string {
	var sockets, rest []string
	for _, u := range slices.Backward(units) {
		if strings.HasSuffix(u, ".socket") {
			sockets = append(sockets, u)
		} else {
			rest = append(rest, u)
		}
	}
	return append(sockets, rest...)
}

func stop(t transaction) error {
	for _, v := range stopOrder(t.Units) {
		if err := systemctl("stop", v); err != nil {
			return err
		}
	}
	return nil
}

func (c component) ready(unit, p string) error {
	kind, err := property(unit, "Type")
	if err != nil {
		return err
	}
	if kind == "oneshot" {
		// It has no main process, and systemctl start reported its result.
		return c.probeUnit(unit, "0")
	}
	expected, err := os.Stat(p)
	if err != nil {
		return err
	}
	if !c.exe {
		// The unit runs another package's executable; only probe it.
		expected = nil
	}
	var last error
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		pid, err := property(unit, "MainPID")
		if err != nil {
			return err
		}
		actual, err := os.Stat("/proc/" + pid + "/exe")
		if err == nil && (expected == nil || os.SameFile(actual, expected)) {
			if last = c.probeUnit(unit, pid); last == nil {
				return nil
			}
		} else {
			last = errors.New("expected executable is not running")
		}
	}
	return fmt.Errorf("%s did not become ready: %w", unit, last)
}
func (c component) start(t transaction, p string) error {
	for _, u := range t.Units {
		if err := systemctl("start", u); err != nil {
			return err
		}
		if strings.HasSuffix(u, ".socket") {
			continue
		}
		if err := c.ready(u, p); err != nil {
			return err
		}
	}
	return nil
}

func (c component) recoverTransaction() error {
	b, err := os.ReadFile(c.journal())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var t transaction
	if err = json.Unmarshal(b, &t); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Restoring previous %s selection %s\n", c.name, t.Previous)
	if err = stop(t); err != nil {
		return err
	}
	if err = c.selectBinary(t.Previous); err != nil {
		return err
	}
	if err = c.installUnits(t.Previous); err != nil {
		return err
	}
	prev, err := c.at(t.Previous)
	if err != nil {
		return err
	}
	if err = prev.start(t, t.Previous); err != nil {
		return err
	}
	return os.Remove(c.journal())
}

// The store belongs exclusively to this updater. A pending rollback pins its
// previous generation until recovery succeeds on the next invocation.
func (c component) prune() {
	if _, err := os.Stat(c.journal()); !errors.Is(err, os.ErrNotExist) {
		return
	}
	active, err := c.current()
	if err != nil {
		return
	}
	entries, err := os.ReadDir(c.cache())
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(c.cache(), e.Name())
		_, err := hex.DecodeString(e.Name())
		owned := len(e.Name()) == 64 && err == nil || strings.HasPrefix(e.Name(), ".candidate-")
		// Earlier releases cached a bare executable instead of a directory.
		if owned && p != active && p != filepath.Dir(active) {
			if err := os.RemoveAll(p); err != nil {
				fmt.Fprintln(os.Stderr, "prune:", err)
			}
		}
	}
}

func (c component) record(r release) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err = os.WriteFile(c.run()+"/release.new", b, 0o644); err != nil {
		return err
	}
	return os.Rename(c.run()+"/release.new", c.run()+"/release")
}

func (c component) activate() error {
	if err := os.MkdirAll(c.run(), 0o755); err != nil {
		return err
	}
	if err := c.recoverTransaction(); err != nil {
		return fmt.Errorf("recover interrupted activation: %w", err)
	}
	id, err := staged()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.cache(), 0o755); err != nil {
		return err
	}
	defer c.prune()
	candidate, err := c.prepare(id)
	if errors.Is(err, errCurrent) {
		return nil
	}
	if err != nil {
		return err
	}
	p := candidate.Path
	next, err := c.at(p)
	if err != nil {
		return err
	}
	t, err := next.snapshot()
	if err != nil {
		return err
	}
	old, err := c.generation(t.Previous)
	if err != nil {
		return err
	}
	confirm := func() error {
		latest, err := staged()
		if err != nil {
			return err
		}
		if latest != id {
			return errors.New("staged deployment changed; retry")
		}
		return nil
	}
	if err := confirm(); err != nil {
		return err
	}
	if old == filepath.Base(filepath.Dir(p)) {
		fmt.Println(c.name, "already active")
		candidate.Path = t.Previous
		return c.record(candidate)
	}
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	if err = os.WriteFile(c.journal()+".new", b, 0o600); err != nil {
		return err
	}
	if err = os.Rename(c.journal()+".new", c.journal()); err != nil {
		return err
	}
	err = stop(t)
	if err == nil {
		// A systemd stop job can finish after TimeoutStopSec killed an in-flight
		// operation. Restore the previous generation if shutdown was unclean.
		for _, unit := range t.Units {
			var result string
			result, err = property(unit, "Result")
			if err != nil {
				break
			}
			if result != "success" {
				err = fmt.Errorf("%s stopped with result %s", unit, result)
				break
			}
		}
	}
	if err == nil {
		err = confirm()
	}
	if err == nil {
		err = c.selectBinary(p)
	}
	if err == nil {
		err = next.installUnits(p)
	}
	if err == nil {
		err = next.start(t, p)
	}
	if err != nil {
		if rollback := c.recoverTransaction(); rollback != nil {
			return fmt.Errorf("activation failed: %v; recovery failed: %w", err, rollback)
		}
		if len(candidate.raised) > 0 {
			err = fmt.Errorf("%w; it may refuse data the candidate wrote (%s)", err, strings.Join(candidate.raised, ", "))
		}
		return fmt.Errorf("previous %s restored: %w", c.name, err)
	}
	if err = os.Remove(c.journal()); err != nil {
		return err
	}
	fmt.Printf("Live %s active: %s\n", c.name, p)
	return c.record(candidate)
}

func (c component) status() error {
	p, err := c.current()
	if err != nil {
		return err
	}
	fmt.Printf("== %s\n", c.name)
	hash, err := fileHash(p)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Println("Not installed")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Printf("Selected executable: %s\nSHA-256: %s\n", p, hash)
	for _, h := range c.helpersFor(p) {
		fmt.Println("Helper:", h)
	}
	for _, cfg := range c.configsFor(p) {
		fmt.Println("Config:", cfg)
	}
	for _, u := range c.units {
		if _, err := os.Stat(filepath.Join(liveUnits, u)); err == nil {
			fmt.Println("Unit:", filepath.Join(liveUnits, u))
		}
	}
	if b, err := os.ReadFile(c.run() + "/release"); err == nil {
		var r release
		if err = json.Unmarshal(b, &r); err != nil {
			return err
		}
		if r.Path == p {
			fmt.Printf("APK: %s\nSource deployment: %s\n", r.Version, r.Deployment)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if b, err := os.ReadFile(c.run() + "/last-result"); err == nil {
		fmt.Printf("Last activation: %s\n", b)
	}
	if b, err := os.ReadFile(c.journal()); err == nil {
		fmt.Printf("Incomplete activation: %s\n", b)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func status() error {
	cs, err := components()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	for _, c := range cs {
		if err := c.status(); err != nil {
			return fmt.Errorf("%s: %w", c.name, err)
		}
	}
	c := exec.Command("bootc", "status")
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}
