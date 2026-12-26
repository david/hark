package client_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hark/client"
	"hark/harktest"
	"hark/harktest/servertest"
	"hark/server"
)

const waitTimeout = 30 * time.Second

// No hark mw exec or claude: these tests need only the scripted runtime's replies.
func startServer(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Mkdir(filepath.Join(dir, "home"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := servertest.Config(dir, harktest.IDs(), harktest.Clock())
	cfg.HarkPath, cfg.Claude.Path = "", "/nonexistent/claude"
	if len(cfg.Socket) >= 100 {
		t.Fatalf("socket path %s is 100 bytes or more; set TMPDIR to a shorter directory", cfg.Socket)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	var runErr error
	go func() {
		runErr = server.Run(ctx, cfg)
		close(stopped)
	}()
	t.Cleanup(func() {
		cancel()
		<-stopped
		if runErr != nil {
			t.Errorf("server: %v", runErr)
		}
	})
	if err := servertest.WaitReady(cfg.Socket, stopped); err != nil {
		t.Fatal(err)
	}
	return cfg.Socket
}

type conns struct {
	mu     sync.Mutex
	open   []*conn
	gate   chan struct{}
	freeze bool
}

type conn struct {
	net.Conn
	frozen bool
	closed chan struct{}
	once   sync.Once
}

func (c *conn) Read(p []byte) (int, error) {
	if c.frozen {
		<-c.closed
		return 0, net.ErrClosed
	}
	return c.Conn.Read(p)
}

func (c *conn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func newConns() *conns {
	gate := make(chan struct{})
	close(gate)
	return &conns{gate: gate}
}

func (cs *conns) dial(ctx context.Context, network, address string) (net.Conn, error) {
	cs.mu.Lock()
	gate := cs.gate
	cs.mu.Unlock()
	select {
	case <-gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	raw, err := (&net.Dialer{}).DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()
	c := &conn{Conn: raw, frozen: cs.freeze, closed: make(chan struct{})}
	cs.open = append(cs.open, c)
	return c, nil
}

func (cs *conns) hold() (release func()) {
	cs.mu.Lock()
	gate := make(chan struct{})
	cs.gate = gate
	open := cs.open
	cs.open = nil
	cs.mu.Unlock()
	for _, c := range open {
		c.Close()
	}
	return func() { close(gate) }
}

type followed struct {
	mu        sync.Mutex
	positions []int64
	texts     []string
	states    []string
	changed   chan struct{}
	done      chan error
}

func follow(t *testing.T, c *client.Client, path string) *followed {
	ctx, cancel := context.WithCancel(context.Background())
	f := &followed{changed: make(chan struct{}, 1), done: make(chan error, 1)}
	go func() {
		f.done <- c.Follow(ctx, path, 0, func(e client.Event) error {
			f.mu.Lock()
			f.positions = append(f.positions, e.Position)
			if e.Name() == "assistant-text-appended" {
				f.texts = append(f.texts, string(e.Data))
			}
			f.mu.Unlock()
			f.notify()
			return nil
		}, func(state client.State, err error) {
			f.mu.Lock()
			switch state {
			case client.Live:
				f.states = append(f.states, "live")
			case client.Reconnecting:
				f.states = append(f.states, "reconnecting: "+err.Error())
			}
			f.mu.Unlock()
			f.notify()
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-f.done
	})
	return f
}

func (f *followed) notify() {
	select {
	case f.changed <- struct{}{}:
	default:
	}
}

func (f *followed) wait(t *testing.T, what string, ok func(f *followed) bool) {
	t.Helper()
	timeout := time.After(waitTimeout)
	for {
		f.mu.Lock()
		done := ok(f)
		f.mu.Unlock()
		if done {
			return
		}
		select {
		case <-f.changed:
		case <-timeout:
			f.mu.Lock()
			defer f.mu.Unlock()
			t.Fatalf("no %s after %s; positions %v, states %q", what, waitTimeout, f.positions, f.states)
		}
	}
}

func replies(n int) func(f *followed) bool {
	return func(f *followed) bool { return len(f.texts) >= n }
}

func reconnecting(f *followed) bool {
	return slices.ContainsFunc(f.states, func(s string) bool { return strings.HasPrefix(s, "reconnecting") })
}

func newSession(t *testing.T, c *client.Client, turns int) string {
	t.Helper()
	var script []string
	for i := range turns {
		script = append(script, "reply r"+string(rune('1'+i)))
	}
	id, err := c.NewSession(t.Context(), client.NewSession{Runtime: "scripted", Script: strings.Join(script, "\n---\n") + "\n", Cwd: os.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func send(t *testing.T, c *client.Client, id, text string) {
	t.Helper()
	if _, err := c.Send(t.Context(), id, text); err != nil {
		t.Fatal(err)
	}
}

func TestFollowResumesAfterACutWithoutLosingOrRepeatingEvents(t *testing.T) {
	t.Parallel()
	socket := startServer(t)
	plain, err := client.New(socket, "test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	cs := newConns()
	c, err := client.New(socket, "test", "", "", client.WithDial(cs.dial))
	if err != nil {
		t.Fatal(err)
	}
	id := newSession(t, plain, 3)
	f := follow(t, c, "/sessions/"+id+"/events")
	send(t, plain, id, "one")
	f.wait(t, "first reply", replies(1))

	release := cs.hold()
	f.wait(t, "reconnecting", reconnecting)
	send(t, plain, id, "two")
	awaitReplies(t, plain, id, 2)
	send(t, plain, id, "three")
	awaitReplies(t, plain, id, 3)
	release()
	f.wait(t, "third reply", replies(3))

	want := positionsOf(t, plain, id)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.positions, want) {
		t.Errorf("positions %v, want each of %v once", f.positions, want)
	}
	if f.states[0] != "live" || f.states[len(f.states)-1] != "live" {
		t.Errorf("states %q, want live first and last", f.states)
	}
}

func TestFollowReconnectsWhenTheStreamGoesSilent(t *testing.T) {
	t.Parallel()
	socket := startServer(t)
	plain, err := client.New(socket, "test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	cs := newConns()
	cs.freeze = true
	c, err := client.New(socket, "test", "", "", client.WithDial(cs.dial), client.WithIdleTimeout(100*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	id := newSession(t, plain, 1)
	f := follow(t, c, "/sessions/"+id+"/events")
	f.wait(t, "a silent stream dropped", func(f *followed) bool {
		return slices.Contains(f.states, "reconnecting: nothing from the server for 100ms")
	})
	cs.mu.Lock()
	cs.freeze = false
	cs.mu.Unlock()
	send(t, plain, id, "one")
	f.wait(t, "the reply", replies(1))
}

func TestFollowStopsWhenTheServerRefuses(t *testing.T) {
	t.Parallel()
	socket := startServer(t)
	c, err := client.New(socket, "test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var states []client.State
	err = c.Follow(t.Context(), "/sessions/00000000-0000-7000-8000-000000000009/events", 0, func(client.Event) error { return nil }, func(s client.State, _ error) {
		states = append(states, s)
	})
	if err == nil || err.Error() != "session 00000000-0000-7000-8000-000000000009 not found" || len(states) != 0 {
		t.Errorf("got %v, states %v; want the server's error and no reconnecting", err, states)
	}
	stop := errors.New("stop")
	id := newSession(t, c, 1)
	err = c.Follow(t.Context(), "/sessions/"+id+"/events", 0, func(client.Event) error { return stop }, func(client.State, error) {})
	if !errors.Is(err, stop) {
		t.Errorf("got %v, want onEvent's error", err)
	}
}

func awaitReplies(t *testing.T, c *client.Client, id string, n int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), waitTimeout)
	defer cancel()
	count := 0
	done := errors.New("done")
	err := c.Follow(ctx, "/sessions/"+id+"/events?type=turn-ended", 0, func(client.Event) error {
		if count++; count >= n {
			return done
		}
		return nil
	}, func(client.State, error) {})
	if !errors.Is(err, done) {
		t.Fatalf("session %s has %d turns, want %d: %v", id, count, n, err)
	}
}

func positionsOf(t *testing.T, c *client.Client, id string) []int64 {
	t.Helper()
	var positions []int64
	err := c.Stream(t.Context(), "/sessions/"+id+"/events", func(frame client.Frame) error {
		if frame.ID != "" {
			p, err := strconv.ParseInt(frame.ID, 10, 64)
			if err != nil {
				return err
			}
			positions = append(positions, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return positions
}

func TestHeadIsTheLastPositionAfterSince(t *testing.T) {
	t.Parallel()
	c, err := client.New(startServer(t), "test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	id := newSession(t, c, 1)
	send(t, c, id, "one")
	awaitReplies(t, c, id, 1)
	positions := positionsOf(t, c, id)
	last := positions[len(positions)-1]
	for since, want := range map[int64]int64{0: last, positions[1]: last, last: last} {
		if head, err := c.Head(t.Context(), "/sessions/"+id+"/events", since); err != nil || head != want {
			t.Errorf("Head since %d = %d, %v; want %d", since, head, err, want)
		}
	}
}

func TestFollowSaysWhenTheEventsTheServerHadAreOver(t *testing.T) {
	for name, comment := range map[string]string{"a server that says so": ": caught up\n\n", "an older server": ": keepalive\n\n"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			event := func(n int) string {
				return fmt.Sprintf("id: %d\nevent: x\ndata: {\"position\":%d,\"type\":\"x\"}\n\n", n, n)
			}
			fmt.Fprint(w, event(1)+comment+event(2)+": keepalive\n\n"+event(3))
		}))
		c, err := client.New(srv.URL, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		stop := errors.New("stop")
		err = c.Follow(t.Context(), "/events", 0, func(e client.Event) error {
			got = append(got, fmt.Sprint(e.Position))
			if e.Position == 3 {
				return stop
			}
			return nil
		}, func(state client.State, _ error) {
			got = append(got, map[client.State]string{client.Live: "live", client.CaughtUp: "caught up", client.Reconnecting: "reconnecting"}[state])
		})
		srv.Close()
		if want := []string{"live", "1", "caught up", "2", "3"}; !errors.Is(err, stop) || !slices.Equal(got, want) {
			t.Errorf("%s: got %q and %v, want %q", name, got, err, want)
		}
	}
}
