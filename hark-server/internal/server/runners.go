package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/loop"
)

// untilStopped serves the API until stopping ends. A server that is to be back soon still finishes the requests it has,
// so that each takes effect once; only the streams end, whose clients then follow the next server.
func untilStopped(stopping context.Context, cfg Config, api http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stopping.Err() != nil && !restarts(stopping) {
			writeError(w, cfg.Log, httpError{http.StatusServiceUnavailable, errors.New("the hark server is stopping")})
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(stopping, func() {
			if !restarts(stopping) || following(r) {
				cancel()
			}
		})()
		api.ServeHTTP(w, r.WithContext(ctx))
	})
}

// socketRoutes adds what the runners call. They are on the server's machine, so TCP doesn't have them. A server that
// stops still serves them until their turns have ended.
func socketRoutes(stopping context.Context, api http.Handler, cfg Config, manager *loop.Manager) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", api)
	handle := func(pattern string, h func(w http.ResponseWriter, r *http.Request, id, secret string) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			secret, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			err := h(w, r, r.PathValue("id"), secret)
			if errors.Is(err, loop.ErrUnknownRunner) {
				err = httpError{http.StatusUnauthorized, err}
			}
			if err != nil && r.Context().Err() == nil {
				writeError(w, cfg.Log, err)
			}
		})
	}
	handle("GET "+protocol.OrdersPath, func(w http.ResponseWriter, r *http.Request, id, secret string) error {
		// Each order goes out on its own, as JSON values one after the other.
		out := http.NewResponseController(w)
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(stopping, func() {
			if restarts(stopping) {
				cancel()
			}
		})()
		err := manager.Orders(ctx, id, secret, r.URL.Query().Get(protocol.TurnParameter), func(order protocol.Order) error {
			data, err := protocol.Encode(order)
			if err != nil {
				return err
			}
			if _, err := w.Write(append(data, '\n')); err != nil {
				return err
			}
			return out.Flush()
		})
		if ctx.Err() != nil {
			return nil
		}
		return err
	})
	handle("POST "+protocol.RecordsPath, func(w http.ResponseWriter, r *http.Request, id, secret string) error {
		// No limit on its size: a command's output is as long as hark.toml allows.
		data, err := io.ReadAll(r.Body)
		if err != nil {
			return err
		}
		var record protocol.Record
		if err := protocol.Decode(data, &record); err != nil {
			return badRequest(err)
		}
		err = manager.Record(r.Context(), id, secret, record)
		if err != nil && !errors.As(err, &protocol.Refused{}) && !errors.As(err, &protocol.Failed{}) {
			if errors.Is(err, loop.ErrUnknownRunner) {
				return err
			}
			// Without an answer, the runner sends the record again.
			return httpError{http.StatusServiceUnavailable, err}
		}
		writeJSON(w, http.StatusOK, protocol.AnswerTo(err))
		return nil
	})
	return mux
}
