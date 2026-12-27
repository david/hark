package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"hark/client"
	"hark/settings"
)

const (
	label         = "hark-compactor"
	cacheLifetime = time.Hour
)

type options struct {
	Server     settings.Server   `toml:"server"`
	Idle       settings.Duration `toml:"idle"`
	Deadline   settings.Duration `toml:"deadline"`
	MinTokens  int64             `toml:"min-tokens"`
	Children   bool              `toml:"children"`
	MaxTokens  int64             `toml:"max-tokens"`
	MaxPercent int64             `toml:"max-percent"`
}

var program = settings.Program[options]{
	Table: "compactor",
	Defaults: func() options {
		return options{
			Idle:       settings.Duration{Duration: 55 * time.Minute},
			Deadline:   settings.Duration{Duration: 57 * time.Minute},
			MinTokens:  100_000,
			MaxTokens:  350_000,
			MaxPercent: 50,
		}
	},
	Flags: func(fs *flag.FlagSet, opts *options) {
		fs.DurationVar(&opts.Idle.Duration, "idle", opts.Idle.Duration, "")
		fs.DurationVar(&opts.Deadline.Duration, "deadline", opts.Deadline.Duration, "")
		fs.Int64Var(&opts.MinTokens, "min-tokens", opts.MinTokens, "")
		fs.Int64Var(&opts.MaxTokens, "max-tokens", opts.MaxTokens, "")
		fs.Int64Var(&opts.MaxPercent, "max-percent", opts.MaxPercent, "")
		fs.BoolVar(&opts.Children, "children", opts.Children, "")
	},
	Check: check,
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	opts, err := program.Parse(args, getenv)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, help)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	c, err := newCompactor(opts, getenv, stdout, stderr)
	if err == nil {
		err = c.run(ctx)
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func check(opts options) error {
	switch {
	case opts.Idle.Duration <= 0:
		return fmt.Errorf("invalid --idle %s: want more than 0", opts.Idle)
	case opts.Deadline.Duration <= opts.Idle.Duration:
		return fmt.Errorf("invalid --deadline %s: want more than --idle, %s", opts.Deadline, opts.Idle)
	case opts.Deadline.Duration > cacheLifetime:
		return fmt.Errorf("invalid --deadline %s: want at most %s, when the prompt cache expires", opts.Deadline, cacheLifetime)
	case opts.MinTokens < 0:
		return fmt.Errorf("invalid --min-tokens %d: want 0 or more", opts.MinTokens)
	case opts.MaxTokens < 0:
		return fmt.Errorf("invalid --max-tokens %d: want a number of tokens, or 0 to turn it off", opts.MaxTokens)
	case opts.MaxTokens > 0 && opts.MaxTokens < opts.MinTokens:
		return fmt.Errorf("invalid --max-tokens %d: want at least --min-tokens, %d, or 0 to turn it off", opts.MaxTokens, opts.MinTokens)
	case opts.MaxPercent < 0 || opts.MaxPercent > 100:
		return fmt.Errorf("invalid --max-percent %d: want 1 to 100, or 0 to turn it off", opts.MaxPercent)
	}
	return nil
}

func newCompactor(opts options, getenv func(string) string, stdout, stderr io.Writer) (*compactor, error) {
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
	return &compactor{c: c, opts: opts, now: time.Now, tick: 30 * time.Second, out: stdout, log: stderr, sessions: map[string]*session{}}, nil
}
