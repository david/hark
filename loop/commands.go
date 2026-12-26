package loop

import (
	"os"
	"path/filepath"

	"hark/events"
	"hark/executor"
	"hark/runner"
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
	return runner.CommandEnv(base, m.cfg.HarkPath, m.cfg.Socket)
}

// openGroup is for a process that has just started: its parent waits for it only after this, so the group is its own.
func (m *Manager) openGroup(id events.SessionID, pgid int) *executor.Group {
	group, err := executor.OpenGroup(pgid)
	if err != nil {
		m.cfg.Log.Warn("a process was gone before hark could keep track of it", "session", id, "err", err)
	}
	return group
}

// addGroup keeps a command's process group for as long as the session, for what it leaves running. It needs mu held.
func (m *Manager) addGroup(id events.SessionID, group *executor.Group) {
	m.groups[id] = append(executor.LiveGroups(m.groups[id]), group)
}
