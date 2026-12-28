package events

import "github.com/david/hark/hark-server/internal/core"

type SessionCreated struct {
	SessionID    SessionID    `json:"sessionId"`
	Runtime      RuntimeName  `json:"runtime"`
	Model        ModelName    `json:"model"`
	Effort       Effort       `json:"effort"`
	Cwd          Dir          `json:"cwd"`
	SystemPrompt SystemPrompt `json:"systemPrompt"`
	SpawnedBy    Spawner      `json:"spawnedBy"`
	ForkedFrom   ForkPoint    `json:"forkedFrom"`
}

func (SessionCreated) Type() string {
	return "session-created.v1"
}

func (e SessionCreated) Tags() []core.Tag {
	tags := []core.Tag{e.SessionID.Tag()}
	if spawner, ok := e.SpawnedBy.Session(); ok {
		tags = append(tags, spawner.RoleTag("spawnedBy"))
	}
	if origin, ok := e.ForkedFrom.Session(); ok {
		tags = append(tags, origin.RoleTag("forkedFrom"))
	}
	return tags
}
