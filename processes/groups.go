package processes

import (
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// killDelay is how long a process that is asked to end gets for it.
const killDelay = 2 * time.Second

// Group is a process group that is signalled only while its ID is still its own: once its processes are gone, the
// system may give the ID to anything.
type Group struct {
	ID ProcessID
	// leader is a pidfd, which names the group itself, also after the leader has exited. It is nil when the leader was
	// gone already, or when Linux is too old.
	leader *os.File
	// member is one of its processes, to see without reading all of them that a group without a leader is still there.
	member atomic.Pointer[ProcessID]
}

// OpenGroup needs the group's leader not to have been waited for yet. It fails when that is gone.
func OpenGroup(pgid int) (*Group, error) {
	if pgid <= 1 {
		return nil, unix.EINVAL
	}
	id, err := Identify(pgid)
	if err != nil {
		return nil, err
	}
	g := &Group{ID: id}
	g.open()
	return g, nil
}

// FindGroups finds the groups that another process opened, with nil for one that is gone.
func FindGroups(ids []ProcessID) []*Group {
	all := sync.OnceValue(processes)
	groups := make([]*Group, len(ids))
	for i, id := range ids {
		g := &Group{ID: id}
		if id.Alive() {
			g.open()
		}
		if g.leader != nil || len(g.members(all)) > 0 {
			groups[i] = g
		}
	}
	return groups
}

func (g *Group) members(all func() []process) []ProcessID {
	if g.ID.PID <= 1 || syscall.Kill(-g.ID.PID, 0) == syscall.ESRCH {
		return nil
	}
	members := g.ID.members(all())
	if len(members) > 0 {
		g.member.Store(&members[0])
	}
	return members
}

func (g *Group) has(member ProcessID) bool {
	s, err := statOf(member.PID)
	return err == nil && s.started == member.Started && s.group == g.ID.PID && s.state != "Z"
}

func (g *Group) open() {
	fd, err := unix.PidfdOpen(g.ID.PID, 0)
	if err != nil {
		return
	}
	if s, err := statOf(g.ID.PID); err != nil || s.started != g.ID.Started {
		unix.Close(fd)
		return
	}
	// Closed once nothing refers to it any more.
	g.leader = os.NewFile(uintptr(fd), "pidfd")
}

func (g *Group) signal(sig syscall.Signal) error {
	if g.leader != nil {
		// Linux before 6.9 can't signal a group by a pidfd.
		if err := unix.PidfdSendSignal(int(g.leader.Fd()), sig, nil, unix.PIDFD_SIGNAL_PROCESS_GROUP); err != unix.EINVAL {
			return err
		}
	}
	if member := g.member.Load(); sig == 0 && member != nil && g.has(*member) {
		return nil
	}
	members := g.members(processes)
	if len(members) == 0 {
		return syscall.ESRCH
	}
	if sig != 0 {
		for _, member := range members {
			signalProcess(member, sig)
		}
	}
	return nil
}

// LiveGroups drops the groups that have no process left.
func LiveGroups(groups []*Group) []*Group {
	return slices.DeleteFunc(slices.Clone(groups), func(g *Group) bool { return !g.Alive() })
}

func (g *Group) Alive() bool { return g.signal(0) != syscall.ESRCH }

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
