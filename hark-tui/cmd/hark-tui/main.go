package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

const usage = `hark tui: a terminal UI for one hark session, for the user; agents don't run it.

Usage: hark tui [--title TEXT] [--runtime R] [--model M] [--effort LEVEL] [--cwd DIR] [--system FILE] [--script FILE]
       hark tui ID

A terminal UI for one hark session. Without ID it opens a new session, with the
flags of hark session new; the session is created when the first message is
sent, so quitting before that leaves none behind. With ID it attaches to that
session and replays its history first.

The terminal window's title is [project] session title, and follows a rename.
The project is the folder before the first main, master, repo or worktrees in
the session's cwd, else the cwd's last folder. An untitled session shows as
"New session".

The status bar, the bottom row, starts with the session's ID, once it has one.
It is left out whole where the window is too narrow for it.

Beside each command are the time it took and about how many thousand tokens it
and its output added to the conversation, such as 1.2s · ~00.3k.
On "Ran N commands" these are the sums.

Keys:
  Enter                         send the message, and go back to the end; the
                                first one of a new session creates it, and
                                goes back into the input if the server
                                refuses to
  Shift-Enter, Alt-Enter, Ctrl-J
                                start a new line
  Ctrl-V                        paste: an image in the clipboard (wl-paste, or
                                xclip under X) goes in as [image n], with its
                                thumbnail below the text, else the text does;
                                Backspace or Delete on a tag drops the image
  Ctrl-R                        send the latest message that wasn't sent again,
                                once the stream is live and caught up
  Esc                           interrupt the running turn
  PgUp, PgDn, the mouse wheel   scroll; scrolled up, the view stays put, and
                                the input box's top edge (in a very short
                                window, the status bar) says how many lines
                                are below, in amber once something new
                                arrives
                                at the end, the view follows new text, but
                                stops once a reply's first line is at the top,
                                so that you can read it from its start; it goes
                                on when the reply is finished, if all of it
                                fits the view
  End (empty input), Ctrl-End   go back to the end, and follow it again; the
                                same reply doesn't stop the view twice
  click on "Ran N commands"     show the commands below it, or hide them again;
                                the view then stays put when new text arrives,
                                until you go back to the end; a double-click
                                shows or hides them too, and selects a word
  drag with the mouse           select text; at the top or bottom edge it
                                scrolls; most terminals still select natively
                                with Shift held down
                                while text is selected, the view stays put,
                                and a menu takes the place of the status bar;
                                until it closes, the keyboard does only what
                                follows, so Ctrl-C doesn't quit:
                                c copies the text to the clipboard (OSC 52,
                                and wl-copy or xclip when there is one),
                                without the line breaks that wrapping added;
                                q quotes it at the end of the input;
                                the key of a selection_menu entry (see
                                Settings) adds its text to the input;
                                Esc or a click clears the selection, and goes
                                back to the end if the view was there before
  click on the session ID       copy it, as c copies a selection
  double-click                  select a word, path or URL
  triple-click                  the sentence; in code or output, the line
  quadruple-click               the paragraph, list item, table cell or code
                                block; after any of these, dragging with the
                                button still down adds whole words
  Ctrl-C, Ctrl-D                quit; the session keeps running

Settings are in $XDG_CONFIG_HOME/hark/tui.toml, else ~/.config/hark/tui.toml,
next to hark.toml, read at start. Without the file they are the defaults; an
unknown key or a bad value is an error. hark-tui/examples/tui.toml in hark's
repository has both settings:

  time_format = "%m/%d/%Y · %-I:%M %p"
      The time under each message, when the server received it, and
      at the start of each turn's end line, when the turn ended, both in this
      machine's time zone. Codes: %Y %y year, %m month, %d %e day (%e padded
      with a space), %b %B month's name, %a %A weekday, %H %I hour (24 or 12),
      %M minute, %S second, %p AM or PM, %Z time zone, %% a %. A - drops the
      leading zero of %y %m %d %H %I %M %S, as in %-I. Any other code, an
      empty format or a line break is refused.

  [[selection_menu]]
  key = "w"
  insert = "wdym?"
  quote = true
      An entry of the menu on selected text; repeat the table for more.
      There are none by default. They follow [c]opy and [q]uote in file
      order, labelled with their text: [w]dym?, or [x] wdym? when the key
      isn't in it. A label shows line breaks and runs of spaces as one
      space, and is cut after 20 columns. The key adds insert at the end of
      the input, on a new line after what is there, and never sends: type on,
      or press Enter. With quote = true (default false) the selected text
      goes first, as q quotes it, then an empty line, then insert. key is
      one printable character, not a space, and not c, q or another entry's;
      insert must not be blank.

It talks to HARK_SERVER as the user, with HARK_SERVER_TOKEN over TCP, and
labels its events with HARK_CLIENT, else hark-tui. It ignores
HARK_SESSION_TOKEN, so a session it creates has no spawner.
`

