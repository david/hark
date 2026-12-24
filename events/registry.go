package events

import (
	"fmt"
	"strings"
)

var Registry = []string{
	SessionCreated{}.Type(),
	SessionTitled{}.Type(),
	SessionKilled{}.Type(),
	SessionArchived{}.Type(),
	SessionUnarchived{}.Type(),
	ScriptAttached{}.Type(),
	Subscribed{}.Type(),
	Unsubscribed{}.Type(),
	MessageReceived{}.Type(),
	TurnStarted{}.Type(),
	RuntimeSessionBound{}.Type(),
	CompactionRequested{}.Type(),
	CompactionStarted{}.Type(),
	SessionCompacted{}.Type(),
	CompactionFailed{}.Type(),
	ContextReplaced{}.Type(),
	RunRequested{}.Type(),
	RunStarted{}.Type(),
	RunEnded{}.Type(),
	ContextWindowReported{}.Type(),
	AssistantTextAppended{}.Type(),
	AssistantThinkingAppended{}.Type(),
	AssistantMessageCompleted{}.Type(),
	ToolCallRequested{}.Type(),
	ToolCallCompleted{}.Type(),
	TurnEnded{}.Type(),
	RateLimitObserved{}.Type(),
	ContextLoaded{}.Type(),
	SkillAdded{}.Type(),
	FileChangeSent{}.Type(),
	CatalogChangeSent{}.Type(),
}

// ResolveTypes passes a client event's type through as given: the server never knows which ones exist.
func ResolveTypes(names []string) ([]string, error) {
	var types []string
	for _, name := range names {
		if IsClientType(name) {
			if _, err := ParseClientEventName(name); err != nil {
				return nil, err
			}
			types = append(types, name)
			continue
		}
		matched := false
		for _, stored := range Registry {
			if stored == name || strings.HasPrefix(stored, name+".") && !strings.Contains(name, ".") {
				types = append(types, stored)
				matched = true
			}
		}
		if !matched {
			return nil, fmt.Errorf("unknown event type %q (known: %s)", name, strings.Join(Registry, ", "))
		}
	}
	return types, nil
}
