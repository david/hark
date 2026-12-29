package main

import (
	"context"
	"encoding/json/v2"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/david/hark/hark-runner/bash"
	"github.com/david/hark/hark-runner/protocol"
)

var mwRunCommand = command{
	name:    "mw run",
	args:    "[--config FILE] [--max-output SIZE] [--spill-dir DIR] [MW...] < request.json",
	summary: `→ {"exitCode","stdout","stderr"}. Try a bash request through a middleware chain, as the server would run it.`,
	about:   `Run a bash request through a middleware chain here, as the server would, and print the response. The chain is the MW programs given, or else hark.toml's [bash] middleware, around "hark-server mw exec --max-output SIZE --timeout DURATION", with the time limit of hark.toml's [bash] timeout, else 45m. A broken chain prints a failed response (exit code 126), as the agent would get.`,
	run:     mwRun,
}

func mwRun(fs *flag.FlagSet, args []string, out io.Writer) error {
	configFile := fs.String("config", "", "the hark.toml to read (default as for hark-server run)")
	maxOutput := fs.String("max-output", "", "cut each output stream to this size, keeping its start and end (default: hark.toml's [bash] max-output, else 30KiB)")
	spillDir := fs.String("spill-dir", "", "the directory for the full output of a cut stream")
	programs, err := parse(fs, args, -1)
	if err != nil {
		return err
	}
	settings, err := loadConfig(*configFile)
	if err != nil {
		return err
	}
	limit := settings.MaxOutput
	if *maxOutput != "" {
		if limit, err = bash.ParseSize(*maxOutput); err != nil {
			return err
		}
	}
	entries := settings.Middleware
	if len(programs) > 0 {
		entries = nil
		for _, program := range programs {
			entries = append(entries, protocol.Middleware{Program: program})
		}
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	req, err := bash.DecodeRequest(input)
	if err != nil {
		return err
	}
	hark, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	inner := append(bash.ExecArgv(hark, limit, *spillDir), "--timeout", settings.BashTimeout.String())
	chain := bash.Chain{
		Argv:      bash.ChainArgv(entries, inner),
		Dir:       dir,
		Env:       append(os.Environ(), "PATH="+filepath.Dir(hark)+string(os.PathListSeparator)+os.Getenv("PATH")),
		MaxOutput: limit,
	}
	data, err := json.Marshal(chain.Run(ctx, req))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s\n", data)
	return err
}
