package server

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/loop"
	"github.com/david/hark/hark-server/internal/processes"
)

func (cfg Config) launch(start protocol.Start, started func(processes.ProcessID) error) (loop.Process, error) {
	env, log := cfg.Env, cfg.RunnerLog
	if env == nil {
		env = os.Environ()
	}
	if log == nil {
		log = os.Stderr
	}
	program, err := cfg.runnerProgram(start.Runtime)
	var launched *runnerProcess
	if err == nil {
		launched, err = launchRunner(program, start, env, log, started)
	}
	if err != nil {
		return nil, fmt.Errorf("starting the session's process failed: %w", err)
	}
	return launched, nil
}

// itself is the program that this process runs, even if its file has been replaced since.
const itself = "/proc/self/exe"

// runnerProgram looks for the runtime's program next to hark-server alone. On PATH, a server that is only tried out could find
// the installed one, and run the user's sessions and accounts with it. It looks anew each time, so a program that was
// missing, or replaced by an update, needs no restart.
func (cfg Config) runnerProgram(runtime string) (string, error) {
	name, err := events.ParseRuntimeName(runtime)
	if err != nil {
		return "", err
	}
	program := cfg.Runtimes[name].Program
	if program == "" {
		return itself, nil
	}
	dir := filepath.Dir(cfg.HarkPath)
	if _, err := os.Stat(filepath.Join(dir, program)); err != nil {
		return "", fmt.Errorf("%s, which runs sessions on the %s runtime, isn't next to hark-server in %s: install it there", program, name, dir)
	}
	return filepath.Join(dir, program), nil
}

type runnerProcess struct {
	cmd *exec.Cmd
}

// launchRunner starts a runner. env is what the runner's commands and runtime inherit, and log gets what it logs. The
// runner does nothing before started has returned, and is ended if that fails: so no runner is at work that the server
// didn't note.
func launchRunner(program string, start protocol.Start, env []string, log *os.File, started func(processes.ProcessID) error) (*runnerProcess, error) {
	data, err := protocol.Encode(start)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(program, protocol.Command)
	if program == itself {
		cmd.Args[0] = "hark-server"
	}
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
