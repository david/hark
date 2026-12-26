// Package process is a runner as a process of its own: how the server starts one, and what that process runs.
package process

import (
	"os"
	"os/exec"
	"strings"
	"syscall"

	"hark/executor"
	"hark/runner/protocol"
)

// Command is what Launch runs hark with; hark then calls Main.
const Command = "runner"

type Process struct {
	cmd *exec.Cmd
}

// Launch starts a runner from the program that this process runs, even if its file has been replaced since: the two
// understand each other. env is what the runner's commands and runtime inherit, and log gets what it logs. The runner does
// nothing before started has returned, and is ended if that fails: so no runner is at work that the server didn't note.
func Launch(start protocol.Start, env []string, log *os.File, started func(executor.ProcessID) error) (*Process, error) {
	data, err := protocol.Encode(start)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/proc/self/exe", Command)
	cmd.Args[0] = "hark"
	for _, entry := range env {
		if !strings.HasPrefix(entry, "HARK_SERVER_TOKEN=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	cmd.Stderr = log
	// Its own session, so that neither Ctrl-C in a server's terminal nor closing that reaches it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	id, err := executor.Identify(cmd.Process.Pid)
	if err == nil {
		err = started(id)
	}
	if err == nil {
		_, err = stdin.Write(data)
	}
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, err
	}
	return &Process{cmd}, nil
}

func (p *Process) Wait() error { return p.cmd.Wait() }

func (p *Process) Kill() { p.cmd.Process.Kill() }

// name is what the process is listed as, or it would be "exe", after /proc/self/exe.
func name() { os.WriteFile("/proc/self/comm", []byte("hark-runner"), 0) }
