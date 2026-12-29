// Package clienttest is for the tests of programs that are built on hark. It gives them a hark server, which is a
// program of its own, so that they need nothing of the server's code. It uses only the standard library.
package clienttest

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	client "github.com/david/hark/hark-client"
)

// BinVariable names the directory that has the programs that tests start. ./check builds them and sets it.
const BinVariable = "HARK_TEST_BIN"

// programs are all wanted, also by a test that starts only some: what is missing here would be looked for on PATH, which
// may have the real one.
var programs = []string{"testserver", "hark", "hark-server", "hark-claude", "hark-claude-compact", "claude"}

// Bin returns the directory of the programs that tests start. Without them the test fails.
func Bin(t testing.TB) string {
	t.Helper()
	dir, err := bin()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func bin() (string, error) {
	dir := os.Getenv(BinVariable)
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("%s is %q, but this test starts programs that have to be built first, and it has to name their directory: run ./check, or ./check PROJECT PACKAGE for the tests of one package", BinVariable, dir)
	}
	for _, name := range programs {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
			return "", fmt.Errorf("the program %s, which tests start, isn't in %s=%s: run ./check, which builds it", name, BinVariable, dir)
		}
	}
	return dir, nil
}

// Path is a PATH that has the programs that tests start before all else.
func Path(bin string) string {
	return bin + string(os.PathListSeparator) + os.Getenv("PATH")
}

// Dir returns a new directory for a server, with the server's home in it. Its path is short, as a socket's has to be.
func Dir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Mkdir(filepath.Join(dir, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Options are how a server is started.
type Options struct {
	// Env is added to the environment of all that the server starts, which is otherwise the test's.
	Env []string
	// Token has the server listen on TCP too, for requests with this token.
	Token string
	// Clock is a second later each time the server looks at it, unless it is one of the clocks below.
	Clock string
	// RandomIDs are for a server that talks to something that keeps them. Otherwise they count up from 1.
	RandomIDs bool
	// Model and Effort are the defaults of new sessions, the server's own when they are empty.
	Model, Effort string
	// HoldLimit is how long a command may hold the next turn, the server's default when it is 0.
	HoldLimit time.Duration
}

const (
	// RealClock is the time.
	RealClock = "real"
	// StillClock moves only with Server.Advance, from Epoch.
	StillClock = "still"
)

// Epoch is when a server's clock starts, unless it is the real one.
var Epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// Query is one for a database, on which Args are ?1, ?2 and so on.
type Query struct {
	DB   string
	SQL  string
	Args []string
	// Exec is for statements that give no rows.
	Exec bool
	// Keep leaves the database open for the next query, as a program that goes on does.
	Keep bool
}

// Event is a stored one, as far as a notice is made from it.
type Event struct {
	Type, Metadata, Data string
}

// Request is what the program testserver is asked, in a line of JSON on its stdin. It does the one that is set, and
// answers with a Reply on its stdout.
type Request struct {
	Start   *Options
	Stop    bool
	Advance time.Duration
	Query   *Query
	Notice  *Event
}

type Reply struct {
	Error string
	// URL is where the server listens on TCP.
	URL string
	// Hark is the hark-server that runs the sessions' commands.
	Hark string
	Rows [][]string
	Text string
}

// Server is a hark server in a directory, with its socket, its database and the settings files that a test puts there.
// Its IDs and its clock go on when it is started again.
type Server struct {
	Dir, Socket, Home string
	// URL and Hark are as in Reply.
	URL, Hark string

	cmd     *exec.Cmd
	log     *os.File
	mu      sync.Mutex
	in      io.WriteCloser
	out     *bufio.Reader
	running bool
}

// New returns a server that isn't started yet, and stops it at the end of the test.
func New(t testing.TB, dir string) *Server {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
		if t.Failed() {
			t.Logf("the server's log:\n%s", s.Log())
		}
	})
	return s
}

