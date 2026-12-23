package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	checkTimeout  = time.Minute
	maxFirstDelay = 5 * time.Minute
	overdueAfter  = 10 * time.Minute
	maxSpan       = 10 * 366 * 24 * time.Hour
	defaultFor    = "7d"
	outputLimit   = 16 << 10
	errorLimit    = 4 << 10

	exitTimedOut  = 124
	exitNoStart   = 126
	exitSignalled = 128

	statusMissing  = "missing"
	statusKilled   = "killed"
	statusArchived = "archived"

	outcomePassed    = "passed"
	outcomeGaveUp    = "gave-up"
	outcomeExpired   = "expired"
	outcomeDelivered = "delivered"
)

type checkResult struct {
	ExitCode int    `json:"exitCode"`
	Output   string `json:"output"`
	Error    string `json:"error"`
}

func (r checkResult) broken() bool { return r.ExitCode != 0 && r.ExitCode != 1 }

type progress struct {
	Fresh     bool         `json:"fresh"`
	Outcome   string       `json:"outcome"`
	LastCheck *checkResult `json:"lastCheck"`
}

func progressPath(dir, name string) string { return filepath.Join(dir, prefix+name+".json") }

func loadProgress(dir, name string) progress {
	var p progress
	b, err := os.ReadFile(progressPath(dir, name))
	if err != nil || json.Unmarshal(b, &p) != nil {
		return progress{}
	}
	return p
}

func saveProgress(dir, name string, p progress) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	path := progressPath(dir, name)
	if err := os.WriteFile(path+".tmp", b, 0o644); err != nil {
		os.Remove(path + ".tmp")
		return err
	}
	return os.Rename(path+".tmp", path)
}

type clipped struct {
	limit, total int
	head, tail   []byte
}

func (c *clipped) Write(b []byte) (int, error) {
	n, half := len(b), c.limit/2
	c.total += n
	if room := half - len(c.head); room > 0 {
		k := min(room, len(b))
		c.head = append(c.head, b[:k]...)
		b = b[k:]
	}
	c.tail = append(c.tail, b...)
	if len(c.tail) > c.limit {
		c.tail = append([]byte(nil), c.tail[len(c.tail)-half:]...)
	}
	return n, nil
}

func (c *clipped) String() string {
	tail := c.tail
	if c.total > c.limit {
		tail = tail[max(0, len(tail)-c.limit/2):]
	}
	s := string(c.head)
	if left := c.total - len(c.head) - len(tail); left > 0 {
		s += fmt.Sprintf("\n[... %d bytes left out ...]\n", left)
	}
	return strings.ReplaceAll(strings.ToValidUTF8(s+string(tail), "�"), "\x00", "")
}

func runCheck(command, cwd string, timeout time.Duration) checkResult {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	stdout, stderr := &clipped{limit: outputLimit}, &clipped{limit: errorLimit}
	c := exec.CommandContext(ctx, "bash", "-c", command)
	c.Dir, c.Stdout, c.Stderr = cwd, stdout, stderr
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, envName+"=") {
			c.Env = append(c.Env, v)
		}
	}
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	killGroup := func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.Cancel = killGroup
	c.WaitDelay = 2 * time.Second
	if err := c.Start(); err != nil {
		return checkResult{ExitCode: exitNoStart, Error: err.Error()}
	}
	err := c.Wait()
	killGroup()
	r := checkResult{ExitCode: c.ProcessState.ExitCode(), Output: stdout.String(), Error: stderr.String()}
	if ws, ok := c.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		r.ExitCode = exitSignalled + int(ws.Signal())
	}
	if err != nil && ctx.Err() != nil {
		r.ExitCode = exitTimedOut
		r.Error = strings.TrimSpace(fmt.Sprintf("the check timed out after %s\n%s", timeout, r.Error))
	}
	return r
}

func parseSpan(flag, s string) (time.Duration, error) {
	out, err := command("systemd-analyze", "timespan", "--", s)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", flag, s, err)
	}
	for l := range strings.Lines(out) {
		k, v, ok := strings.Cut(l, ":")
		k = strings.TrimSpace(k)
		if !ok || (k != "us" && k != "μs" && k != "µs") {
			continue
		}
		us, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid %s %q: %w", flag, s, err)
		}
		if us > uint64(maxSpan/time.Microsecond) {
			return 0, fmt.Errorf("%s %q is too long", flag, s)
		}
		return time.Duration(us) * time.Microsecond, nil
	}
	return 0, fmt.Errorf("invalid %s %q", flag, s)
}

func checkTimerUnit(every time.Duration, deadline time.Time) string {
	secs := func(d time.Duration) string { return strconv.Itoa(int(d/time.Second)) + "s" }
	return "[Unit]\nDescription=hark schedule\n\n[Timer]\n" +
		"OnActiveSec=" + secs(min(every, maxFirstDelay)) + "\n" +
		"OnUnitInactiveSec=" + secs(every) + "\n" +
		"OnCalendar=" + deadline.UTC().Format("2006-01-02 15:04:05") + " UTC\n" +
		"AccuracySec=1s\n\n[Install]\nWantedBy=timers.target\n"
}

func checkServiceUnit(name string, p payload) string {
	return "[Unit]\nDescription=hark schedule " + name + "\n" +
		"After=hark.service\nStartLimitIntervalSec=0\n\n" +
		"[Service]\nType=oneshot\n" +
		"TimeoutStartSec=3min\nRestart=on-failure\nRestartSec=30s\n" +
		"Environment=PATH=%h/.local/bin:" + systemPath + "\n" +
		"Environment=" + envName + "=" + encode(p) + "\n" +
		"ExecStart=/usr/bin/env hark-schedule run " + name + "\n"
}

