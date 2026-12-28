package loop

import (
	"fmt"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
)

// inheritedTurns counts the turns of a history that happened before the session itself was created.
type inheritedTurns struct {
	turns, inherited int
}

func inheritedTurnsFact(value *inheritedTurns) core.Fact {
	return core.NewFact(value, nil,
		core.On(func(t inheritedTurns, _ events.TurnStarted) inheritedTurns { t.turns++; return t }),
		core.On(func(t inheritedTurns, _ events.SessionCreated) inheritedTurns { t.inherited = t.turns; return t }),
	)
}

// forkNote tells a fork's model who it is, as the conversation and the system prompt it inherited are the original's.
// It has to stay true after turns of the fork's own, as it goes with every runtime session that takes over.
func forkNote(created events.SessionCreated, inherited int) string {
	original, forked := created.ForkedFrom.Session()
	if !forked {
		return ""
	}
	before := fmt.Sprintf("The first %d turns of this conversation happened there; any later ones are yours.", inherited)
	switch inherited {
	case 0:
		before = "It had no turns yet."
	case 1:
		before = "The first turn of this conversation happened there; any later ones are yours."
	}
	creator := "No session created you: the user reads your replies."
	if spawner, ok := created.SpawnedBy.Session(); ok {
		creator = fmt.Sprintf("Session %s created you: it is told when your turns end, and reads your last reply itself. You can't create sessions: if the task needs one, say so in your reply.", spawner)
	}
	return fmt.Sprintf(`<session-forked>
You are hark session %s, a fork of session %s. %s
You and session %[2]s go on separately: neither sees what the other does since the fork.
Its subagents, branches, worktrees and running commands are its own, not yours.
You share its files on disk, so edits by one of you change them for both.
%[4]s
This replaces what you were told before about your session ID and who created you.
</session-forked>`, created.SessionID, original, before, creator)
}
