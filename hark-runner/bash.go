package runner

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/david/hark/hark-runner/bash"
	"github.com/david/hark/hark-runner/protocol"
)

type callRequest struct {
	call    protocol.BashCall
	started chan callStarted
}

type callStarted struct {
	id  string
	err error
}

func (t *turn) enterBash() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.bashClosed {
		return false
	}
	t.bashCalls.Add(1)
	return true
}

// finishBash stops the turn taking bash calls, then waits for the running ones, so each records its result before
// the turn ends even when a runtime closes its channel early.
func (t *turn) finishBash() {
	t.idleOnce.Do(func() {
		t.mu.Lock()
		t.bashClosed = true
		t.mu.Unlock()
		close(t.idle)
	})
	t.bashCalls.Wait()
}

// Bash runs a command only once the server has recorded that it was asked for, so the log has every command that ran.
func (r *runner) Bash(ctx context.Context, call protocol.BashCall) (protocol.BashResult, error) {
	t := r.current()
	if t == nil {
		return protocol.BashResult{}, errors.New("bash was called outside a turn")
	}
	if !t.enterBash() {
		return protocol.BashResult{}, errors.New("bash was called after its turn ended")
	}
	defer t.bashCalls.Done()
	request := callRequest{call: call, started: make(chan callStarted, 1)}
	select {
	case t.calls <- request:
	case <-t.idle:
		return protocol.BashResult{}, errors.New("bash was called after its turn ended")
	case <-ctx.Done():
		return protocol.BashResult{}, ctx.Err()
	}
	started := <-request.started
	if started.err != nil {
		return protocol.BashResult{}, started.err
	}
	run, stop := context.WithCancel(t.tools)
	defer stop()
	defer context.AfterFunc(ctx, stop)()
	response := r.chain(t, started.id).Run(run, bash.Request{Command: call.Command, Description: call.Description, Env: call.Env, Stdin: call.Stdin, Session: r.start.Session.SessionID})
	result := protocol.BashResult{ExitCode: response.ExitCode, Stdout: response.Stdout, Stderr: response.Stderr}
	if err := t.record(protocol.Record{Type: protocol.RecordToolCompleted, ToolCallID: started.id, Result: &result}); err != nil {
		return protocol.BashResult{}, err
	}
	return result, nil
}

func (r *runner) chain(t *turn, call string) bash.Chain {
	env := append(slices.Clone(r.env), "HARK_TOOL_CALL_ID="+call)
	if t.order.Window != "" {
		env = append(env, "HARK_WINDOW_ID="+t.order.Window)
	}
	inner := bash.ExecArgv(r.start.HarkPath, r.start.MaxOutput, r.start.SpillDir)
	if ms := r.start.TimeoutMs; ms > 0 {
		inner = append(inner, "--timeout", (time.Duration(ms) * time.Millisecond).String())
	}
	return bash.Chain{
		Argv:      bash.ChainArgv(r.start.Middleware, inner),
		Dir:       r.start.Session.Cwd,
		Env:       env,
		MaxOutput: r.start.MaxOutput,
		Started: func(group int) {
			t.record(protocol.Record{Type: protocol.RecordProcessStarted, ToolCallID: call, Group: group})
		},
	}
}