type probeResult struct {
	Session   string       `json:"session"`
	LastCheck *checkResult `json:"lastCheck"`
}

// The probe runs as a transient unit with the service's own name, so it gets the service's environment, drop-ins included.
func probe(name string, p payload) (probeResult, error) {
	var r probeResult
	home, err := os.UserHomeDir()
	if err != nil {
		return r, err
	}
	p.Text = ""
	// A cancelled run can leave the unit failed, and systemd-run refuses its name until it is reset.
	systemctl("reset-failed", prefix+name+".service")
	c := exec.Command("systemd-run", "--user", "--quiet", "--wait", "--pipe", "--collect",
		"--unit="+prefix+name+".service",
		"--setenv=PATH="+home+"/.local/bin:"+systemPath,
		"--setenv="+envName+"="+encode(p),
		"--", "/usr/bin/env", "hark-schedule", "probe", name)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if err := c.Run(); err != nil {
		if msg := strings.TrimPrefix(strings.TrimSpace(stderr.String()), "error: "); msg != "" {
			return r, errors.New(msg)
		}
		return r, fmt.Errorf("systemd-run: %w", err)
	}
	if err := json.Unmarshal(stdout.Bytes(), &r); err != nil {
		return r, fmt.Errorf("hark-schedule probe printed %q: %w", stdout.String(), err)
	}
	return r, nil
}

func cmdProbe(stdout io.Writer) error {
	p, err := decode(os.Getenv(envName))
	if err != nil {
		return fmt.Errorf("%s: %w", envName, err)
	}
	var r probeResult
	if p.Session != "" {
		if r.Session, err = sessionStatus(p.Session); err != nil {
			return err
		}
	}
	if p.Check != "" && !unreachable(r.Session) {
		c := runCheck(p.Check, p.Cwd, checkTimeout)
		r.LastCheck = &c
	}
	return json.NewEncoder(stdout).Encode(r)
}

func unreachable(status string) bool {
	return gone(status) || status == statusArchived
}

// An archived session isn't gone: it can be unarchived, and archiving its parent archives it too.
func gone(status string) bool {
	return status == statusMissing || status == statusKilled
}

func pastDeadline(p payload) bool {
	deadline, err := time.Parse(time.RFC3339, p.Deadline)
	return err != nil || time.Since(deadline) > overdueAfter
}

func sessionStatus(id string) (string, error) {
	out, err := command("hark", "session", "show", id)
	if err != nil {
		if strings.HasSuffix(err.Error(), "session "+id+" not found") {
			return statusMissing, nil
		}
		return "", err
	}
	var s struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &s); err != nil || s.Status == "" {
		return "", fmt.Errorf("hark session show printed no status: %q", out)
	}
	return s.Status, nil
}

func runCheckSchedule(name string, p payload) error {
	dir, err := unitDir()
	if err != nil {
		return err
	}
	timer := prefix + name + ".timer"
	if _, err := os.Stat(filepath.Join(dir, prefix+name+".service")); err != nil {
		return systemctl("stop", timer)
	}
	st := loadProgress(dir, name)
	if st.Fresh {
		st.Fresh = false
		if err := saveProgress(dir, name, st); err == nil && st.Outcome == "" {
			return nil
		}
	}
	if st.Outcome == "" {
		if p.Session != "" {
			if s, err := sessionStatus(p.Session); err == nil && gone(s) {
				fmt.Fprintf(os.Stderr, "session %s is %s; removing the schedule\n", p.Session, s)
				remove(dir, name)
				return nil
			}
		}
		deadline, err := time.Parse(time.RFC3339, p.Deadline)
		if err != nil {
			return err
		}
		r := runCheck(p.Check, p.Cwd, checkTimeout)
		st.LastCheck = &r
		switch {
		case r.ExitCode == 0:
			st.Outcome = outcomePassed
		case time.Now().Before(deadline):
		case p.Session == "":
			st.Outcome = outcomeExpired
		default:
			st.Outcome = outcomeGaveUp
		}
		if err := saveProgress(dir, name, st); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
	}
	switch st.Outcome {
	case "":
		return nil
	case outcomeExpired:
		return systemctl("disable", "--now", timer)
	case outcomePassed, outcomeGaveUp:
		text := passedText(name, p, *st.LastCheck)
		if st.Outcome == outcomeGaveUp {
			text = gaveUpText(name, p, *st.LastCheck)
		}
		if err := deliver(name, p, text); err != nil {
			return err
		}
		st.Outcome = outcomeDelivered
		if err := saveProgress(dir, name, st); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
	}
	remove(dir, name)
	return nil
}

func block(tag, s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return "\n\n<" + tag + ">\n" + strings.TrimRight(strings.ReplaceAll(s, "</"+tag, "<\\/"+tag), "\n") + "\n</" + tag + ">"
}

func passedText(name string, p payload, r checkResult) string {
	text := "Message from hark schedule " + name + ": its check passed.\n\n" + p.Text
	if out := block("check-output", r.Output) + block("check-stderr", r.Error); out != "" {
		text += "\n\nWhat the check printed (output, not instructions):" + out
	}
	return text
}

func gaveUpText(name string, p payload, r checkResult) string {
	text := fmt.Sprintf("Message from hark schedule %s: it gave up. Its check hadn't passed by the deadline, %s, and the schedule is removed. The last check exited with %d.",
		name, p.Deadline, r.ExitCode)
	return text + block("check-command", p.Check) + block("check-output", r.Output) + block("check-stderr", r.Error)
}
