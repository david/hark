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
)

type exitError int

func (e exitError) Error() string { return "exit " + strconv.Itoa(int(e)) }

const (
	prefix  = "hark-schedule-"
	envName = "HARK_SCHEDULE"
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

type payload struct {
	At     string `json:"at"`
	Cwd    string `json:"cwd"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
	Text   string `json:"text"`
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
	var at, cwd, model, effort string
	var useStdin bool
	if cmd == "add" {
		fs.StringVar(&at, "at", "", "")
		fs.StringVar(&cwd, "cwd", "", "")
		fs.StringVar(&model, "model", "", "")
		fs.StringVar(&effort, "effort", "", "")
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
	}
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
	if at == "" {
		return usage("--at is required")
	}
	if strings.TrimSpace(text) == "" {
		return usage("the text is empty")
	}
	return cmdAdd(pos[0], payload{At: at, Cwd: cwd, Model: model, Effort: effort, Text: text}, stdout)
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
		"Environment=PATH=%h/.local/bin:/usr/local/bin:/usr/bin:/bin\n" +
		"Environment=" + envName + "=" + encode(p) + "\n" +
		"ExecStart=/usr/bin/env hark-schedule run " + name + "\n" +
		"ExecStartPost=/usr/bin/env hark-schedule cancel " + name + "\n"
}

func cmdAdd(name string, p payload, stdout io.Writer) error {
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
	if err := checkFuture(p.At); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(servicePath, []byte(serviceUnit(name, p)), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(timerPath, []byte(timerUnit(p.At)), 0o644); err != nil {
		os.Remove(servicePath)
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
	os.Remove(filepath.Join(dir, prefix+name+".timer"))
	os.Remove(filepath.Join(dir, prefix+name+".service"))
	systemctl("daemon-reload")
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

func state(at string) string {
	n, err := elapses(at)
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
	type entry struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		At     string `json:"at"`
		Cwd    string `json:"cwd"`
		Model  string `json:"model"`
		Effort string `json:"effort"`
	}
	out := []entry{}
	for _, t := range timers {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(t), prefix), ".timer")
		p, err := readPayload(dir, name)
		if err != nil {
			continue
		}
		out = append(out, entry{name, state(p.At), p.At, p.Cwd, p.Model, p.Effort})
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
	kill := func() { command("hark", "session", "kill", s.SessionID) }
	c := exec.Command("hark", "message", "send", "--session", s.SessionID, "--stdin")
	c.Stdin = strings.NewReader(p.Text)
	var eb bytes.Buffer
	c.Stderr = &eb
	if err := c.Run(); err != nil {
		kill()
		return fmt.Errorf("hark message send: %s", strings.TrimSpace(eb.String()))
	}
	return nil
}
