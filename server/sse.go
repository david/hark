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

	"hark/core"
	"hark/events"
	"hark/sessions"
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

func (a *api) allEvents(w http.ResponseWriter, r *http.Request, _ caller) error {
	item, since, err := streamParams(r)
	if err != nil {
		return err
	}
	if r.URL.Query().Get("history") != "" {
		return badRequest(errors.New("history is of one session: every session's events hold all of them already"))
	}
	return a.stream(w, r, item, core.Query{item}, since, nil)
}

func (a *api) sessionEvents(w http.ResponseWriter, r *http.Request, _ caller) error {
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
	if r.URL.Query().Get("history") == "1" {
		history, err := sessions.HistoryOf(r.Context(), a.store, id)
		if err != nil {
			return err
		}
		return a.stream(w, r, item, history.Query(item.Types...), since, history.Includes)
	}
	return a.stream(w, r, item, core.Query{item}, since, nil)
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

// stream sends the stored events that match the query and that include, if given, accepts, and the transient ones that
// match live.
func (a *api) stream(w http.ResponseWriter, r *http.Request, live core.QueryItem, query core.Query, since int64, include func(core.StoredEvent) bool) error {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return errors.New("streaming is not supported")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	follow := r.URL.Query().Get("follow") == "1"
	var transients <-chan core.StoredEvent
	if follow {
		var stop func()
		transients, stop = a.transients.Follow(live)
		defer stop()
	}
	ticker := time.NewTicker(keepalive)
	defer ticker.Stop()
	position := since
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
		select {
		case <-changed:
		case event := <-transients:
			if err := writeFrame(w, event); err != nil {
				a.streamFailed(w, err)
				return nil
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return nil
			}
			flusher.Flush()
		case <-r.Context().Done():
			return nil
		}
	}
}

// The 200 header is already sent, so the failure travels as an error event the client turns into a failure.
func (a *api) streamFailed(w http.ResponseWriter, err error) {
	a.cfg.Log.Error("stream failed", "err", err)
	data, _ := json.Marshal(map[string]string{"error": err.Error()})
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
