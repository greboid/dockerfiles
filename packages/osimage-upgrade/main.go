package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const (
	lockPath   = "/run/osimage-upgrade.lock"
	usageError = 2
	// Set in the transient unit that --live re-executes into.
	detachedEnv = "OSIMAGE_UPGRADE_DETACHED"
)

// Held for the life of the process, and across exec.
var lock *os.File

func usage(f *os.File) {
	fmt.Fprintf(f, `Usage: %[1]s [--apply|--reboot] [bootc upgrade options...]

Runs bootc upgrade, then finalizes the staged deployment
(bootc composefs-finalize-staged) so the next reboot enters it.
Exits without finalizing if there are no changes to apply.

  --apply  apply the staged deployment: live if every changed package
           supports live updates (%[2]s), otherwise reboot; runs in
           the transient unit osimage-upgrade-apply
  --reboot  reboot into the staged deployment when complete
  --live [NAME...]  stage and finalize any update, then activate each NAME
                    from it, or every package that can be updated live if
                    omitted; runs in the transient unit osimage-upgrade-live,
                    or osimage-upgrade-live-NAME for a single NAME
  --live-status  show live selections and transaction state
  --scheduled  run --apply from the timer
`, filepath.Base(os.Args[0]), names())
}

type exitCode int

func main() {
	err := upgrade(os.Args[1:])
	var code exitCode
	switch {
	case err == nil:
		return
	case errors.As(err, &code):
		os.Exit(int(code))
	default:
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func (c exitCode) Error() string { return fmt.Sprintf("exit status %d", int(c)) }

func upgrade(args []string) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		usage(os.Stdout)
		return nil
	}
	if os.Geteuid() != 0 {
		self, err := exec.LookPath(os.Args[0])
		if err != nil {
			return err
		}
		return execv("doas", append([]string{self}, args...)...)
	}

	if unit, ok := detachable(args); ok {
		return detach(unit, args)
	}
	if os.Getenv(detachedEnv) != "" {
		// Output goes to the caller's terminal or pipe, which may disappear.
		signal.Ignore(syscall.SIGPIPE)
	}

	// Serialize staging, finalization and activation, including timer invocations.
	syscall.Umask(0o022)
	if err := acquireLock(); err != nil {
		return err
	}

	var liveAfterStaging []component
	var liveAll bool
	if len(args) > 0 {
		switch args[0] {
		case "--live":
			if len(args) == 1 {
				cs, err := components()
				if err != nil {
					return err
				}
				if len(cs) == 0 {
					return errors.New("no packages support live updates on the booted image")
				}
				liveAfterStaging, liveAll = cs, true
			}
			for i, name := range args[1:] {
				if slices.Contains(args[1:i+1], name) {
					continue
				}
				c, err := lookup(name)
				if err != nil {
					return err
				}
				liveAfterStaging = append(liveAfterStaging, c)
			}
			args = nil
		case "--live-status":
			if len(args) != 1 {
				usage(os.Stderr)
				return exitCode(usageError)
			}
			return status()
		}
	}

	if len(args) > 0 && args[0] == "--scheduled" {
		if len(args) != 1 {
			usage(os.Stderr)
			return exitCode(usageError)
		}
		args = []string{"--apply"}
	}

	o, help := parse(args)
	if help {
		usage(os.Stdout)
		return nil
	}
	if o.passthrough {
		return execv("bootc", append([]string{"upgrade"}, o.bootc...)...)
	}

	fmt.Println("== bootc upgrade")
	if err := command("bootc", append([]string{"upgrade"}, o.bootc...)...); err != nil {
		return err
	}

	if _, err := os.Stat(marker); err != nil {
		if len(liveAfterStaging) > 0 {
			fmt.Println("== no update pending")
		} else {
			fmt.Println("== no changes to apply")
		}
		return nil
	}
	if err := finalize(); err != nil {
		return err
	}

	if o.apply {
		id, err := staged()
		if err != nil {
			return err
		}
		reason := applyLive(id)
		if reason == "" {
			fmt.Println("== applied live; the staged deployment is entered on the next reboot")
			return nil
		}
		fmt.Println("== reboot required:", reason)
		o.reboot = true
	}
	if o.reboot {
		fmt.Println("== rebooting into staged deployment")
		return reboot()
	}
	if len(liveAfterStaging) > 0 {
		var errs []error
		for _, c := range liveAfterStaging {
			err := runActivate(c)
			if _, ok := errors.AsType[ineligibleError](err); ok && liveAll {
				fmt.Printf("== skipping %s: %v\n", c.name, err)
				continue
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", c.name, err))
			}
		}
		if len(errs) > 0 {
			return errors.Join(errs...)
		}
	}
	fmt.Println("== staged deployment ready; reboot to enter it")
	return nil
}

