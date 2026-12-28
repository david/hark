// Package bash is how hark runs a command: through the middleware, with hark-server mw exec innermost.
package bash

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/david/hark/hark-runner/protocol"
)

const (
	killDelay  = 2 * time.Second
	stderrTail = 4 << 10
)

type Chain struct {
	Argv      []string
	Dir       string
	Env       []string
	MaxOutput int64
	Started   func(pgid int)
}

func ChainArgv(entries []protocol.Middleware, inner []string) []string {
	argv := inner
	for _, entry := range slices.Backward(entries) {
		if entry.Sh != "" {
			argv = append([]string{"sh", "-c", entry.Sh, "sh"}, argv...)
		} else {
			argv = append([]string{entry.Program}, argv...)
		}
	}
	return argv
}

func ExecArgv(hark string, maxOutput int64, spillDir string) []string {
	argv := []string{hark, "mw", "exec", "--max-output", strconv.FormatInt(maxOutput, 10)}
	if spillDir != "" {
		argv = append(argv, "--spill-dir", spillDir)
	}
	return argv
}

// Interrupted is the response of a cancelled chain.
var Interrupted = Response{ExitCode: 130, Stdout: "", Stderr: "hark: interrupted"}

// Run never fails: a chain that breaks becomes a failed call the agent can read, and a cancelled one exit 130.
func (c Chain) Run(ctx context.Context, req Request) Response {
	input, err := json.Marshal(req)
	if err != nil {
		return failed(err, nil)
	}
	cmd := exec.Command(c.Argv[0], c.Argv[1:]...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdin = bytes.NewReader(append(input, '\n'))
	// JSON escapes a control byte as \u00XX, so each of the two streams may take six bytes per byte.
	stdout := &capped{max: 12*c.MaxOutput + 1<<20}
	stderr := &tail{max: stderrTail}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = killDelay
	if err := cmd.Start(); err != nil {
		return failed(err, nil)
	}
	if c.Started != nil {
		c.Started(cmd.Process.Pid)
	}
	exited := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-exited:
			return
		case <-ctx.Done():
		}
		syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(killDelay):
		}
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}()
	err = cmd.Wait()
	close(exited)
	<-stopped
	if ctx.Err() != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		return Interrupted
	}
	switch {
	case errors.Is(err, exec.ErrWaitDelay):
	case err != nil:
		return failed(err, stderr.buf)
	case stdout.over:
		return failed(fmt.Errorf("the response is over %s", FormatSize(stdout.max)), stderr.buf)
	}
	response, err := DecodeResponse(stdout.buf.Bytes())
	if err != nil {
		return failed(err, stderr.buf)
	}
	return response
}

func failed(err error, stderr []byte) Response {
	message := "hark: middleware chain failed: " + err.Error()
	if len(stderr) > 0 {
		message += "\n" + string(bytes.ToValidUTF8(stderr, []byte("�")))
	}
	return Response{ExitCode: 126, Stdout: "", Stderr: message}
}

type capped struct {
	max  int64
	buf  bytes.Buffer
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - int64(c.buf.Len()); int64(len(p)) > room {
		c.over = true
		c.buf.Write(p[:max(0, room)])
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}

type tail struct {
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}
