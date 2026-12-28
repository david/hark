package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	api "github.com/david/hark/hark-api"
)

func requireServerToken(token string, log *slog.Logger, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := checkServerToken(r, want); err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, log, httpError{http.StatusUnauthorized, err})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func checkServerToken(r *http.Request, want [sha256.Size]byte) error {
	if r.Header.Get(api.HeaderSessionToken) != "" {
		return errors.New("HARK_SESSION_TOKEN is only accepted on the server's socket")
	}
	scheme, given, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || given == "" {
		return errors.New("this server needs HARK_SERVER_TOKEN")
	}
	got := sha256.Sum256([]byte(given))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		return errors.New("invalid HARK_SERVER_TOKEN")
	}
	return nil
}
