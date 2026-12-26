// Package process is a runner as a process of its own: how the server starts one, and what that process runs.
package process

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"hark/runner"
)

// Command is what Launch runs hark with; hark then calls Main.
const Command = "runner"

type Process struct {
	cmd *exec.Cmd
}

// Launch starts a runner from the program that this process runs, even if its file has been replaced since: the two
// understand each other. env is what the runner's commands and runtime inherit, and log gets what it logs.
func Launch(start runner.Start, env []string, log io.Writer) (*Process, error) {
	data, err := runner.Encode(start)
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
	cmd.Stdin = bytes.NewReader(data)
	cmd.Stderr = log
	// Its own group, so that Ctrl-C in a server's terminal only reaches the server, which then ends the turns itself.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &Process{cmd}, nil
}

func (p *Process) Wait() error { return p.cmd.Wait() }

func (p *Process) Kill() { p.cmd.Process.Kill() }

// name is what the process is listed as, or it would be "exe", after /proc/self/exe.
func name() { os.WriteFile("/proc/self/comm", []byte("hark-runner"), 0) }