// Open is New for a caller that has no testing.TB, which has to Close the server.
func Open(dir string) (*Server, error) {
	bin, err := bin()
	if err != nil {
		return nil, err
	}
	s := &Server{Dir: dir, Socket: filepath.Join(dir, "hark.sock"), Home: filepath.Join(dir, "home")}
	if len(s.Socket) >= 100 {
		return nil, fmt.Errorf("socket path %s is 100 bytes or more; set TMPDIR to a shorter directory", s.Socket)
	}
	if s.log, err = os.OpenFile(filepath.Join(dir, ".server.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err != nil {
		return nil, err
	}
	s.cmd = command(bin, "testserver", dir)
	s.cmd.Stderr = s.log
	out, err := s.cmd.StdoutPipe()
	if err == nil {
		s.out = bufio.NewReader(out)
		s.in, err = s.cmd.StdinPipe()
	}
	if err == nil {
		err = s.cmd.Start()
	}
	if err != nil {
		s.log.Close()
		return nil, err
	}
	return s, nil
}

func (s *Server) ask(request Request) (Reply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var reply Reply
	line, err := json.Marshal(request)
	if err != nil {
		return reply, err
	}
	if _, err = s.in.Write(append(line, '\n')); err == nil {
		line, err = s.out.ReadBytes('\n')
	}
	if err != nil {
		return reply, fmt.Errorf("the test server is gone: %w; its log:\n%s", err, s.Log())
	}
	if err := json.Unmarshal(line, &reply); err != nil {
		return reply, err
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	return reply, nil
}

// Start returns once the server answers.
func (s *Server) Start(o Options) error {
	reply, err := s.ask(Request{Start: &o})
	if err == nil {
		s.URL, s.Hark, s.running = reply.URL, reply.Hark, true
	}
	return err
}

// Stop returns once the server has ended all turns, and with the error that it ended with.
func (s *Server) Stop() error {
	s.running = false
	_, err := s.ask(Request{Stop: true})
	return err
}

// Close stops the server, if it is running, and ends its process.
func (s *Server) Close() error {
	defer s.log.Close()
	var stopped error
	if s.running {
		stopped = s.Stop()
	}
	s.in.Close()
	// Also after a stop without an error, as the race detector tells of a race only then.
	if err := s.cmd.Wait(); err != nil {
		return errors.Join(stopped, fmt.Errorf("the test server ended with %w; its log:\n%s", err, s.Log()))
	}
	return stopped
}

// Log is what the server and its runners have logged.
func (s *Server) Log() string {
	data, _ := os.ReadFile(s.log.Name())
	return string(data)
}

// Advance moves a StillClock.
func (s *Server) Advance(d time.Duration) error {
	_, err := s.ask(Request{Advance: d})
	return err
}

// Query returns the rows of a query, each value as text.
func (s *Server) Query(q Query) ([][]string, error) {
	reply, err := s.ask(Request{Query: &q})
	return reply.Rows, err
}

// NoticeText is what a session that is subscribed to the event is sent.
func (s *Server) NoticeText(e Event) (string, error) {
	reply, err := s.ask(Request{Notice: &e})
	return reply.Text, err
}

// WaitReady makes a request rather than only dialing: the socket accepts connections before migrations finish.
func WaitReady(socket string, stopped <-chan struct{}) error {
	deadline := time.Now().Add(30 * time.Second)
	http := client.HTTP(socket)
	http.Timeout = 5 * time.Second
	for {
		resp, err := http.Get("http://hark/")
		if err == nil {
			return resp.Body.Close()
		}
		select {
		case <-stopped:
			return errors.New("server stopped")
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return errors.New("no server on " + socket + " after 30s")
		}
	}
}

func command(bin, program string, args ...string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(bin, program), args...)
	cmd.Env = append(os.Environ(), "PATH="+Path(bin))
	if _, set := os.LookupEnv("GORACE"); !set {
		cmd.Env = append(cmd.Env, noRaceExitSleep)
	}
	return cmd
}

// Output runs one of the programs that tests start and returns what it prints.
func Output(t testing.TB, program string, args ...string) string {
	t.Helper()
	out, err := command(Bin(t), program, args...).Output()
	if err != nil {
		t.Fatalf("%s %s: %v", program, strings.Join(args, " "), err)
	}
	return string(out)
}
