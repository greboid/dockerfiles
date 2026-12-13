package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type cgroupStats struct {
	ok           bool
	user, system time.Duration
	// peak is 0 when the kernel does not report it.
	peak int64
}

type usageStats struct {
	wall, user, system time.Duration
	maxRSS, peak       int64
}

// readCgroup reads the job container's cgroup v2 counters.
func readCgroup(dir string) cgroupStats {
	var c cgroupStats
	data, err := os.ReadFile(filepath.Join(dir, "cpu.stat"))
	if err == nil {
		var user, system bool
		for line := range strings.Lines(string(data)) {
			name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				continue
			}
			switch name {
			case "user_usec":
				c.user, user = time.Duration(n)*time.Microsecond, true
			case "system_usec":
				c.system, system = time.Duration(n)*time.Microsecond, true
			}
		}
		c.ok = user && system
	}
	if data, err := os.ReadFile(filepath.Join(dir, "memory.peak")); err == nil {
		c.peak, _ = strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	}
	return c
}

func measure(s *os.ProcessState, wall time.Duration, before, after cgroupStats) usageStats {
	u := usageStats{wall: wall, user: s.UserTime(), system: s.SystemTime(), peak: after.peak}
	// rusage misses work inside the bwrap sandbox; the job's cgroup sees it all.
	if before.ok && after.ok {
		u.user, u.system = after.user-before.user, after.system-before.system
	}
	// Largest process melange itself waited on; excludes the sandboxed build.
	if ru, ok := s.SysUsage().(*syscall.Rusage); ok {
		u.maxRSS = int64(ru.Maxrss) * 1024
	}
	return u
}

func formatMetrics(u usageStats, repo, host string, status int) string {
	labels := fmt.Sprintf(`{repo="%s",host="%s",status="%d"}`, escapeLabel(repo), escapeLabel(host), status)
	var b strings.Builder
	fmt.Fprintf(&b, "ci_build_wall_seconds%s %.2f\n", labels, u.wall.Seconds())
	fmt.Fprintf(&b, "ci_build_user_seconds%s %.2f\n", labels, u.user.Seconds())
	fmt.Fprintf(&b, "ci_build_system_seconds%s %.2f\n", labels, u.system.Seconds())
	fmt.Fprintf(&b, "ci_build_max_rss_bytes%s %d\n", labels, u.maxRSS)
	if u.peak > 0 {
		fmt.Fprintf(&b, "ci_build_cgroup_peak_bytes%s %d\n", labels, u.peak)
	}
	return b.String()
}

func escapeLabel(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}

// report prints the build's metrics and sends them to server if it is set. A
// failure to send them does not fail the build.
func (a app) report(ctx context.Context, server string, u usageStats, status int) {
	host, _ := os.Hostname()
	body := formatMetrics(u, a.getenv("GITHUB_REPOSITORY"), host, status)
	fmt.Fprint(a.stderr, body)
	if server == "" {
		return
	}
	if err := a.push(ctx, strings.TrimSuffix(server, "/")+"/api/v1/import/prometheus", body); err != nil {
		fmt.Fprintf(a.stderr, "melange-build: metrics push failed: %v\n", err)
	}
}

func (a app) push(ctx context.Context, url, body string) error {
	client := http.Client{Timeout: 10 * time.Second}
	delay := a.retryDelay
	for attempt := 1; ; attempt++ {
		retry, err := post(ctx, &client, url, body)
		if err == nil || !retry || attempt == 4 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
	}
}

func post(ctx context.Context, client *http.Client, url, body string) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		return true, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 == 2 {
		return false, nil
	}
	return resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests, fmt.Errorf("server returned %s", resp.Status)
}
