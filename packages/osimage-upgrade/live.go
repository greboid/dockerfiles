package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var runRoot = "/run/osimage-upgrade"

const (
	cacheRoot = "/var/lib/osimage-upgrade"
	marker    = "/run/composefs/staged-deployment"
	finalized = "/run/osimage-upgrade.finalized"
	installed = "usr/lib/apk/db/installed"
	reader    = "/usr/libexec/osimage-composefs-read"
)

// component describes a package whose executable or configs can be replaced
// from the staged image without rebooting.
type component struct {
	name    string   // APK package; also names the run and cache directories
	exe     bool     // false for a configs-only component, whose payload is its first config
	payload string   // image path of the executable the launcher falls back to
	helpers []string // image paths of further executables run from beside it
	configs []string // image paths copied next to the live executable
	fixed   []string // image paths that must match the booted image
	units   []string // start order; see stopOrder
	check   []string // candidate preflight arguments; {dir} is its directory
	probe   string   // see validProbe
}

func (c component) run() string     { return filepath.Join(runRoot, c.name) }
func (c component) cache() string   { return filepath.Join(cacheRoot, c.name) }
func (c component) journal() string { return filepath.Join(c.run(), "transaction") }
func (c component) builtin() string { return "/" + c.payload }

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
		// a soname fixes the ABI. Package deps must be pinned exactly.
		if !ok && strings.Contains(dep, ":") && !strings.ContainsAny(dep, "<>~!") {
			if !provided[dep] {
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

func stagedFile(id, p string, out io.Writer) error {
	c := exec.Command(reader, id, p)
	c.Stdout = out
	c.Stderr = os.Stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("read staged %s: %w", p, err)
	}
	return nil
}

// generation identifies an executable together with its helpers and configs.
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
	return hex.EncodeToString(h.Sum(nil)), nil
}

// beside returns where the image paths used with bin are stored.
func (c component) beside(bin string, paths []string) []string {
	var out []string
	for _, p := range paths {
		if bin == c.builtin() {
			out = append(out, "/"+p)
		} else {
			out = append(out, filepath.Join(filepath.Dir(bin), path.Base(p)))
		}
	}
	return out
}

func (c component) configsFor(bin string) []string { return c.beside(bin, c.configs) }
func (c component) helpersFor(bin string) []string { return c.beside(bin, c.helpers) }

type release struct{ Path, Version, Deployment string }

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
	host, err := os.ReadFile("/" + installed)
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
	for _, p := range c.fixed {
		var b bytes.Buffer
		if err := stagedFile(id, p, &b); err != nil {
			return release{}, err
		}
		h, err := os.ReadFile("/" + p)
		if err != nil {
			return release{}, err
		}
		if !bytes.Equal(h, b.Bytes()) {
			return release{}, ineligibleError{fmt.Errorf("%s differs from the booted image; reboot required", p)}
		}
	}
	tmp, err := os.MkdirTemp(c.cache(), ".candidate-")
	if err != nil {
		return release{}, err
	}
	defer os.RemoveAll(tmp)
	if err := os.Chmod(tmp, 0o755); err != nil {
		return release{}, err
	}
	copyFile := func(p string, mode os.FileMode) (string, error) {
		dest := filepath.Join(tmp, path.Base(p))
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
	gen, err := c.generation(bin)
	if err != nil {
		return release{}, err
	}
	if c.exe && len(c.check) > 0 {
		var args []string
		for _, a := range c.check {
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
	return release{dest, version, id}, nil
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

func systemctl(args ...string) error {
	c := exec.Command("systemctl", args...)
	c.Stderr = os.Stderr
	c.Stdout = os.Stdout
	return c.Run()
}
func property(unit, key string) (string, error) {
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
	if err = c.start(t, t.Previous); err != nil {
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
	t, err := c.snapshot()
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
		err = c.start(t, p)
	}
	if err != nil {
		if rollback := c.recoverTransaction(); rollback != nil {
			return fmt.Errorf("activation failed: %v; recovery failed: %w", err, rollback)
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
