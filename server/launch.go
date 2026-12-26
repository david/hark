package server

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"hark/loop"
	"hark/processes"
	"hark/runner/protocol"
)

func (cfg Config) launch(start protocol.Start, started func(processes.ProcessID) error) (loop.Process, error) {
	env, log := cfg.Env, cfg.RunnerLog
	if env == nil {
		env = os.Environ()
	}
	if log == nil {
		log = os.Stderr
	}
	launched, err := launchRunner(start, env, log, started)
	if err != nil {
		return nil, fmt.Errorf("starting the session's process failed: %w", err)
	}
	return launched, nil
}

type runnerProcess struct {
	cmd *exec.Cmd
}

// launchRunner starts a runner from the program that this process runs, even if its file has been replaced since: the two
// understand each other. env is what the runner's commands and runtime inherit, and log gets what it logs. The runner does
// nothing before started has returned, and is ended if that fails: so no runner is at work that the server didn't note.
func launchRunner(start protocol.Start, env []string, log *os.File, started func(processes.ProcessID) error) (*runnerProcess, error) {
	data, err := protocol.Encode(start)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/proc/self/exe", protocol.Command)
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
	id, err := processes.Identify(cmd.Process.Pid)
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
	return &runnerProcess{cmd}, nil
}

func (p *runnerProcess) Wait() error { return p.cmd.Wait() }

func (p *runnerProcess) Kill() { p.cmd.Process.Kill() }