type options struct {
	apply, reboot, passthrough bool
	bootc                      []string
}

// parse separates --apply and --reboot from bootc arguments. --check and
// --download-only hand the whole invocation to bootc, which then receives
// --apply last.
func parse(args []string) (o options, help bool) {
	for _, arg := range args {
		switch arg {
		case "-h", "--help":
			return o, true
		case "--apply":
			o.apply = true
			continue
		case "--reboot":
			o.reboot = true
			continue
		case "--check", "--download-only":
			o.passthrough = true
		}
		o.bootc = append(o.bootc, arg)
	}
	if o.passthrough && (o.apply || o.reboot) {
		o.bootc = append(o.bootc, "--apply")
	}
	return o, false
}

func finalize() error {
	if sameFile(marker, finalized) {
		fmt.Println("== staged deployment already finalized")
		return nil
	}
	fmt.Println("== finalize staged deployment")
	b, err := os.ReadFile(marker)
	if err != nil {
		return err
	}
	if err := os.WriteFile(finalized+".new", b, 0o644); err != nil {
		return err
	}
	if err := command("bootc", "composefs-finalize-staged"); err != nil {
		return err
	}
	if !sameFile(marker, finalized+".new") {
		return errors.New("Staged deployment changed while finalizing; run osimage-upgrade again")
	}
	return os.Rename(finalized+".new", finalized)
}

func sameFile(a, b string) bool {
	x, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	y, err := os.ReadFile(b)
	return err == nil && bytes.Equal(x, y)
}

// detachable returns the transient unit for a --live or --apply invocation
// not yet running in one.
func detachable(args []string) (string, bool) {
	if os.Getenv(detachedEnv) != "" {
		return "", false
	}
	if len(args) > 0 && args[0] == "--live" {
		for _, name := range args[1:] {
			if !namePattern.MatchString(name) {
				return "", false
			}
		}
		if len(args) == 2 {
			return "osimage-upgrade-live-" + args[1], true
		}
		return "osimage-upgrade-live", true
	}
	o, help := parse(args)
	if o.apply && !o.passthrough && !help {
		return "osimage-upgrade-apply", true
	}
	return "", false
}

func describe(args []string) string {
	return "osimage-upgrade " + strings.Join(args, " ")
}

// detachArgs is for systemd releases that runTransient does not support.
func detachArgs(self, unit string, args []string) []string {
	return append([]string{
		"--unit=" + unit,
		"--description=" + describe(args),
		"--wait", "--pipe", "--quiet", "--collect", "--service-type=exec",
		"--setenv=" + detachedEnv + "=1",
		"--", self,
	}, args...)
}

// Activation restarts the component's services, which may carry the caller's
// session (for example Tailscale SSH), so it runs in a transient unit.
func detach(unit string, args []string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "== running in %s; it continues if this session ends\n", unit)
	if started, err := runTransient(self, unit, args); started {
		return err
	}
	return execv("systemd-run", detachArgs(self, unit, args)...)
}

func runActivate(c component) error {
	err := c.activate()
	result := "success"
	if err != nil {
		result = err.Error()
	}
	if logErr := os.WriteFile(c.run()+"/last-result", []byte(result), 0o644); logErr != nil {
		fmt.Fprintln(os.Stderr, "record result:", logErr)
	}
	return err
}

func acquireLock() error {
	f, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock %s: %w", lockPath, err)
	}
	// Keep the lock held by commands this process execs into.
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_SETFD, 0); e != 0 {
		return fmt.Errorf("lock %s: %w", lockPath, e)
	}
	lock = f
	return nil
}

func command(name string, args ...string) error {
	c := exec.Command(name, args...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := c.Run()
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() > 0 {
		return exitCode(exitErr.ExitCode())
	}
	return err
}

func execv(name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return err
	}
	return syscall.Exec(path, append([]string{name}, args...), os.Environ())
}
