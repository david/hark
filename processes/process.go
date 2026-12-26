// Package processes finds, watches and ends processes that this one may not have started. It is for the server.
package processes

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// ProcessID names one process for good, also to a program that finds it later, where a PID alone may since belong to
// another. Session is its session's leader.
type ProcessID struct {
	Boot    string
	PID     int
	Started int64
	Session int
}

var errGone = errors.New("the process is gone")

var bootID = sync.OnceValue(func() string {
	data, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(data))
})

// stat is what /proc tells of a process, a zombie too.
type stat struct {
	state          string
	group, session int
	started        int64
}

func statOf(pid int) (stat, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return stat{}, errGone
	}
	// The second field is the program's name in parentheses, which may hold anything.
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	if len(fields) < 20 {
		return stat{}, errGone
	}
	s := stat{state: fields[0]}
	s.group, _ = strconv.Atoi(fields[2])
	s.session, _ = strconv.Atoi(fields[3])
	s.started, _ = strconv.ParseInt(fields[19], 10, 64)
	return s, nil
}

// Identify needs the process not to have been waited for yet.
func Identify(pid int) (ProcessID, error) {
	s, err := statOf(pid)
	if err != nil {
		return ProcessID{}, err
	}
	return ProcessID{Boot: bootID(), PID: pid, Started: s.started, Session: s.session}, nil
}

// Alive is false for a zombie, which does nothing more.
func (id ProcessID) Alive() bool {
	if id.Boot != bootID() {
		return false
	}
	s, err := statOf(id.PID)
	return err == nil && s.started == id.Started && s.state != "Z" && s.state != "X"
}

// Wait returns once the process is gone. It needn't be a child of this one, so there is nothing to wait on but this.
func (id ProcessID) Wait() {
	for id.Alive() {
		time.Sleep(50 * time.Millisecond)
	}
}

func (id ProcessID) Kill() { signalProcess(id, syscall.SIGKILL) }

func signalProcess(id ProcessID, sig syscall.Signal) error {
	fd, err := unix.PidfdOpen(id.PID, 0)
	if err == nil {
		defer unix.Close(fd)
	}
	if !id.Alive() {
		return syscall.ESRCH
	}
	if err != nil {
		return syscall.Kill(id.PID, sig)
	}
	return unix.PidfdSendSignal(fd, sig, nil, 0)
}

type process struct {
	pid int
	stat
}

// processes are all that run now. Reading them takes a while, as there may be a thousand.
func processes() []process {
	dir, err := os.Open("/proc")
	if err != nil {
		return nil
	}
	defer dir.Close()
	names, _ := dir.Readdirnames(-1)
	var all []process
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil {
			continue
		}
		if s, err := statOf(pid); err == nil && s.state != "Z" {
			all = append(all, process{pid, s})
		}
	}
	return all
}

// members are the group's processes. While one is left, the system gives neither the group's ID nor its session's to
// anything else, so the two together tell a group that has lost its leader from any other.
func (id ProcessID) members(all []process) []ProcessID {
	if id.Boot != bootID() {
		return nil
	}
	if leader, err := statOf(id.PID); err == nil && leader.started != id.Started {
		return nil
	}
	if leader, err := statOf(id.Session); err == nil && (leader.session != id.Session || leader.started > id.Started) {
		return nil
	}
	var members []ProcessID
	for _, p := range all {
		if p.group == id.PID && p.session == id.Session && p.started >= id.Started {
			members = append(members, ProcessID{Boot: id.Boot, PID: p.pid, Started: p.started, Session: p.session})
		}
	}
	return members
}
