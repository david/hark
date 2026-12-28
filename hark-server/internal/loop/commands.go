package loop

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/david/hark/hark-runner/bash"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/processes"
)

// spillDir is where the whole of an output that was cut is saved.
func (m *Manager) spillDir(id events.SessionID) string {
	return filepath.Join(m.cfg.DataDir, "sessions", id.String(), "spill")
}

// env is what the commands get that the server runs itself.
func (m *Manager) env() []string {
	base := m.cfg.Env
	if base == nil {
		base = os.Environ()
	}
	return bash.CommandEnv(base, m.cfg.HarkPath, m.cfg.Socket)
}

// openGroup is for a process that has just started: its parent waits for it only after this, so the group is its own.
func (m *Manager) openGroup(id events.SessionID, pgid int) *processes.Group {
	group, err := processes.OpenGroup(pgid)
	if err != nil {
		m.cfg.Log.Warn("a process was gone before hark could keep track of it", "session", id, "err", err)
	}
	return group
}

// processGroup is a command's, by the runner that started it and the command's ID. A run's has neither.
type processGroup struct {
	group        *processes.Group
	runner, call string
}

// addGroup keeps a command's process group for as long as the session, for what it leaves running. It needs mu held.
func (m *Manager) addGroup(id events.SessionID, added processGroup) {
	m.groups[id] = append(slices.DeleteFunc(m.groups[id], func(g processGroup) bool { return !g.group.Alive() }), added)
}

func killGroups(groups []processGroup) {
	var all []*processes.Group
	for _, g := range groups {
		all = append(all, g.group)
	}
	processes.KillGroups(all)
}