type environment struct {
	getenv   func(string) string
	stdout   io.Writer
	stderr   io.Writer
	terminal bool
	timeout  time.Duration
	run      func(*model) error
}

type options struct {
	id      string
	session api.NewSession
	system  string
	script  string
}

type usageError struct{ error }

var errHelp = errors.New("help requested")

func main() {
	os.Exit(run(os.Args[1:], processEnvironment(quitGrace)))
}

func processEnvironment(grace time.Duration) environment {
	return environment{
		getenv:   os.Getenv,
		stdout:   os.Stdout,
		stderr:   os.Stderr,
		terminal: term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()),
		timeout:  requestTimeout,
		run:      func(m *model) error { return runInTerminal(m, grace) },
	}
}

func run(args []string, env environment) int {
	opts, err := parse(args)
	var usageErr usageError
	switch {
	case errors.Is(err, errHelp):
		io.WriteString(env.stdout, usage)
		return 0
	case errors.As(err, &usageErr):
		fmt.Fprintf(env.stderr, "error: %v\n\n%s", usageErr.error, usage)
		return 2
	}
	if !env.terminal {
		fmt.Fprintln(env.stderr, "error: hark tui needs a terminal")
		return 1
	}
	m, err := open(context.Background(), env, opts)
	if err != nil {
		fmt.Fprintf(env.stderr, "error: %v\n", err)
		return 1
	}
	err = env.run(m)
	m.cancel()
	switch {
	case m.isNew():
	case m.archived():
		fmt.Fprintf(env.stderr, "session %s is archived; bring it back with: hark session unarchive %s\n", m.session.SessionID, m.session.SessionID)
	case !m.killed():
		fmt.Fprintf(env.stderr, "session %s keeps running; reattach with: hark tui %s\n", m.session.SessionID, m.session.SessionID)
	}
	if err != nil {
		fmt.Fprintf(env.stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func parse(args []string) (options, error) {
	var opts options
	fs := flag.NewFlagSet("hark tui", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.session.Title, "title", "", "")
	fs.StringVar(&opts.session.Runtime, "runtime", "", "")
	fs.StringVar(&opts.session.Model, "model", "", "")
	fs.StringVar(&opts.session.Effort, "effort", "", "")
	fs.StringVar(&opts.session.Cwd, "cwd", "", "")
	fs.StringVar(&opts.system, "system", "", "")
	fs.StringVar(&opts.script, "script", "", "")
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return opts, errHelp
			}
			return opts, usageError{err}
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
	if len(positional) > 1 {
		return opts, usageError{fmt.Errorf("want at most one session ID, got %d arguments", len(positional))}
	}
	if len(positional) == 1 {
		opts.id = positional[0]
		set := false
		fs.Visit(func(*flag.Flag) { set = true })
		if set {
			return opts, usageError{errors.New("the flags are for a new session; give either flags or an ID")}
		}
	}
	return opts, nil
}

func open(ctx context.Context, env environment, opts options) (*model, error) {
	cfg, err := loadConfig(env.getenv)
	if err != nil {
		return nil, err
	}
	server, err := client.ServerAddress(env.getenv)
	if err != nil {
		return nil, err
	}
	label := env.getenv("HARK_CLIENT")
	if label == "" {
		label = "hark-tui"
	}
	c, err := client.New(server, label, "", env.getenv("HARK_SERVER_TOKEN"))
	if err != nil {
		return nil, err
	}
	starting, cancel := context.WithTimeout(ctx, env.timeout)
	defer cancel()
	var request api.NewSession
	var session api.Session
	if opts.id == "" {
		if request, err = newSessionRequest(server, opts); err != nil {
			return nil, err
		}
		session.Title = request.Title
		session.Cwd, err = c.CheckNewSession(starting, request)
	} else {
		session, err = c.Session(starting, opts.id)
	}
	if err != nil {
		return nil, requestError(starting, err)
	}
	m := newModel(ctx, c, label, session)
	m.request = request
	m.styles.clock.format = cfg.TimeFormat
	m.configured = cfg.menuItems()
	m.copier = copier(clipboardCommand(env.getenv, exec.LookPath))
	m.paster = imagePaster(env.getenv, exec.LookPath)
	return m, nil
}

func newSessionRequest(server string, opts options) (api.NewSession, error) {
	s := opts.session
	var err error
	if s.Cwd, err = client.RequestCwd(server, s.Cwd); err != nil {
		return s, err
	}
	if opts.system != "" {
		prompt, err := readText(opts.system)
		if err != nil {
			return s, err
		}
		s.SystemPrompt = string(prompt)
	}
	if opts.script != "" {
		script, err := readText(opts.script)
		if err != nil {
			return s, err
		}
		s.Script = string(script)
	}
	return s, nil
}

// readText refuses what a request can't carry, which the server would refuse only at the first message.
func readText(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err == nil && !utf8.Valid(data) {
		err = fmt.Errorf("%s is not UTF-8 text", path)
	}
	return data, err
}
