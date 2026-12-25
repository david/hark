package loop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"hark/core"
	"hark/events"
	"hark/executor"
	"hark/runtimes"
	"hark/turns/complete_tool_call"
	"hark/turns/request_tool_call"
)

type tools struct {
	m       *Manager
	session events.SessionID
	cwd     string
	token   string
	spawner events.Spawner
}

type callRequest struct {
	call    runtimes.BashCall
	started chan callStarted
}

type callStarted struct {
	id  events.ToolCallID
	err error
}

func (t tools) Bash(ctx context.Context, call runtimes.BashCall) (runtimes.BashResult, error) {
	w := t.m.worker(t.session)
	if w == nil {
		return runtimes.BashResult{}, errors.New("bash was called outside a turn")
	}
	if !w.enterBash() {
		return runtimes.BashResult{}, errors.New("bash was called after its turn ended")
	}
	defer w.bashCalls.Done()
	request := callRequest{call: call, started: make(chan callStarted, 1)}
	select {
	case w.calls <- request:
	case <-w.idle:
		return runtimes.BashResult{}, errors.New("bash was called after its turn ended")
	case <-ctx.Done():
		return runtimes.BashResult{}, ctx.Err()
	}
	started := <-request.started
	if started.err != nil {
		return runtimes.BashResult{}, started.err
	}
	run, stop := context.WithCancel(w.tools)
	defer stop()
	defer context.AfterFunc(ctx, stop)()
	response := t.chain(started.id, w.window).Run(run, executor.Request{Command: call.Command, Description: call.Description, Env: call.Env, Stdin: call.Stdin, Session: t.session.String()})
	completed, err := complete_tool_call.Parse(t.session, w.turn, started.id, response.ExitCode, response.Stdout, response.Stderr)
	if err != nil {
		return runtimes.BashResult{}, err
	}
	record, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), endTimeout)
	defer cancel()
	if err := complete_tool_call.Handle(record, t.m.cfg.Store, core.SystemActor(), core.NoClient(), completed); err != nil {
		return runtimes.BashResult{}, err
	}
	return runtimes.BashResult{ExitCode: response.ExitCode, Stdout: response.Stdout, Stderr: response.Stderr}, nil
}

func (m *Manager) requestCall(w *worker, call runtimes.BashCall) (events.ToolCallID, error) {
	id, err := events.NewToolCallID(m.cfg.NewID())
	if err != nil {
		return id, err
	}
	requested, err := request_tool_call.Parse(w.sessionID, w.turn, id.String(), call.Command, call.Description, call.Env, call.Stdin)
	if err != nil {
		return id, err
	}
	record, cancel := context.WithTimeout(context.WithoutCancel(w.ctx), endTimeout)
	defer cancel()
	return id, request_tool_call.Handle(record, m.cfg.Store, core.SystemActor(), core.NoClient(), requested)
}

func (t tools) chain(call events.ToolCallID, window core.WindowID) executor.Chain {
	cfg := t.m.cfg
	env := append(t.env(), "HARK_TOOL_CALL_ID="+call.String())
	if !window.IsNone() {
		env = append(env, "HARK_WINDOW_ID="+window.String())
	}
	return executor.Chain{
		Argv:      executor.ChainArgv(cfg.Middleware, executor.ExecArgv(cfg.HarkPath, cfg.MaxOutput, t.m.spillDir(t.session))),
		Dir:       t.cwd,
		Env:       env,
		MaxOutput: cfg.MaxOutput,
		Started:   func(pgid int) { t.m.addGroup(t.session, pgid) },
	}
}

// spillDir is where the whole of an output that was cut is saved.
func (m *Manager) spillDir(id events.SessionID) string {
	return filepath.Join(m.cfg.DataDir, "sessions", id.String(), "spill")
}

var agentVariables = []string{"HARK_SESSION_ID", "HARK_SERVER", "HARK_SESSION_TOKEN", "HARK_PARENT_ID", "HARK_TOOL_CALL_ID", "HARK_WINDOW_ID", "HARK_CLIENT", "HARK_SERVER_TOKEN", "HARK_RUN_ID", "HARK_CONFIG"}

// env is what every command that hark runs gets: the server's environment, without what belongs to one session or to the
// server alone.
func (m *Manager) env() []string {
	base := m.cfg.Env
	if base == nil {
		base = os.Environ()
	}
	var env []string
	path := filepath.Dir(m.cfg.HarkPath)
	for _, entry := range base {
		name, value, _ := strings.Cut(entry, "=")
		switch {
		case name == "PATH":
			path += string(os.PathListSeparator) + value
		case !slices.Contains(agentVariables, name):
			env = append(env, entry)
		}
	}
	return append(env, "PATH="+path, "HARK_SERVER="+m.cfg.Socket)
}

func (t tools) env() []string {
	env := append(t.m.env(), "HARK_SESSION_ID="+t.session.String(), "HARK_SESSION_TOKEN="+t.token)
	if spawner, ok := t.spawner.Session(); ok {
		env = append(env, "HARK_PARENT_ID="+spawner.String())
	}
	return env
}

func (m *Manager) addGroup(id events.SessionID, pgid int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.groups[id] = append(executor.LiveGroups(m.groups[id]), pgid)
}

func killCalls(pgids []int) {
	executor.KillGroups(pgids)
}
