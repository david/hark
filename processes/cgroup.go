package processes

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	cgroupRoot = "/sys/fs/cgroup"
	// killLimit is for a process that even SIGKILL doesn't end soon, as when its disk hangs.
	killLimit = 5 * time.Second
)

// ServiceCgroup is the cgroup of the systemd service that this process is the main one of, or "" when there is none.
// execPID is its SYSTEMD_EXEC_PID, which systemd sets to the main process's PID. What that starts inherits it, and is
// in the same cgroup, but the cgroup isn't its own.
func ServiceCgroup(execPID string) string {
	pid := os.Getpid()
	group := serviceCgroup(execPID, pid, cgroupOf(pid))
	if group == "" || !slices.Contains(cgroupProcesses(group), pid) {
		return ""
	}
	return group
}

func serviceCgroup(execPID string, pid int, group string) string {
	// A terminal or a login is in a .scope, which it shares with whatever else runs there.
	if execPID != strconv.Itoa(pid) || !strings.HasSuffix(group, ".service") {
		return ""
	}
	return group
}

func cgroupOf(pid int) string {
	data, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cgroup")
	for line := range strings.Lines(string(data)) {
		if group, ok := strings.CutPrefix(line, "0::"); ok {
			return strings.TrimSuffix(group, "\n")
		}
	}
	return ""
}

// cgroupProcesses are those in the cgroup and in the ones below it. Zombies aren't among them.
func cgroupProcesses(group string) []int {
	var pids []int
	filepath.WalkDir(filepath.Join(cgroupRoot, group), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil
		}
		data, _ := os.ReadFile(filepath.Join(path, "cgroup.procs"))
		for _, field := range strings.Fields(string(data)) {
			// 0 is a process that this one can't see, from outside its container.
			if pid, err := strconv.Atoi(field); err == nil && pid > 0 {
				pids = append(pids, pid)
			}
		}
		return nil
	})
	return pids
}

// EndCgroup ends every process of the cgroup but this one, also those that they start meanwhile.
func EndCgroup(group string) {
	asked := map[int]bool{}
	began := time.Now()
	for {
		left := slices.DeleteFunc(cgroupProcesses(group), func(pid int) bool { return pid == os.Getpid() })
		waited := time.Since(began)
		if len(left) == 0 || waited > killDelay+killLimit {
			return
		}
		for _, pid := range left {
			if waited > killDelay {
				signalInCgroup(pid, group, syscall.SIGKILL)
			} else if !asked[pid] {
				asked[pid] = true
				signalInCgroup(pid, group, syscall.SIGTERM)
			}
		}
		if waited > killDelay {
			// Short, as one that forks and exits all the time gets away otherwise.
			time.Sleep(time.Millisecond)
		} else {
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// signalInCgroup looks at the process's cgroup only once it holds the process, as the PID may have changed hands.
func signalInCgroup(pid int, group string, sig syscall.Signal) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	if in := cgroupOf(pid); in == group || strings.HasPrefix(in, group+"/") {
		unix.PidfdSendSignal(fd, sig, nil, 0)
	}
}
