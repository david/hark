package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

const (
	quitGrace    = time.Second
	restoreGrace = 100 * time.Millisecond
)

var errTerminalClosed = errors.New("the terminal closed")

// Bubble Tea takes the end of its input for a quiet stop and runs on without it. In raw mode a terminal's input ends only
// when the terminal is gone, so that is an error here, which ends the program.
//
// A command run with tea.ExecProcess needs Stdin = os.Stdin: it would get this wrapper as a pipe, not the terminal, and hang.
type terminalInput struct{ *os.File }

func (t terminalInput) Read(p []byte) (int, error) {
	n, err := t.File.Read(p)
	if errors.Is(err, io.EOF) {
		err = errTerminalClosed
	}
	return n, err
}

// A terminal keeps a pointer shape for each of its two screens, so the alternate one's is reset before Bubble Tea leaves
// it, however it comes to that.
type terminalOutput struct{ *os.File }

func (t terminalOutput) Write(p []byte) (int, error) {
	leave := []byte(ansi.ResetModeAltScreenSaveCursor)
	if !bytes.Contains(p, leave) {
		return t.File.Write(p)
	}
	if _, err := t.File.Write(bytes.Replace(p, leave, append([]byte(normalPointer), leave...), 1)); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (t terminalOutput) WriteString(s string) (int, error) { return t.Write([]byte(s)) }

func runInTerminal(m *model, grace time.Duration) error {
	saved, err := term.GetState(os.Stdin.Fd())
	if err != nil {
		return err
	}
	exitOnSIGTERM(saved, grace)
	_, err = tea.NewProgram(m, tea.WithInput(terminalInput{os.Stdin}), tea.WithOutput(terminalOutput{os.Stdout})).Run()
	// A shape still waiting to be written goes out once the alternate screen is left.
	io.WriteString(os.Stdout, string(normalPointer))
	return err
}

// Bubble Tea quits on SIGTERM, but its quit writes to the terminal, which blocks for good when nothing reads the other
// end. The watch lasts until the process ends, as what run prints after the program can block the same way. SIGHUP needs
// none: nothing catches it, so it ends the process at once.
func exitOnSIGTERM(saved *term.State, grace time.Duration) {
	terminated := make(chan os.Signal, 1)
	signal.Notify(terminated, syscall.SIGTERM)
	go func() {
		<-terminated
		time.Sleep(grace)
		time.AfterFunc(restoreGrace, func() { os.Exit(1) })
		// Restoring the mode from the background would otherwise stop the process.
		signal.Ignore(syscall.SIGTTOU)
		term.Restore(os.Stdin.Fd(), saved)
		os.Exit(1)
	}()
}
