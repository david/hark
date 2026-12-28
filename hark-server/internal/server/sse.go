package server

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	api "github.com/david/hark/hark-api"
	"github.com/david/hark/hark-server/internal/core"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/sessions"
)

const (
	batchSize = 500
	keepalive = 15 * time.Second
)

type envelope struct {
	Position   int64          `json:"position,omitzero"`
	Type       string         `json:"type"`
	Tags       []string       `json:"tags"`
	Data       jsontext.Value `json:"data"`
	Metadata   jsontext.Value `json:"metadata"`
	RecordedAt string         `json:"recordedAt"`
}

func (a *handlers) allEvents(w http.ResponseWriter, r *http.Request, _ caller) error {
	item, since, err := streamParams(r)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("history") != "" {
		return badRequest(errors.New("history is of one session: every session's events hold all of them already"))
	}
	return a.stream(w, r, item, core.Query{item}, since, nil, nil)
}

func (a *handlers) sessionEvents(w http.ResponseWriter, r *http.Request, c caller) error {
	id, err := pathSession(r)
	if err != nil {
		return err
	}
	item, since, err := streamParams(r)
	if err != nil {
		return err
	}
	if err := sessions.MustExist(r.Context(), a.store, id); err != nil {
		return err
	}
	item.Tags = []string{id.Tag().String()}
	var toWindow <-chan core.StoredEvent
	if following(r) && !c.window.IsNone() {
		var stop func()
		toWindow, stop = a.windows.Follow(c.window, item)
		defer stop()
	}
	if r.URL.Query().Get("history") == "1" {
		history, err := sessions.HistoryOf(r.Context(), a.store, id)
		if err != nil {
			return err
		}
		return a.stream(w, r, item, history.Query(item.Types...), since, history.Includes, toWindow)
	}
	return a.stream(w, r, item, core.Query{item}, since, nil, toWindow)
}

func streamParams(r *http.Request) (core.QueryItem, int64, error) {
	var item core.QueryItem
	if raw := r.URL.Query().Get("type"); raw != "" {
		types, err := events.ResolveTypes(strings.Split(raw, ","))
		if err != nil {
			return item, 0, badRequest(err)
		}
		item.Types = types
	}
	since := r.URL.Query().Get("since")
	if lastEventID := r.Header.Get("Last-Event-ID"); lastEventID != "" {
		since = lastEventID
	}
	if since == "" {
		return item, 0, nil
	}
	position, err := strconv.ParseInt(since, 10, 64)
	if err != nil || position < 0 {
		return item, 0, badRequest(fmt.Errorf("invalid position %q", since))
	}
	return item, position, nil
}

func following(r *http.Request) bool {
	return r.URL.Query().Get("follow") == "1"
}

// stream sends the stored events that match the query and that include, if given, accepts, the transient ones that match
// live, and those sent to the one window that follows, if toWindow isn't nil.
func (a *handlers) stream(w http.ResponseWriter, r *http.Request, live core.QueryItem, query core.Query, since int64, include func(core.StoredEvent) bool, toWindow <-chan core.StoredEvent) error {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return errors.New("streaming is not supported")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	follow := following(r)
	var transients <-chan core.StoredEvent
	if follow {
		var stop func()
		transients, stop = a.transients.Follow(live)
		defer stop()
	}
	ticker := time.NewTicker(keepalive)
	defer ticker.Stop()
	position, caughtUp := since, false
	for {
		changed := a.store.Changed()
		batch, last, err := a.store.Read(r.Context(), query, position, batchSize)
		if err != nil {
			if r.Context().Err() == nil {
				a.streamFailed(w, err)
			}
			return nil
		}
		for _, event := range batch {
			if include != nil && !include(event) {
				continue
			}
			if err := writeFrame(w, event); err != nil {
				a.streamFailed(w, err)
				return nil
			}
		}
		flusher.Flush()
		position = last
		if len(batch) == batchSize {
			continue
		}
		if !follow {
			return nil
		}
		if !caughtUp {
			caughtUp = true
			// A client can't otherwise tell the events there were from new ones.
			if _, err := fmt.Fprint(w, ": caught up\n\n"); err != nil {
				return nil
			}
			flusher.Flush()
		}
		var unstored core.StoredEvent
		select {
		case <-changed:
			continue
		case unstored = <-transients:
		case unstored = <-toWindow:
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return nil
			}
			flusher.Flush()
			continue
		case <-r.Context().Done():
			return nil
		}
		if err := writeFrame(w, unstored); err != nil {
			a.streamFailed(w, err)
			return nil
		}
		flusher.Flush()
	}
}

// The 200 header is already sent, so the failure travels as an error event the client turns into a failure.
func (a *handlers) streamFailed(w http.ResponseWriter, err error) {
	a.cfg.Log.Error("stream failed", "err", err)
	data, _ := json.Marshal(api.Error{Error: err.Error()})
	fmt.Fprintf(w, "event: error\ndata: %s\n\n", data)
}

// A transient event's frame has no id, as it is no point to resume from.
func writeFrame(w http.ResponseWriter, event core.StoredEvent) error {
	data, err := json.Marshal(envelope{
		Position:   event.Position,
		Type:       event.Type,
		Tags:       event.Tags,
		Data:       event.Data,
		Metadata:   event.Metadata,
		RecordedAt: event.RecordedAt,
	})
	if err != nil {
		return err
	}
	if event.Position > 0 {
		if _, err := fmt.Fprintf(w, "id: %d\n", event.Position); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.Type, data)
	return err
}
