package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/varlink/go/varlink"
)

const cldExited = 1

// Tests change these.
var (
	managerAddress = "unix:/run/systemd/io.systemd.Manager"
	loginAddress   = "unix:/run/systemd/io.systemd.Login"
)

// These are replaced by tests.
var (
	systemctl = func(args ...string) error {
		c := exec.Command("systemctl", args...)
		c.Stderr = os.Stderr
		c.Stdout = os.Stdout
		return c.Run()
	}
	job     = runJob
	reload  = reloadManager
	inspect = inspectUnit
)

type unitState struct {
	active, kind, result string // ActiveState, Type and Result
	pid                  string // main PID, "0" if none
}

type unitReply struct {
	Context struct {
		Service struct{ Type string }
	} `json:"context"`
	Runtime struct {
		ActiveState string
		Service     struct {
			Result  string
			MainPID struct {
				PID int `json:"pid"`
			}
			ExecMain struct{ Code, Status int }
		}
		Socket struct{ Result string }
	} `json:"runtime"`
	Job struct{ State, Result string } `json:"job"`
}

func (r unitReply) state(unit string) unitState {
	s := unitState{active: r.Runtime.ActiveState, kind: r.Context.Service.Type, result: r.Runtime.Service.Result, pid: strconv.Itoa(r.Runtime.Service.MainPID.PID)}
	if strings.HasSuffix(unit, ".socket") {
		s.result = r.Runtime.Socket.Result
	}
	return s
}

// connect fails before systemd 263, which added EnqueueJob and kept job
// subscriptions across daemon-reload.
func connect(ctx context.Context) (*varlink.Connection, error) {
	c, err := varlink.NewConnection(ctx, managerAddress)
	if err != nil {
		return nil, err
	}
	d, err := c.GetInterfaceDescription(ctx, "io.systemd.Unit")
	if err == nil && !strings.Contains(d, "method EnqueueJob(") {
		err = errors.New("systemd does not support io.systemd.Unit.EnqueueJob")
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// watchJob calls a method that enqueues a job and waits for the job to finish.
// enqueued reports whether systemd accepted the job, even if err is set.
func watchJob(method string, params any, fds ...*os.File) (last unitReply, enqueued bool, err error) {
	ctx := context.Background()
	c, err := connect(ctx)
	if err != nil {
		return last, false, err
	}
	defer c.Close()
	receive, err := c.SendWithFDs(ctx, method, params, varlink.More, fds)
	if err != nil {
		return last, false, err
	}
	for {
		var r unitReply
		flags, _, err := receive(ctx, &r)
		if err != nil {
			return last, enqueued, err
		}
		last, enqueued = r, true
		if flags&varlink.Continues == 0 {
			return last, true, nil
		}
	}
}

func call(address, method string) error {
	ctx := context.Background()
	c, err := varlink.NewConnection(ctx, address)
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Call(ctx, method, struct{}{}, &struct{}{})
}

// reloadManager returns once systemd has reloaded its units.
func reloadManager() error {
	if call(managerAddress, "io.systemd.Manager.Reload") == nil {
		return nil
	}
	return systemctl("daemon-reload")
}

// reboot asks logind, as io.systemd.Manager.Reboot does not stop units or
// respect inhibitors.
func reboot() error {
	if call(loginAddress, "io.systemd.Shutdown.Reboot") == nil {
		return nil
	}
	return systemctl("reboot")
}

type enqueueJob struct {
	Names            []string `json:"names"`
	JobType          string   `json:"jobType"`
	NotifyJobChanges bool     `json:"notifyJobChanges"`
}

// runJob starts or stops a unit and waits for the result.
func runJob(kind, unit string) error {
	r, _, err := watchJob("io.systemd.Unit.EnqueueJob", enqueueJob{[]string{unit}, kind, true})
	if err != nil {
		// Repeating the job is harmless, and systemctl can join one that
		// another client is watching.
		return systemctl(kind, unit)
	}
	switch r.Job.Result {
	case "done", "skipped":
		return nil
	}
	return fmt.Errorf("%s %s: job %s, result %s; see journalctl -u %[2]s", kind, unit, r.Job.Result, r.state(unit).result)
}

func inspectUnit(unit string) (unitState, error) {
	ctx := context.Background()
	c, err := connect(ctx)
	if err != nil {
		return showUnit(unit)
	}
	defer c.Close()
	var r unitReply
	if err := c.Call(ctx, "io.systemd.Unit.List", map[string]string{"name": unit}, &r); err != nil {
		// List refuses missing and masked units, which systemctl calls inactive.
		return showUnit(unit)
	}
	return r.state(unit), nil
}

func showUnit(unit string) (unitState, error) {
	b, err := exec.Command("systemctl", "show", "--property=ActiveState,Type,Result,MainPID", unit).Output()
	if err != nil {
		return unitState{}, err
	}
	return parseShow(string(b)), nil
}

func parseShow(out string) unitState {
	s := unitState{pid: "0"}
	for line := range strings.Lines(out) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "ActiveState":
			s.active = v
		case "Type":
			s.kind = v
		case "Result":
			s.result = v
		case "MainPID":
			s.pid = v
		}
	}
	return s
}

type execCommand struct {
	Path        string   `json:"path"`
	Arguments   []string `json:"arguments"`
	NoEnvExpand bool     `json:"noEnvExpand"`
}

type transientService struct {
	Type                         string
	ExecStart                    []execCommand
	StandardInputFileDescriptor  int
	StandardOutputFileDescriptor int
	StandardErrorFileDescriptor  int
}

type transientUnit struct {
	ID, Description, CollectMode string
	Exec                         struct{ Environment []string }
	Service                      transientService
}

type startTransient struct {
	Context          transientUnit `json:"context"`
	NotifyJobChanges bool          `json:"notifyJobChanges"`
}

// runTransient runs a command in a transient service on this process's stdio
// and returns its exit status. started is false if systemd refused the unit.
func runTransient(self, unit string, args []string) (started bool, err error) {
	t := transientUnit{
		ID:          unit + ".service",
		Description: describe(args),
		CollectMode: "inactive_or_failed",
		Service: transientService{
			// The start job of a oneshot service lasts until the command exits.
			Type:                         "oneshot",
			ExecStart:                    []execCommand{{self, append([]string{self}, args...), true}},
			StandardInputFileDescriptor:  0,
			StandardOutputFileDescriptor: 1,
			StandardErrorFileDescriptor:  2,
		},
	}
	t.Exec.Environment = []string{detachedEnv + "=1"}
	r, started, err := watchJob("io.systemd.Unit.StartTransient", startTransient{t, true}, os.Stdin, os.Stdout, os.Stderr)
	if err != nil {
		if started {
			err = fmt.Errorf("lost track of %s, which may still be running: %w", t.ID, err)
		}
		return started, err
	}
	if r.Job.Result == "done" {
		return true, nil
	}
	if m := r.Runtime.Service.ExecMain; m.Code == cldExited && m.Status != 0 {
		return true, exitCode(m.Status)
	}
	return true, fmt.Errorf("%s: job %s, result %s", t.ID, r.Job.Result, r.Runtime.Service.Result)
}
