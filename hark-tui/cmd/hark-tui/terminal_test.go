package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	api "github.com/david/hark/hark-api"
)

// terminalTUI is hark-tui as its own process in a real terminal, a pseudo-terminal whose other end the test holds.
type terminalTUI struct {
	t      *testing.T
	far    *os.File
	near   *os.File
	before *unix.Termios
	cmd    *exec.Cmd
	exited chan struct{}

	mu     sync.Mutex
	output strings.Builder
}

// The terminal sends its SIGHUP to the process it controls, so a process it doesn't control never gets one.
func startInTerminal(t *testing.T, s *testServer, controlling bool, grace time.Duration, id string) *terminalTUI {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	far := os.NewFile(uintptr(fd), "ptmx")
	t.Cleanup(func() { far.Close() })
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	near, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { near.Close() })
	p := &terminalTUI{t: t, far: far, near: near, exited: make(chan struct{})}
	p.resize(100, 30)
	p.before = p.mode()
	p.cmd = exec.Command("hark-tui", id)
	p.cmd.Env = append(os.Environ(), "HOME="+s.Home, "XDG_CONFIG_HOME=", "HARK_SERVER="+s.address, "HARK_CLIENT=", "TERM=xterm-256color", "TEST_QUIT_GRACE="+grace.String())
	p.cmd.Stdin, p.cmd.Stdout, p.cmd.Stderr = near, near, near
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: controlling}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		p.cmd.Wait()
		close(p.exited)
	}()
	t.Cleanup(func() {
		p.cmd.Process.Kill()
		<-p.exited
	})
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := far.Read(buf)
			p.mu.Lock()
			p.output.Write(buf[:n])
			p.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	p.waitFor("scripted")
	return p
}

func (p *terminalTUI) control(do func(fd int) error) {
	p.t.Helper()
	raw, err := p.near.SyscallConn()
	if err != nil {
		p.t.Fatal(err)
	}
	var failed error
	if err := errors.Join(raw.Control(func(fd uintptr) { failed = do(int(fd)) }), failed); err != nil {
		p.t.Fatal(err)
	}
}

func (p *terminalTUI) mode() (mode *unix.Termios) {
	p.t.Helper()
	p.control(func(fd int) (err error) {
		mode, err = unix.IoctlGetTermios(fd, unix.TCGETS)
		return err
	})
	return mode
}

func (p *terminalTUI) resize(columns, rows uint16) {
	p.t.Helper()
	p.control(func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: columns, Row: rows})
	})
}

func (p *terminalTUI) waitFor(want string) {
	p.t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		p.mu.Lock()
		output := p.output.String()
		p.mu.Unlock()
		if strings.Contains(output, want) {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("no %q after %s; the output: %q", want, waitTimeout, output)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (p *terminalTUI) send(keys string) {
	p.t.Helper()
	if _, err := p.far.WriteString(keys); err != nil {
		p.t.Fatal(err)
	}
}

func (p *terminalTUI) wait() *os.ProcessState {
	p.t.Helper()
	select {
	case <-p.exited:
		return p.cmd.ProcessState
	case <-time.After(waitTimeout):
		p.t.Fatalf("hark-tui still runs after %s", waitTimeout)
		return nil
	}
}

func (p *terminalTUI) checkModeRestored() {
	p.t.Helper()
	if after := p.mode(); !reflect.DeepEqual(after, p.before) {
		p.t.Errorf("the terminal's mode is %+v, want %+v as before", after, p.before)
	}
}

// stall stops reading the terminal and fills it, so that the next write to it blocks.
func (p *terminalTUI) stall() {
	p.t.Helper()
	p.far.SetReadDeadline(time.Now())
	fd, err := unix.Open(p.near.Name(), unix.O_WRONLY|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		p.t.Fatal(err)
	}
	defer unix.Close(fd)
	// The kernel moves what is written on in the background, which can make a little room again.
	for quiet := 0; quiet < 5; {
		_, err := unix.Write(fd, []byte("x"))
		switch {
		case err == nil:
			quiet = 0
		case errors.Is(err, unix.EAGAIN):
			quiet++
			time.Sleep(5 * time.Millisecond)
		case !errors.Is(err, unix.EINTR):
			p.t.Fatal(err)
		}
	}
}

func newSession(t *testing.T, s *testServer) string {
	t.Helper()
	id, err := s.client().NewSession(t.Context(), api.NewSession{Runtime: "scripted", Script: "reply hi there\n", Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTheTUIEndsWhenItsTerminalCloses(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	id := newSession(t, s)
	for name, controlling := range map[string]bool{"with SIGHUP": true, "without SIGHUP": false} {
		t.Run(name, func(t *testing.T) {
			p := startInTerminal(t, s, controlling, waitTimeout, id)
			p.far.Close()
			p.wait()
		})
	}
}

func TestSIGTERMEndsATUIWhoseTerminalStoppedReading(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	p := startInTerminal(t, s, true, 100*time.Millisecond, newSession(t, s))
	p.stall()
	p.cmd.Process.Signal(syscall.SIGTERM)
	if state := p.wait(); state.ExitCode() != 1 {
		t.Errorf("hark-tui ended with %s, want exit status 1: it was forced to end", state)
	}
	p.checkModeRestored()
}

func TestSIGTERMQuitsCleanlyWhileTheTerminalIsRead(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	p := startInTerminal(t, s, true, waitTimeout, newSession(t, s))
	p.cmd.Process.Signal(syscall.SIGTERM)
	if state := p.wait(); state.ExitCode() != 0 {
		t.Errorf("hark-tui ended with %s, want exit status 0", state)
	}
	p.checkPointerReset(t)
	p.checkModeRestored()
}

func TestKeysPasteResizeAndQuitWorkInARealTerminal(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	id := newSession(t, s)
	p := startInTerminal(t, s, true, waitTimeout, id)
	if reflect.DeepEqual(p.mode(), p.before) {
		t.Error("the terminal isn't in raw mode")
	}
	p.resize(120, 41)
	p.waitFor("\x1b[41;")
	p.send("typed \x1b[200~and pasted\x1b[201~\r")
	if e := s.await(id, "message-received", 1)[0]; !strings.Contains(string(e.Data), `"typed and pasted"`) {
		t.Errorf("got %s", e.Data)
	}
	p.waitFor("hi there")
	p.send("\x03")
	if state := p.wait(); state.ExitCode() != 0 {
		t.Errorf("hark-tui ended with %s, want exit status 0", state)
	}
	p.checkPointerReset(t)
	p.checkModeRestored()
}

func TestTheHandPointerIsWrittenAndResetInARealTerminal(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	for _, stop := range map[string]func(*terminalTUI){
		"Ctrl-C":  func(p *terminalTUI) { p.send("\x03") },
		"SIGTERM": func(p *terminalTUI) { p.cmd.Process.Signal(syscall.SIGTERM) },
	} {
		id, err := s.client().NewSession(t.Context(), api.NewSession{Runtime: "scripted", Cwd: s.dir, Script: `bash {"command":"true","description":"One"}
bash {"command":"true","description":"Two"}
reply hi there
`})
		if err != nil {
			t.Fatal(err)
		}
		p := startInTerminal(t, s, true, waitTimeout, id)
		p.waitFor("\x1b[?1003h")
		p.send("go\r")
		p.waitFor("Ran 2 commands")
		p.send("\x1b[<35;10;6M")
		p.waitFor(string(handPointer))
		stop(p)
		p.wait()
		p.checkPointerReset(t)
	}
}
