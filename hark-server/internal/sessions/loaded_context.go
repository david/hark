package sessions

import (
	"slices"

	"github.com/david/hark/hark-server/internal/events"
)

// LoadedContext is what a session was shown and told of its files and skills: each file it loaded with the hash of the
// text it last heard of, and its latest skill catalog. Its zero value is a session that recorded nothing.
type LoadedContext struct {
	files        []events.LoadedFile
	filesUnknown bool
	catalog      events.SkillCatalog
}

func (c LoadedContext) Loaded(e events.ContextLoaded) LoadedContext {
	files, known := e.Files.Files()
	c.filesUnknown = c.filesUnknown || !known
	c.files = slices.Clone(c.files)
	for _, file := range files {
		if i := slices.IndexFunc(c.files, func(f events.LoadedFile) bool { return f.Path == file.Path }); i >= 0 {
			c.files[i] = file
		} else {
			c.files = append(c.files, file)
		}
	}
	if e.Skills.IsCatalog() {
		c.catalog = e.Skills
	}
	return c
}

func (c LoadedContext) Files() []events.LoadedFile {
	return c.files
}

func (c LoadedContext) Catalog() events.SkillCatalog {
	return c.catalog
}

// Event is the context as one load, for a session that starts with it.
func (c LoadedContext) Event(id events.SessionID) (events.ContextLoaded, error) {
	files, err := events.NewLoadedFiles(c.files)
	if c.filesUnknown && len(c.files) == 0 {
		files = events.UnknownFiles()
	}
	catalog := c.catalog
	if !catalog.IsCatalog() {
		catalog = events.NoSkillCatalog()
	}
	return events.ContextLoaded{SessionID: id, Files: files, Skills: catalog}, err
}

// SettledContext is the loaded context that the conversation holds too. A change is recorded as told just before the
// turn whose messages tell it, so until that turn starts the conversation doesn't have it.
type SettledContext struct {
	loaded, settled LoadedContext
	any             bool
}

func (s SettledContext) Loaded(e events.ContextLoaded) SettledContext {
	s.loaded = s.loaded.Loaded(e)
	if !s.any {
		return s.Settle()
	}
	return s
}

// Settle is for the start and the end of each turn.
func (s SettledContext) Settle() SettledContext {
	s.settled, s.any = s.loaded, true
	return s
}

func (s SettledContext) Context() LoadedContext {
	return s.settled
}
