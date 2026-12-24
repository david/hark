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
	"uuid"

	"github.com/charmbracelet/x/term"

	"hark/client"
)

const usage = `hark tui: a terminal UI for one hark session, for the user; agents run only hark tui switch ID, which shows session ID in the user's window.

Usage: hark tui [--title TEXT] [--runtime R] [--model M] [--effort LEVEL] [--cwd DIR] [--system FILE] [--script FILE]
       hark tui ID
       hark tui switch ID

A terminal UI for one hark session. Without ID it opens a new session, with the
flags of hark session new; the session is created when the first message is
sent, so quitting before that leaves none behind. With ID it attaches to that
session and replays its history first.

The terminal window's title is [project] session title, and follows a rename.
The project is the folder before the first main, master, repo or worktrees in
the session's cwd, else the cwd's last folder. An untitled session shows as
"New session".

hark tui switch ID, for agents, has the window the user is typing in show
session ID: run it when the user asks to see or go to another session. Every
other form of hark tui is for the user.
  - It switches $HARK_WINDOW_ID, which is set in the bash calls of a turn that
    a message typed in hark tui started, and is that message's window. In a
    turn started by anything else, such as hark message send or a subagent's
    notice, it isn't set, and the command fails.
  - To switch later, such as when a subagent is done, note the ID when the
    user asks, and run HARK_WINDOW_ID=<that ID> hark tui switch ID then.
  - It prints {"sessionId":ID,"delivered":true}. Delivered doesn't mean
    switched: the window waits while the user has something in the input, and
    the latest switch counts. A machine that just went to sleep may still
    count as connected.
  - It fails with error: ... and exit status 1 when session ID doesn't exist,
    and at once when the window was closed, already shows another session, or
    is reconnecting; only the last is worth trying again, after a few seconds.
  - It refuses a killed or archived session, also to go back to one, as its
    agent couldn't switch the window back. To read one, the user can run
    hark tui ID in another window. If the session is killed or archived while
    the switch waits, the window stays and tells the user.
  - Only the agent of the session the window shows can switch it. The window
    keeps its ID, so to go back the user asks the agent of the session shown
    then. The session that was left keeps running.

With text or images in the input the window stays, and the status bar says
which session is waiting, until the input is empty; a message sent with Enter
then still goes to the session on screen. Messages to a session the window no
longer shows are still sent to it. While one that failed is left there, the
status bar says unsent message in "TITLE"; Ctrl-R sends it again once the window
is back there.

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
  PgUp, PgDn, the mouse wheel   scroll; scrolled up, the view stays put
  End (empty input), Ctrl-End   go back to the end, and follow it again
  drag with the mouse           select text and copy it to the clipboard
                                (OSC 52, and wl-copy or xclip when there is
                                one); at the top or bottom edge it scrolls;
                                most terminals still select natively with
                                Shift held down
  Ctrl-C, Ctrl-D                quit; the session keeps running

Settings are in $XDG_CONFIG_HOME/hark/tui.toml, else ~/.config/hark/tui.toml,
next to hark.toml, read at start. Without the file they are the defaults; an
unknown key or a bad value is an error. doc/examples/tui.toml in hark's
repository has the one key:

  time_format = "%m/%d/%Y · %-I:%M %p"
      The time under each message, when the server received it, and
      at the start of each turn's end line, when the turn ended, both in this
      machine's time zone. Codes: %Y %y year, %m month, %d %e day (%e padded
      with a space), %b %B month's name, %a %A weekday, %H %I hour (24 or 12),
      %M minute, %S second, %p AM or PM, %Z time zone, %% a %. A - drops the
      leading zero of %y %m %d %H %I %M %S, as in %-I. Any other code, an
      empty format or a line break is refused.

It talks to HARK_SERVER as the user, with HARK_SERVER_TOKEN over TCP, and
labels its events with HARK_CLIENT, else hark-tui. It ignores
HARK_SESSION_TOKEN, so a session it creates has no spawner. Only hark tui
switch calls as the session, with HARK_SESSION_ID and HARK_SESSION_TOKEN.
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
	session client.NewSession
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
	if len(args) > 0 && args[0] == "switch" {
		return runSwitch(args[1:], env)
	}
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
	for _, line := range m.unsentElsewhere() {
		fmt.Fprintln(env.stderr, line)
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
	c, err := client.New(server, label, "", env.getenv("HARK_SERVER_TOKEN"), client.WithWindow(uuid.New().String()))
	if err != nil {
		return nil, err
	}
	starting, cancel := context.WithTimeout(ctx, env.timeout)
	defer cancel()
	var request client.NewSession
	var session client.Session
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
	m.copier = copier(clipboardCommand(env.getenv, exec.LookPath))
	m.paster = imagePaster(env.getenv, exec.LookPath)
	return m, nil
}

func newSessionRequest(server string, opts options) (client.NewSession, error) {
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
