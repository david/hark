package loop

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// configFiles are the names of the settings files in the server's directory, those included that it saw there before.
// So a program whose file was moved away, or is just being saved, can tell that from having none.
func (m *Manager) configFiles() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.ConfigDir == "" {
		return []string{}
	}
	entries, err := os.ReadDir(m.cfg.ConfigDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.cfg.Log.Warn("can't tell which settings files there are", "error", err)
	}
	for _, entry := range entries {
		if name := entry.Name(); strings.HasSuffix(name, ".toml") && !slices.Contains(m.seenConfig, name) {
			m.seenConfig = append(m.seenConfig, name)
		}
	}
	return append([]string{}, m.seenConfig...)
}
