package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"hark/loop"
	"hark/runner"
)

// socketRoutes adds what the server's own runners call. They are on its machine, so TCP doesn't have them. Once stopping
// ends only they are still served, until their turns have ended.
func socketRoutes(stopping context.Context, api http.Handler, cfg Config, manager *loop.Manager) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if stopping.Err() != nil {
			writeError(w, cfg.Log, httpError{http.StatusServiceUnavailable, errors.New("the hark server is stopping")})
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(stopping, cancel)()
		api.ServeHTTP(w, r.WithContext(ctx))
	})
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
	handle("GET /runners/{id}/orders", func(w http.ResponseWriter, r *http.Request, id, secret string) error {
		// Each order goes out on its own, as JSON values one after the other.
		out := http.NewResponseController(w)
		return manager.Orders(r.Context(), id, secret, func(order runner.Order) error {
			data, err := runner.Encode(order)
			if err != nil {
				return err
			}
			if _, err := w.Write(append(data, '\n')); err != nil {
				return err
			}
			return out.Flush()
		})
	})
	handle("POST /runners/{id}/records", func(w http.ResponseWriter, r *http.Request, id, secret string) error {
		// No limit on its size: a command's output is as long as hark.toml allows.
		data, err := io.ReadAll(r.Body)
		if err != nil {
			return err
		}
		var record runner.Record
		if err := runner.Decode(data, &record); err != nil {
			return badRequest(err)
		}
		if err := manager.Record(r.Context(), id, secret, record); errors.Is(err, loop.ErrUnknownRunner) {
			return err
		} else {
			writeJSON(w, http.StatusOK, runner.AnswerTo(err))
		}
		return nil
	})
	return mux
}
