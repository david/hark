// The program hark-server runs hark's server, and the commands of its sessions. hark, a client of the server like any
// other, is a program of its own.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

type command struct {
	name    string
	args    string
	summary string
	about   string
	run     func(fs *flag.FlagSet, args []string, out io.Writer) error
	hidden  bool
}

func (c command) synopsis() string {
	return strings.TrimSpace("hark-server " + c.name + " " + c.args)
}

var commands = []command{runCommand, mwRunCommand, mwExecCommand, runnerCommand}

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
	switch args[0] {
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage())
		return 0
	case "--version":
		if err := printVersion(stdout); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	cmd, rest, ok := lookup(args)
	if !ok {
		fmt.Fprintf(stderr, "error: unknown command %q\n\n%s", strings.Join(args[:min(2, len(args))], " "), usage())
		return 2
	}
	fs := flag.NewFlagSet("hark-server "+cmd.name, flag.ContinueOnError)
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

func usage() string {
	var b strings.Builder
	b.WriteString(`hark-server: run hark's server, which runs the agent sessions. The user starts it, agents don't: they use hark.
Errors: stderr "error: ...", exit 1; bad usage: exit 2 and that command's usage.
Next: hark-server CMD --help has a command's flags, output and edge cases; hark-server --version prints this program's version.
`)
	for _, cmd := range commands {
		if !cmd.hidden {
			fmt.Fprintf(&b, "\n%s\n    %s\n", cmd.synopsis(), cmd.summary)
		}
	}
	return b.String()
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
