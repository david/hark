package main

import (
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"text/template"

	client "github.com/david/hark/hark-client"
)

//go:embed prompt.md
var builtinPrompt string

const label = "hark-titler"

type schedule []int

func (s *schedule) Set(raw string) error {
	turns, err := parseSchedule(raw)
	*s = turns
	return err
}

func (s *schedule) String() string { return fmt.Sprint(*s) }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	opts, err := parseSettings(args, getenv)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, help)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	if opts.printPrompt {
		fmt.Fprint(stdout, builtinPrompt)
		return 0
	}
	t, err := newTitler(opts, getenv, stdout, stderr)
	if err == nil {
		err = t.run(ctx)
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func check(opts options) error {
	switch {
	case strings.TrimSpace(opts.LLM) == "":
		return errors.New(noLLM)
	case len(opts.Schedule) == 0 || slices.Min(opts.Schedule) < 1:
		return fmt.Errorf("invalid schedule %v: %s", opts.Schedule, wantSchedule)
	}
	return nil
}

const (
	wantSchedule = "want positive turn numbers, such as 1,2,4,8"
	noLLM        = `no command to write the titles with. Add one to titler.toml, or give it as --llm CMD:
  llm = 'claude -p --model haiku'
hark-titler/examples/titler.toml in hark's repository has one that stays apart from your Claude Code use.`
)

func parseSchedule(raw string) ([]int, error) {
	var turns []int
	for field := range strings.SplitSeq(raw, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || n < 1 {
			return nil, errors.New(wantSchedule)
		}
		turns = append(turns, n)
	}
	return turns, nil
}

func newTitler(opts options, getenv func(string) string, stdout, stderr io.Writer) (*titler, error) {
	if err := extendPath(opts.ExtraPath); err != nil {
		return nil, err
	}
	getenv, err := client.ClientEnv(getenv, string(opts.Server))
	if err != nil {
		return nil, err
	}
	server, err := client.ServerAddress(getenv)
	if err != nil {
		return nil, err
	}
	c, err := client.New(server, label, "", getenv("HARK_SERVER_TOKEN"))
	if err != nil {
		return nil, err
	}
	prompt, err := loadPrompt(string(opts.Prompt), getenv)
	if err != nil {
		return nil, err
	}
	state := string(opts.State)
	if state == "" {
		if state, err = defaultPath(getenv, "XDG_STATE_HOME", ".local/state", "hark/titler.pos"); err != nil {
			return nil, err
		}
	}
	return &titler{c: c, llm: opts.LLM, schedule: opts.Schedule, prompt: prompt, state: state, out: stdout, log: stderr}, nil
}

func defaultPath(getenv func(string) string, xdg, fallback, name string) (string, error) {
	if dir := getenv(xdg); dir != "" {
		return filepath.Join(dir, name), nil
	}
	home := getenv("HOME")
	if home == "" {
		return "", fmt.Errorf("neither %s nor HOME is set", xdg)
	}
	return filepath.Join(home, fallback, name), nil
}

func loadPrompt(file string, getenv func(string) string) (*template.Template, error) {
	text := builtinPrompt
	name := "the built-in prompt"
	if file == "" {
		if path, err := defaultPath(getenv, "XDG_CONFIG_HOME", ".config", "hark/titler.md"); err == nil {
			if _, err := os.Stat(path); err == nil {
				file = path
			}
		}
	}
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("the prompt: %w", err)
		}
		text, name = string(data), file
	}
	tmpl, err := template.New(name).Option("missingkey=error").Parse(text)
	if err != nil {
		return nil, fmt.Errorf("the prompt %s: %w", name, err)
	}
	if err := tmpl.Execute(io.Discard, promptData{Title: "", Messages: "hello", Turn: 1}); err != nil {
		return nil, fmt.Errorf("the prompt %s: %w", name, err)
	}
	return tmpl, nil
}
