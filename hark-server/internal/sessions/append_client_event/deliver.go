package append_client_event

import (
	"context"
	"errors"
	"fmt"

	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

var ErrOtherSession = errors.New("a session can send events only to windows that show it: --session must be the calling session")

type ErrNotShown struct {
	Window    core.WindowID
	SessionID events.SessionID
}

func (e ErrNotShown) Error() string {
	return fmt.Sprintf("window %s isn't showing session %s: it was closed, shows another session, or is reconnecting; try again in a few seconds", e.Window, e.SessionID)
}

type ErrNotTaking struct {
	Window core.WindowID
}

func (e ErrNotTaking) Error() string {
	return fmt.Sprintf("window %s isn't taking events: too many already wait for it; try again in a few seconds", e.Window)
}

// DecideDelivery lets a session reach only the windows that show it, so an agent can't act on a window its user isn't
// talking to it in. The user may reach any.
func DecideDelivery(actor core.Actor, command Command, exists bool) (core.Event, error) {
	if !exists {
		return nil, sessions.ErrNotFound{SessionID: command.event.SessionID}
	}
	if actor.IsSession() && actor != command.event.SessionID.Actor() {
		return nil, ErrOtherSession
	}
	return command.event, nil
}

// Deliver sends the event to one window that shows the session, instead of storing it.
func Deliver(ctx context.Context, store *core.EventStore, windows *core.Windows, window core.WindowID, actor core.Actor, client core.ClientLabel, command Command) error {
	var exists bool
	if err := core.Load(ctx, store, sessionExists(command.event.SessionID, &exists)); err != nil {
		return err
	}
	event, err := DecideDelivery(actor, command, exists)
	if err != nil {
		return err
	}
	err = windows.Deliver(window, actor, client, event)
	switch {
	case errors.Is(err, core.ErrWindowNotFollowing):
		return ErrNotShown{window, command.event.SessionID}
	case errors.Is(err, core.ErrWindowBehind):
		return ErrNotTaking{window}
	}
	return err
}
