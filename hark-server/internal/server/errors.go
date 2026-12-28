package server

import (
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"

	api "github.com/david/hark/hark-api"
	"github.com/david/hark/hark-server/internal/loop"
	"github.com/david/hark/hark-server/internal/messages/read_messages"
	"github.com/david/hark/hark-server/internal/messages/send_message"
	"github.com/david/hark/hark-server/internal/sessions"
	"github.com/david/hark/hark-server/internal/sessions/append_client_event"
	"github.com/david/hark/hark-server/internal/sessions/archive_session"
	"github.com/david/hark/hark-server/internal/sessions/create_session"
	"github.com/david/hark/hark-server/internal/sessions/fork_session"
	"github.com/david/hark/hark-server/internal/sessions/replace_context"
	"github.com/david/hark/hark-server/internal/sessions/subscribe_session"
	"github.com/david/hark/hark-server/internal/turns/add_skill"
)

type httpError struct {
	status int
	err    error
}

func (e httpError) Error() string { return e.err.Error() }

func badRequest(err error) error {
	return httpError{http.StatusBadRequest, err}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.MarshalWrite(w, v); err == nil {
		w.Write([]byte("\n"))
	}
}

func writeError(w http.ResponseWriter, log *slog.Logger, err error) {
	status := http.StatusInternalServerError
	var httpErr httpError
	var notFound sessions.ErrNotFound
	var killed sessions.ErrKilled
	var archived sessions.ErrArchived
	var running archive_session.ErrRunning
	var pending archive_session.ErrPending
	var forkRunning fork_session.ErrRunning
	var noReply read_messages.ErrNoReply
	var noHistory loop.ErrNoHistory
	var cannotFit loop.ErrCannotFit
	var pastEnd replace_context.ErrPastEnd
	var inTurn replace_context.ErrInTurn
	var unreceived replace_context.ErrUnreceived
	var further replace_context.ErrReplacedFurther
	var usedRuntimeSession replace_context.ErrRuntimeSessionUsed
	var unknownSkill add_skill.ErrUnknownSkill
	var loop subscribe_session.ErrLoop
	var notShown append_client_event.ErrNotShown
	var notTaking append_client_event.ErrNotTaking
	var imageUsed send_message.ErrImageNumberUsed
	switch {
	case errors.As(err, &httpErr):
		status = httpErr.status
	case errors.As(err, &notFound):
		status = http.StatusNotFound
	case errors.As(err, &noReply), errors.As(err, &noHistory):
		status = http.StatusNotFound
	case errors.As(err, &killed), errors.As(err, &archived), errors.As(err, &running), errors.As(err, &pending), errors.As(err, &forkRunning),
		errors.As(err, &pastEnd), errors.As(err, &inTurn), errors.As(err, &unreceived), errors.As(err, &further), errors.As(err, &usedRuntimeSession), errors.As(err, &cannotFit):
		status = http.StatusConflict
	case errors.As(err, &unknownSkill):
		status = http.StatusNotFound
	case errors.Is(err, add_skill.ErrUnknownCall), errors.Is(err, add_skill.ErrCallFinished):
		status = http.StatusConflict
	case errors.Is(err, create_session.ErrSessionExists):
		status = http.StatusConflict
	case errors.As(err, &loop), errors.Is(err, subscribe_session.ErrSelf), errors.As(err, &imageUsed), errors.As(err, &notShown), errors.As(err, &notTaking):
		status = http.StatusConflict
	case errors.Is(err, append_client_event.ErrOtherSession), errors.Is(err, send_message.ErrNotTheUser):
		status = http.StatusForbidden
	default:
		log.Error("request failed", "err", err)
	}
	writeJSON(w, status, api.Error{Error: err.Error()})
}
