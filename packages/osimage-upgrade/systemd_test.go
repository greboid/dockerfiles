package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeManager answers each method with its replies, then hangs up, and sends
// the parameters of the calls it received.
func fakeManager(t *testing.T, replies map[string][]string) <-chan string {
	path := filepath.Join(t.TempDir(), "manager")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	swap(t, &managerAddress, "unix:"+path)
	calls := make(chan string, 8)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			for r := bufio.NewReader(c); ; {
				b, err := r.ReadBytes(0)
				if err != nil {
					break
				}
				var m struct {
					Method     string
					Parameters json.RawMessage
				}
				if err := json.Unmarshal(b[:len(b)-1], &m); err != nil {
					break
				}
				if !strings.HasSuffix(m.Method, ".GetInterfaceDescription") {
					calls <- string(m.Parameters)
				}
				answers := replies[m.Method]
				for _, s := range answers {
					c.Write(append([]byte(s), 0))
				}
				if len(answers) == 0 || strings.Contains(answers[len(answers)-1], `"continues":true`) {
					break
				}
			}
			c.Close()
		}
	}()
	return calls
}

const (
	describeMethod  = "org.varlink.service.GetInterfaceDescription"
	enqueueMethod   = "io.systemd.Unit.EnqueueJob"
	transientMethod = "io.systemd.Unit.StartTransient"
	described       = `{"parameters":{"description":"interface io.systemd.Unit\nmethod EnqueueJob(names: []string) -> ()"}}`
	running         = `{"parameters":{"job":{"State":"running"}},"continues":true}`
	refused         = `{"error":"io.systemd.Unit.AlreadyBeingWatched","parameters":{}}`
)

func finished(job, service string) string {
	return `{"parameters":{"runtime":{"ActiveState":"inactive","Service":` + service + `},"job":{"State":"finished","Result":"` + job + `"}}}`
}

func TestRunJob(t *testing.T) {
	for name, test := range map[string]struct {
		description string
		replies     []string
		fallback    bool
		want        string
	}{
		"done":            {described, []string{running, finished("done", `{}`)}, false, ""},
		"skipped":         {described, []string{running, finished("skipped", `{}`)}, false, ""},
		"failed":          {described, []string{running, finished("failed", `{"Result":"exit_code"}`)}, false, "start a.service: job failed, result exit_code; see journalctl -u a.service"},
		"watched":         {described, []string{refused}, true, ""},
		"connection lost": {described, []string{running}, true, ""},
		"old systemd":     {`{"parameters":{"description":"interface io.systemd.Unit"}}`, nil, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			calls := fakeManager(t, map[string][]string{describeMethod: {test.description}, enqueueMethod: test.replies})
			var ran []string
			swap(t, &systemctl, func(args ...string) error { ran = args; return nil })
			err := runJob("start", "a.service")
			if got := errString(err); got != test.want {
				t.Errorf("error %q", got)
			}
			if test.fallback != slices.Equal(ran, []string{"start", "a.service"}) {
				t.Errorf("systemctl %q", ran)
			}
			if test.replies == nil {
				return
			}
			if got := <-calls; got != `{"names":["a.service"],"jobType":"start","notifyJobChanges":true}` {
				t.Errorf("call %s", got)
			}
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestRunTransient(t *testing.T) {
	for name, test := range map[string]struct {
		replies []string
		started bool
		code    int
		want    string
	}{
		"success":         {[]string{running, finished("done", `{"ExecMain":{"Code":1,"Status":0}}`)}, true, 0, ""},
		"exit status":     {[]string{running, finished("failed", `{"Result":"exit_code","ExecMain":{"Code":1,"Status":7}}`)}, true, 7, "exit status 7"},
		"killed":          {[]string{running, finished("failed", `{"Result":"signal","ExecMain":{"Code":2,"Status":9}}`)}, true, 0, "x.service: job failed, result signal"},
		"refused":         {[]string{refused}, false, 0, "io.systemd.Unit.AlreadyBeingWatched"},
		"connection lost": {[]string{running}, true, 0, "lost track of x.service, which may still be running: unexpected EOF"},
	} {
		t.Run(name, func(t *testing.T) {
			fakeManager(t, map[string][]string{describeMethod: {described}, transientMethod: test.replies})
			started, err := runTransient("/bin/tool", "x", []string{"--apply"})
			code, _ := errors.AsType[exitCode](err)
			if started != test.started || int(code) != test.code || errString(err) != test.want {
				t.Errorf("started %v, code %d, error %v", started, code, err)
			}
		})
	}
}

func TestInspectUnit(t *testing.T) {
	fakeManager(t, map[string][]string{describeMethod: {described}, "io.systemd.Unit.List": {
		`{"parameters":{"context":{"Service":{"Type":"notify"}},"runtime":{"ActiveState":"active","Service":{"Result":"success","MainPID":{"pid":42}},"Socket":{"Result":"resources"}}}}`,
	}})
	for unit, want := range map[string]unitState{
		"a.service": {"active", "notify", "success", "42"},
		"a.socket":  {"active", "notify", "resources", "42"},
	} {
		if s, err := inspectUnit(unit); err != nil || s != want {
			t.Errorf("%s: %+v, %v", unit, s, err)
		}
	}
	if s := parseShow("Type=notify\nMainPID=42\nResult=success\nActiveState=active\n"); s != (unitState{"active", "notify", "success", "42"}) {
		t.Errorf("parseShow %+v", s)
	}
}

func TestReloadAndReboot(t *testing.T) {
	for _, test := range []struct {
		method, verb string
		run          func() error
	}{
		{"io.systemd.Manager.Reload", "daemon-reload", reloadManager},
		{"io.systemd.Shutdown.Reboot", "reboot", reboot},
	} {
		for reply, fallback := range map[string]bool{`{}`: false, refused: true} {
			fakeManager(t, map[string][]string{test.method: {reply}})
			swap(t, &loginAddress, managerAddress)
			var ran []string
			swap(t, &systemctl, func(args ...string) error { ran = args; return nil })
			if err := test.run(); err != nil {
				t.Errorf("%s: %v", test.verb, err)
			}
			if fallback != slices.Equal(ran, []string{test.verb}) {
				t.Errorf("%s after %s: systemctl %q", test.verb, reply, ran)
			}
		}
	}
}
