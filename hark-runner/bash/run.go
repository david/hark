package bash

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	DefaultTimeout = 45 * time.Minute

	timeoutExitCode = 124

	setChildSubreaper = 36
)

// run returns the exit code of cmd. If cmd reaches the timeout, it first stops all that cmd started, and returns a notice
// that says so. A timeout of 0 is none.
//
// Linux gives this process each orphan that cmd leaves, so that it finds also those that left the process group. Then it
// has to reap them too, or a command that waits for the end of one would wait forever.
func run(cmd *exec.Cmd, timeout time.Duration) (code int, notice string, err error) {
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, setChildSubreaper, 1, 0); errno != 0 {
		return 0, "", os.NewSyscallError("prctl", errno)
	}
	died := make(chan os.Signal, 1)
	signal.Notify(died, syscall.SIGCHLD)
	defer signal.Stop(died)
	if err := cmd.Start(); err != nil {
		return 0, "", err
	}
	var limit <-chan time.Time
	if timeout > 0 {
		limit = time.After(timeout)
	}
	for {
		select {
		case <-died:
			if status, ended, _ := reap(cmd.Process.Pid); ended {
				return exitCode(status), "", nil
			}
		case <-limit:
			return timeoutExitCode, timeoutNotice(timeout, stopDescendants(died)), nil
		}
	}
}

// reap reaps every child that has ended, and returns the status of pid if it was one of them, and whether any are left.
func reap(pid int) (status syscall.WaitStatus, ended, left bool) {
	for {
		var s syscall.WaitStatus
		child, err := syscall.Wait4(-1, &s, syscall.WNOHANG, nil)
		switch {
		case err == syscall.EINTR:
		case err != nil:
			return status, ended, false
		case child == 0:
			return status, ended, true
		case child == pid:
			status, ended = s, true
		}
	}
}

func exitCode(status syscall.WaitStatus) int {
	if status.Signaled() {
		return 128 + int(status.Signal())
	}
	return status.ExitStatus()
}

func timeoutNotice(timeout time.Duration, stopped bool) string {
	what := "was stopped, with everything it started."
	if !stopped {
		what = "was stopped, but some of its processes, such as those run with sudo, could not be stopped and still run."
	}
	return fmt.Sprintf("hark: the command reached its time limit of %s and %s Run longer work in the background with its output in a file (CMD > FILE 2>&1 &), and look at it later.", formatDuration(timeout), what)
}

// stopDescendants returns whether none is left.
func stopDescendants(died <-chan os.Signal) bool {
	left := func() bool { _, _, left := reap(0); return left }
	signalDescendants(syscall.SIGTERM)
	kill := time.After(killDelay)
	for waiting := true; waiting && left(); {
		select {
		case <-died:
		case <-kill:
			waiting = false
		}
	}
	// Again and again, as one may just have started another. But a process of another user can't be killed.
	for end := time.Now().Add(killDelay); left() && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		signalDescendants(syscall.SIGKILL)
	}
	return !left()
}

func signalDescendants(sig syscall.Signal) {
	children := map[int][]int{}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range stats {
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		stat, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// The name before the last parenthesis may hold anything. After it come the state and the parent.
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		parent, _ := strconv.Atoi(fields[1])
		children[parent] = append(children[parent], pid)
	}
	for found := children[os.Getpid()]; len(found) > 0; found = found[1:] {
		syscall.Kill(found[0], sig)
		found = append(found, children[found[0]]...)
	}
}
