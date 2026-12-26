package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const stderrTail = 4 << 10

type proc struct {
	s     *session
	cmd   *exec.Cmd
	stdin io.WriteCloser

	wmu sync.Mutex

	mu      sync.Mutex
	next    int
	waiting map[string]chan controlReply
	stderr  tail

	done chan struct{}
	exit error
}

type controlReply struct {
	response jsontext.Value
	err      error
}

type envelope struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
}

type line struct {
	envelope
	raw []byte
	// barrier, when set, is closed once the turn has handled every line before it.
	barrier chan struct{}
}

func (s *session) spawn(rt *Runtime, start start) (*proc, error) {
	cmd := exec.Command(rt.cfg.Path, rt.args(s.spec, start)...)
	cmd.Dir = s.spec.Cwd
	cmd.Env = rt.env()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	p := &proc{s: s, cmd: cmd, stdin: stdin, waiting: map[string]chan controlReply{}, done: make(chan struct{})}
	cmd.Stderr = &p.stderr
	if err := cmd.Start(); err != nil {
		return nil, s.startError(rt, err)
	}
	s.host.Started(cmd.Process.Pid)
	go p.read(stdout)
	return p, nil
}

// A missing cwd fails Start with the same error as a missing executable, so each is looked at.
func (s *session) startError(rt *Runtime, err error) error {
	switch info, statErr := os.Stat(s.spec.Cwd); {
	case errors.Is(statErr, fs.ErrNotExist):
		return fmt.Errorf("session cwd %s does not exist", s.spec.Cwd)
	case statErr == nil && !info.IsDir():
		return fmt.Errorf("session cwd %s is not a directory", s.spec.Cwd)
	}
	path := rt.cfg.Path
	if _, lookErr := exec.LookPath(path); errors.Is(lookErr, exec.ErrNotFound) || errors.Is(lookErr, fs.ErrNotExist) {
		if path == "claude" {
			return errors.New("claude not found on PATH (set [claude] path in hark.toml)")
		}
		return errors.New("claude not found where [claude] path in hark.toml says")
	}
	// Not the path, which is a setting's value.
	if at := (*fs.PathError)(nil); errors.As(err, &at) {
		err = at.Err
	}
	return fmt.Errorf("starting claude, which [claude] path in hark.toml names if it is set: %w", err)
}

func (p *proc) read(stdout io.Reader) {
	reader := bufio.NewReader(stdout)
	for {
		raw, err := reader.ReadBytes('\n')
		if trimmed := bytes.TrimRight(raw, "\r\n"); len(trimmed) > 0 {
			p.dispatch(trimmed)
		}
		if err != nil {
			break
		}
	}
	p.exit = p.cmd.Wait()
	// done closes first, so a request failed here already sees the process as exited.
	close(p.done)
	p.mu.Lock()
	for id, reply := range p.waiting {
		reply <- controlReply{err: errors.New("claude exited")}
		delete(p.waiting, id)
	}
	p.mu.Unlock()
}

func (p *proc) dispatch(raw []byte) {
	if path := p.s.rt.cfg.Tee; path != "" {
		if tee, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			tee.Write(append(bytes.Clone(raw), '\n'))
			tee.Close()
		}
	}
	var l line
	if err := json.Unmarshal(raw, &l.envelope); err != nil {
		p.s.rt.cfg.Log.Warn("claude wrote a line that is not JSON", "session", p.s.spec.SessionID, "err", err)
		p.s.received(p, line{raw: raw})
		return
	}
	l.raw = raw
	p.s.received(p, l)
	switch l.Type {
	case "control_response":
		p.answered(raw)
	case "control_request":
		barrier := p.s.barrier(p)
		go p.s.controlRequest(p, raw, barrier)
	case "control_cancel_request":
		p.s.cancelRequest(raw)
	}
}

func (p *proc) answered(raw []byte) {
	var reply struct {
		Response struct {
			Subtype   string         `json:"subtype"`
			RequestID string         `json:"request_id"`
			Response  jsontext.Value `json:"response"`
			Error     string         `json:"error"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return
	}
	p.mu.Lock()
	waiter := p.waiting[reply.Response.RequestID]
	delete(p.waiting, reply.Response.RequestID)
	p.mu.Unlock()
	if waiter == nil {
		return
	}
	if reply.Response.Subtype != "success" {
		waiter <- controlReply{err: errors.New(reply.Response.Error)}
		return
	}
	waiter <- controlReply{response: reply.Response.Response}
}

func (p *proc) request(ctx context.Context, request any) (jsontext.Value, error) {
	p.mu.Lock()
	p.next++
	id := "hark-" + strconv.Itoa(p.next)
	reply := make(chan controlReply, 1)
	p.waiting[id] = reply
	p.mu.Unlock()
	err := p.write(map[string]any{"type": "control_request", "request_id": id, "request": request})
	if err != nil {
		p.mu.Lock()
		delete(p.waiting, id)
		p.mu.Unlock()
		return nil, err
	}
	select {
	case r := <-reply:
		return r.response, r.err
	case <-ctx.Done():
		p.mu.Lock()
		delete(p.waiting, id)
		p.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (p *proc) write(message any) error {
	data, err := json.Marshal(message, json.Deterministic(true))
	if err != nil {
		return err
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, err = p.stdin.Write(append(data, '\n'))
	return err
}

func (p *proc) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *proc) status() string {
	var exit *exec.ExitError
	if errors.As(p.exit, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return "signal " + status.Signal().String()
		}
		return "status " + strconv.Itoa(exit.ExitCode())
	}
	if p.exit != nil {
		return p.exit.Error()
	}
	return "status 0"
}

func (p *proc) failure(what string) string {
	message := fmt.Sprintf("%s with %s", what, p.status())
	if tail := p.stderr.text(); tail != "" {
		message += ": " + tail
	}
	return message
}

func (p *proc) stop(grace time.Duration) {
	// Not under wmu: a write blocked on a claude that stopped reading would hold it. Closing unblocks that write.
	p.stdin.Close()
	select {
	case <-p.done:
		return
	case <-time.After(grace):
	}
	p.signal(syscall.SIGTERM)
	select {
	case <-p.done:
		return
	case <-time.After(2 * time.Second):
	}
	p.signal(syscall.SIGKILL)
	<-p.done
}

func (p *proc) kill() {
	p.signal(syscall.SIGKILL)
}

func (p *proc) signal(sig syscall.Signal) {
	if p.cmd.Process != nil {
		syscall.Kill(-p.cmd.Process.Pid, sig)
	}
}

type tail struct {
	mu   sync.Mutex
	data []byte
}

func (t *tail) Write(data []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, data...)
	if len(t.data) > stderrTail {
		t.data = t.data[len(t.data)-stderrTail:]
	}
	return len(data), nil
}

// text is valid UTF-8, which an event needs: the cut may have split a character, and claude may write any bytes.
func (t *tail) text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(t.data), "\uFFFD"))
}
