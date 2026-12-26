package executor

import (
	"os"
	"slices"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Group is a process group that is signalled only while its ID is still its own: once its processes are gone, the
// system may give the ID to anything. A pidfd of its leader names the group itself, also after the leader has exited.
type Group struct {
	id     int
	leader *os.File
}

// OpenGroup needs the group's leader not to have been waited for yet. It fails when that is gone.
func OpenGroup(id int) (*Group, error) {
	if id <= 1 {
		return nil, unix.EINVAL
	}
	fd, err := unix.PidfdOpen(id, 0)
	if err == unix.ESRCH {
		return nil, err
	}
	g := &Group{id: id}
	if err == nil {
		// Closed once nothing refers to it any more.
		g.leader = os.NewFile(uintptr(fd), "pidfd")
	}
	return g, nil
}

func (g *Group) signal(sig syscall.Signal) error {
	if g.leader == nil {
		return syscall.Kill(-g.id, sig)
	}
	fd := int(g.leader.Fd())
	err := unix.PidfdSendSignal(fd, sig, nil, unix.PIDFD_SIGNAL_PROCESS_GROUP)
	if err != unix.EINVAL {
		return err
	}
	// Linux before 6.9 can't signal a group by a pidfd. A process with its ID that isn't its leader is something else.
	if unix.PidfdSendSignal(fd, 0, nil, 0) != nil && syscall.Kill(g.id, 0) != syscall.ESRCH {
		return syscall.ESRCH
	}
	return syscall.Kill(-g.id, sig)
}

// LiveGroups drops the groups that have no process left.
func LiveGroups(groups []*Group) []*Group {
	return slices.DeleteFunc(slices.Clone(groups), func(g *Group) bool { return g.signal(0) == syscall.ESRCH })
}

func KillGroups(groups []*Group) {
	groups = LiveGroups(groups)
	for _, g := range groups {
		g.signal(syscall.SIGTERM)
	}
	deadline := time.Now().Add(killDelay)
	for len(groups) > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		groups = LiveGroups(groups)
	}
	for _, g := range groups {
		g.signal(syscall.SIGKILL)
	}
}
