package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"

	"hark/client"
)

type command struct {
	name    string
	args    string
	summary string
	about   string
	// inSystemPrompt puts the command's synopsis and summary in a top-level session's system prompt.
	inSystemPrompt bool
	run            func(fs *flag.FlagSet, args []string, out io.Writer) error
	hidden         bool
}

func (c command) synopsis() string {
	return strings.TrimSpace("hark " + c.name + " " + c.args)
}

// commands is set in init: server run reads it, through the system prompt it builds.
var commands []command

func init() {
	commands = []command{serverRunCommand, serverVersionCommand, sessionNewCommand, sessionForkCommand, sessionListCommand, sessionShowCommand, sessionTitleCommand, sessionCompactCommand, sessionHistoryCommand, sessionInterruptCommand, sessionKillCommand, sessionArchiveCommand, sessionUnarchiveCommand, sessionSubscribeCommand, sessionUnsubscribeCommand, messageSendCommand, messageReadCommand, contextAddCommand, contextReplaceCommand, contextCommand, skillAddCommand, skillReadCommand, eventsAppendCommand, eventsCommand, runCommand, mwRunCommand, execCommand, runnerCommand}
}

type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }

var errHelp = errors.New("help requested")

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage())
		return 2
	}
	if isHelp(args[0]) || args[0] == "help" {
		fmt.Fprint(stdout, usage())
		return 0
	}
	if len(args) == 1 && args[0] == "--version" {
		if err := printVersion(stdout); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	cmd, rest, ok := lookup(args)
	if !ok {
		if g, ok := findGroup(args[0]); ok {
			if len(args) == 2 && isHelp(args[1]) {
				fmt.Fprint(stdout, groupUsage(g))
				return 0
			}
			if len(args) > 1 {
				fmt.Fprintf(stderr, "error: unknown command %q\n\n", strings.Join(args[:2], " "))
			}
			fmt.Fprint(stderr, groupUsage(g))
			return 2
		}
		if path, ok := external(args[0]); ok {
			err := syscall.Exec(path, append([]string{"hark-" + args[0]}, args[1:]...), os.Environ())
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stderr, "error: unknown command %q\n\n%s", strings.Join(args[:min(2, len(args))], " "), usage())
		return 2
	}
	fs := flag.NewFlagSet("hark "+cmd.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	err := cmd.run(fs, rest, stdout)
	var usageErr usageError
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errHelp):
		printCommandUsage(stdout, cmd, fs)
		return 0
	case errors.As(err, &usageErr):
		fmt.Fprintf(stderr, "error: %v\n\n", usageErr.err)
		printCommandUsage(stderr, cmd, fs)
		return 2
	default:
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
}

func lookup(args []string) (command, []string, bool) {
	for _, cmd := range commands {
		words := strings.Fields(cmd.name)
		if len(args) >= len(words) && slices.Equal(args[:len(words)], words) {
			return cmd, args[len(words):], true
		}
	}
	return command{}, nil, false
}

func external(name string) (string, bool) {
	if name == "" || strings.HasPrefix(name, "-") || strings.Contains(name, "/") {
		return "", false
	}
	for _, cmd := range commands {
		if strings.Fields(cmd.name)[0] == name {
			return "", false
		}
	}
	path, err := exec.LookPath("hark-" + name)
	if err != nil {
		return "", false
	}
	return path, true
}

func parse(fs *flag.FlagSet, args []string, positionals int) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, errHelp
			}
			return nil, usageError{err}
		}
		rest := fs.Args()
		if consumed := len(args) - len(rest); consumed > 0 && args[consumed-1] == "--" {
			positional = append(positional, rest...)
			break
		}
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	if positionals >= 0 && len(positional) != positionals {
		return nil, usageError{fmt.Errorf("want %d arguments, got %d", positionals, len(positional))}
	}
	return positional, nil
}

func connect(options ...client.Option) (*client.Client, error) {
	server, err := client.ServerAddress(os.Getenv)
	if err != nil {
		return nil, err
	}
	return client.New(server, os.Getenv("HARK_CLIENT"), os.Getenv("HARK_SESSION_TOKEN"), os.Getenv("HARK_SERVER_TOKEN"), options...)
}

func printCommandUsage(w io.Writer, cmd command, fs *flag.FlagSet) {
	fmt.Fprintf(w, "Usage: %s\n\n%s\n", cmd.synopsis(), cmd.about)
	hasFlags := false
	fs.VisitAll(func(*flag.Flag) { hasFlags = true })
	if hasFlags {
		fmt.Fprint(w, "\nFlags:\n")
		fs.SetOutput(w)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
	}
}
