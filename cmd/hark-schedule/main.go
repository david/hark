package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type exitError int

func (e exitError) Error() string { return "exit " + strconv.Itoa(int(e)) }

const (
	prefix  = "hark-schedule-"
	envName = "HARK_SCHEDULE"

	systemPath = "/usr/local/bin:/usr/bin:/bin"

	// Linux refuses to start a program with an environment string over 128 KiB; this leaves room for the name and the deadline.
	maxPayload = 120_000
)

var (
	nameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	sessionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
)

type payload struct {
	At     string `json:"at"`
	Cwd    string `json:"cwd"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Text   string `json:"text"`

	Session  string `json:"session,omitempty"`
	Every    string `json:"every,omitempty"`
	Check    string `json:"check,omitempty"`
	Deadline string `json:"deadline,omitempty"`
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			os.Exit(int(ee))
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, topHelp)
		return exitError(2)
	}
	cmd, rest := args[0], args[1:]
	if cmd == "--help" || cmd == "-h" || cmd == "help" {
		fmt.Fprint(stdout, topHelp)
		return nil
	}
	help, ok := cmdHelp[cmd]
	if !ok {
		fmt.Fprintf(stderr, "error: unknown command %q; see hark schedule --help\n", cmd)
		return exitError(2)
	}
	for _, a := range rest {
		if a == "--" {
			break
		}
		if a == "--help" || a == "-h" {
			fmt.Fprint(stdout, help)
			return nil
		}
	}
	usage := func(format string, a ...any) error {
		fmt.Fprintf(stderr, "error: %s; see hark schedule %s --help\n", fmt.Sprintf(format, a...), cmd)
		return exitError(2)
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var at, cwd, model, effort, session, every, check, span string
	var useStdin bool
	if cmd == "add" {
		fs.StringVar(&at, "at", "", "")
		fs.StringVar(&cwd, "cwd", "", "")
		fs.StringVar(&model, "model", "", "")
		fs.StringVar(&effort, "effort", "", "")
		fs.StringVar(&session, "session", "", "")
		fs.StringVar(&every, "every", "", "")
		fs.StringVar(&check, "check", "", "")
		fs.StringVar(&span, "for", defaultFor, "")
		fs.BoolVar(&useStdin, "stdin", false, "")
	}
	var pos []string
	flagArgs := rest
	if i := slices.Index(rest, "--"); i >= 0 {
		flagArgs = rest[:i]
		pos = append(pos, rest[i+1:]...)
	}
	var before []string
	for len(flagArgs) > 0 {
		if err := fs.Parse(flagArgs); err != nil {
			return usage("%v", err)
		}
		if fs.NArg() == 0 {
			break
		}
		before = append(before, fs.Arg(0))
		flagArgs = fs.Args()[1:]
	}
	pos = append(before, pos...)
	wantMin, wantMax := 1, 1
	switch cmd {
	case "list":
		wantMin, wantMax = 0, 0
	case "add":
		wantMax = 2
	}
	if len(pos) < wantMin || len(pos) > wantMax {
		return usage("wrong arguments")
	}
	switch cmd {
	case "list":
		return cmdList(stdout)
	case "cancel":
		return cmdCancel(pos[0], stdout)
	case "run":
		return cmdRun(pos[0])
	case "probe":
		return cmdProbe(stdout)
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	var text string
	if useStdin {
		if len(pos) != 1 {
			return usage("give the text with --stdin or as an argument, not both")
		}
		b, err := io.ReadAll(stdin)
		if err != nil {
			return err
		}
		text = string(b)
	} else {
		if len(pos) != 2 {
			return usage("give the text with --stdin or as an argument")
		}
		text = pos[1]
	}
	switch {
	case set["every"] != set["check"]:
		return usage("--every and --check go together")
	case set["check"] && set["at"]:
		return usage("give --at, or --every with --check, not both")
	case set["for"] && !set["check"]:
		return usage("--for needs --every and --check")
	case !set["check"] && at == "":
		return usage("--at is required, or --every with --check")
	case set["check"] && strings.TrimSpace(check) == "":
		return usage("--check is empty")
	case set["session"] && !sessionRe.MatchString(session):
		return usage("--session %q is not a session ID", session)
	case set["session"] && (set["model"] || set["effort"]):
		return usage("--model and --effort are for a fresh session; %s already has its own", session)
	case set["session"] && set["at"] && set["cwd"]:
		return usage("with --session, --cwd is only the check's directory, so it needs --check")
	}
	if strings.TrimSpace(text) == "" {
		return usage("the text is empty")
	}
	return cmdAdd(pos[0], payload{At: at, Cwd: cwd, Model: model, Effort: effort, Text: text, Session: session, Every: every, Check: check}, span, stdout)
}

func unitDir() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "systemd", "user"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "systemd", "user"), nil
}

func command(name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	var eb bytes.Buffer
	c.Stderr = &eb
	out, err := c.Output()
	if err != nil {
		msg := strings.TrimSpace(eb.String())
		if msg == "" {
			msg = err.Error()
		}
		return string(out), fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), msg)
	}
	return string(out), nil
}

func systemctl(args ...string) error {
	_, err := command("systemctl", append([]string{"--user"}, args...)...)
	return err
}

func elapses(at string) (int, error) {
	out, err := command("systemd-analyze", "calendar", "--iterations=2", at)
	if err != nil {
		return 0, fmt.Errorf("invalid time %q: %w", at, err)
	}
	n := 0
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(l, ":")
		k = strings.TrimSpace(k)
		if ok && (k == "Next elapse" || strings.HasPrefix(k, "Iteration #")) && strings.TrimSpace(v) != "never" {
			n++
		}
	}
	return n, nil
}

func checkFuture(at string) error {
	n, err := elapses(at)
	if err != nil {
		return err
	}
	switch {
	case n == 0:
		return fmt.Errorf("time %q is not in the future", at)
	case n > 1:
		return fmt.Errorf("time %q repeats; give one point in time, such as '2026-12-21 09:00'", at)
	}
	return nil
}

func encode(p payload) string {
	b, _ := json.Marshal(p)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decode(s string) (payload, error) {
	var p payload
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(b, &p)
}

func timerUnit(at string) string {
	return "[Unit]\nDescription=hark schedule\n\n[Timer]\nOnCalendar=" + oneLine(at) + "\nAccuracySec=1s\nPersistent=true\n\n[Install]\nWantedBy=timers.target\n"
}

func oneLine(s string) string {
	return strings.NewReplacer("\n", " ", "\r", " ", "%", "%%").Replace(s)
}

func serviceUnit(name string, p payload) string {
	return "[Unit]\nDescription=hark schedule " + name + "\n" +
		"After=hark.service\n" +
		"StartLimitIntervalSec=20min\nStartLimitBurst=12\n\n" +
		"[Service]\nType=oneshot\n" +
		"TimeoutStartSec=1min\nRestart=on-failure\nRestartSec=30s\n" +
		"Environment=PATH=%h/.local/bin:" + systemPath + "\n" +
		"Environment=" + envName + "=" + encode(p) + "\n" +
		"ExecStart=/usr/bin/env hark-schedule run " + name + "\n" +
		"ExecStartPost=/usr/bin/env hark-schedule cancel " + name + "\n"
}

func cmdAdd(name string, p payload, span string, stdout io.Writer) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("invalid name %q: use lowercase letters, digits and hyphens, at most 40, starting with a letter or digit", name)
	}
	if strings.ContainsAny(p.At, "\n\r") {
		return fmt.Errorf("invalid time %q", p.At)
	}
	dir, err := unitDir()
	if err != nil {
		return err
	}
	timerPath := filepath.Join(dir, prefix+name+".timer")
	servicePath := filepath.Join(dir, prefix+name+".service")
	for _, f := range []string{timerPath, servicePath} {
		if _, err := os.Lstat(f); err == nil {
			return fmt.Errorf("schedule %q already exists; cancel it first", name)
		}
	}
	if p.Cwd == "" {
		p.Cwd = "."
	}
	if p.Cwd, err = filepath.Abs(p.Cwd); err != nil {
		return err
	}
	if st, err := os.Stat(p.Cwd); err != nil || !st.IsDir() {
		return fmt.Errorf("cwd %q is not a directory", p.Cwd)
	}
	if n := len(encode(p)); n > maxPayload {
		return fmt.Errorf("the text and the check are too long: %d bytes once encoded, and the limit is %d, about 85 KB of plain text; put the details in a file and name it in the text", n, maxPayload)
	}
	var every, lasts time.Duration
	if p.Check == "" {
		if err := checkFuture(p.At); err != nil {
			return err
		}
		if p.Session != "" {
			p.Cwd = ""
		}
	} else {
		if every, err = parseSpan("--every", p.Every); err != nil {
			return err
		}
		if every < time.Minute {
			return fmt.Errorf("--every %q is under a minute", p.Every)
		}
		if lasts, err = parseSpan("--for", span); err != nil {
			return err
		}
		if lasts < time.Second {
			return fmt.Errorf("--for %q is too short", span)
		}
	}
	first := progress{Fresh: true}
	if p.Check != "" || p.Session != "" {
		r, err := probe(name, p)
		if err != nil {
			return err
		}
		switch {
		case r.Session == statusMissing:
			return fmt.Errorf("session %s not found", p.Session)
		case unreachable(r.Session):
			return fmt.Errorf("session %s is %s", p.Session, r.Session)
		}
		first.LastCheck = r.LastCheck
		if c := r.LastCheck; c != nil {
			if c.broken() {
				return fmt.Errorf("the check is broken: it exited with %d, not 0 (passed) or 1 (not yet): %s", c.ExitCode, strings.TrimSpace(c.Error))
			}
			if c.ExitCode == 0 {
				first.Outcome = outcomePassed
			}
		}
	}
	timer, service := timerUnit(p.At), serviceUnit(name, p)
	if p.Check != "" {
		deadline := time.Now().Add(lasts).Truncate(time.Second)
		p.Deadline = deadline.Format(time.RFC3339)
		timer, service = checkTimerUnit(every, deadline), checkServiceUnit(name, p)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if p.Check != "" {
		if err := saveProgress(dir, name, first); err != nil {
			return err
		}
	}
	if err := os.WriteFile(servicePath, []byte(service), 0o644); err != nil {
		removeFiles(dir, name)
		return err
	}
	if err := os.WriteFile(timerPath, []byte(timer), 0o644); err != nil {
		removeFiles(dir, name)
		return err
	}
	unit := prefix + name + ".timer"
	if err := systemctl("daemon-reload"); err == nil {
		err = systemctl("enable", "--now", unit)
		if err != nil {
			remove(dir, name)
			return err
		}
	} else {
		remove(dir, name)
		return err
	}
	if p.Check != "" {
		// Every daemon-reload restarts the timer's OnActiveSec, so frequent ones would put off the first run forever.
		// OnUnitInactiveSec counts from a run, so this one starts it; it only delivers a check that passed already.
		state, start := "pending", []string{"start", prefix + name + ".service"}
		if first.Outcome == outcomePassed {
			state = outcomePassed
			start = append(start, "--no-block")
		}
		if err := systemctl(start...); err != nil {
			fmt.Fprintln(os.Stderr, "warning: the first run waits for the timer:", err)
		}
		return json.NewEncoder(stdout).Encode(struct {
			Name     string `json:"name"`
			State    string `json:"state"`
			Every    string `json:"every"`
			Deadline string `json:"deadline"`
			Unit     string `json:"unit"`
		}{name, state, p.Every, p.Deadline, unit})
	}
	return json.NewEncoder(stdout).Encode(struct {
		Name string `json:"name"`
		At   string `json:"at"`
		Unit string `json:"unit"`
	}{name, p.At, unit})
}

func remove(dir, name string) {
	systemctl("disable", "--now", prefix+name+".timer")
	if os.Getenv(envName) == "" {
		systemctl("stop", prefix+name+".service")
	}
	removeFiles(dir, name)
	systemctl("daemon-reload")
	if os.Getenv(envName) == "" {
		systemctl("reset-failed", prefix+name+".service")
	}
}

func removeFiles(dir, name string) {
	for _, ext := range []string{".timer", ".service", ".json", ".json.tmp"} {
		os.Remove(filepath.Join(dir, prefix+name+ext))
	}
}

func readPayload(dir, name string) (payload, error) {
	b, err := os.ReadFile(filepath.Join(dir, prefix+name+".service"))
	if err != nil {
		return payload{}, err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "Environment="+envName+"="); ok {
			return decode(v)
		}
	}
	return payload{}, errors.New("no schedule data in the service")
}

func state(p payload, pr progress) string {
	if p.Check != "" {
		switch {
		case pr.Outcome == outcomeExpired:
			return "expired"
		case pr.Outcome != "":
			return "undelivered"
		case pastDeadline(p):
			return "overdue"
		case pr.LastCheck != nil && pr.LastCheck.broken():
			return "failing"
		}
		return "pending"
	}
	n, err := elapses(p.At)
	switch {
	case err != nil:
		return "unknown"
	case n == 0:
		return "overdue"
	}
	return "pending"
}

func cmdList(stdout io.Writer) error {
	dir, err := unitDir()
	if err != nil {
		return err
	}
	timers, _ := filepath.Glob(filepath.Join(dir, prefix+"*.timer"))
	type lastCheck struct {
		ExitCode int    `json:"exitCode"`
		Error    string `json:"error"`
	}
	type entry struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		At     string `json:"at"`
		Cwd    string `json:"cwd"`
		Model  string `json:"model"`
		Effort string `json:"effort"`

		Session   string     `json:"session"`
		Every     string     `json:"every"`
		Check     string     `json:"check"`
		Deadline  string     `json:"deadline"`
		LastCheck *lastCheck `json:"lastCheck"`
	}
	out := []entry{}
	for _, t := range timers {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(t), prefix), ".timer")
		p, err := readPayload(dir, name)
		if err != nil {
			continue
		}
		pr := loadProgress(dir, name)
		var last *lastCheck
		if c := pr.LastCheck; c != nil {
			last = &lastCheck{c.ExitCode, c.Error}
		}
		out = append(out, entry{name, state(p, pr), p.At, p.Cwd, p.Model, p.Effort, p.Session, p.Every, p.Check, p.Deadline, last})
	}
	return json.NewEncoder(stdout).Encode(out)
}

func cmdCancel(name string, stdout io.Writer) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("invalid name %q", name)
	}
	dir, err := unitDir()
	if err != nil {
		return err
	}
	_, e1 := os.Lstat(filepath.Join(dir, prefix+name+".timer"))
	_, e2 := os.Lstat(filepath.Join(dir, prefix+name+".service"))
	if e1 != nil && e2 != nil {
		return fmt.Errorf("no schedule %q", name)
	}
	remove(dir, name)
	return json.NewEncoder(stdout).Encode(struct {
		Name      string `json:"name"`
		Cancelled bool   `json:"cancelled"`
	}{name, true})
}

func cmdRun(name string) error {
	p, err := decode(os.Getenv(envName))
	if err != nil {
		return fmt.Errorf("%s: %w", envName, err)
	}
	if p.Check != "" {
		return runCheckSchedule(name, p)
	}
	return deliver(name, p, "set-for:"+strings.Join(strings.Fields(p.At), " "), p.Text)
}

func deliver(name string, p payload, why, text string) error {
	if p.Session == "" {
		return startSession(name, p, why, text)
	}
	if s, err := sessionStatus(p.Session); err == nil && gone(s) {
		fmt.Fprintf(os.Stderr, "session %s is %s; nothing sent, removing the schedule\n", p.Session, s)
		return nil
	}
	return send(p.Session, name, why, text)
}

func send(session, name, why, text string) error {
	c := exec.Command("hark", "message", "send", "--session", session, "--schedule", name+":"+why, "--stdin")
	c.Stdin = strings.NewReader(text)
	var eb bytes.Buffer
	c.Stderr = &eb
	if err := c.Run(); err != nil {
		return fmt.Errorf("hark message send: %s", strings.TrimSpace(eb.String()))
	}
	return nil
}

func startSession(name string, p payload, why, text string) error {
	args := []string{"session", "new"}
	for _, f := range [][2]string{{"--cwd", p.Cwd}, {"--model", p.Model}, {"--effort", p.Effort}} {
		if f[1] != "" {
			args = append(args, f[0], f[1])
		}
	}
	args = append(args, "--title", name)
	out, err := command("hark", args...)
	if err != nil {
		return err
	}
	var s struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal([]byte(out), &s); err != nil || s.SessionID == "" {
		return fmt.Errorf("hark session new printed no session id: %q", out)
	}
	if err := send(s.SessionID, name, why, text); err != nil {
		command("hark", "session", "kill", s.SessionID)
		return err
	}
	return nil
}
