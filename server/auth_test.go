package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTCPRequestsNeedTheServerTokenAndNoSessionToken(t *testing.T) {
	handler := requireServerToken("server-secret", slog.New(slog.DiscardHandler), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	for _, c := range []struct {
		headers map[string]string
		status  int
		body    string
	}{
		{map[string]string{"Authorization": "Bearer server-secret"}, http.StatusTeapot, ""},
		{map[string]string{"Authorization": "bearer server-secret", "Hark-Client": "ui"}, http.StatusTeapot, ""},
		{nil, http.StatusUnauthorized, `{"error":"this server needs HARK_SERVER_TOKEN"}`},
		{map[string]string{"Authorization": "Bearer "}, http.StatusUnauthorized, `{"error":"this server needs HARK_SERVER_TOKEN"}`},
		{map[string]string{"Authorization": "Basic server-secret"}, http.StatusUnauthorized, `{"error":"this server needs HARK_SERVER_TOKEN"}`},
		{map[string]string{"Authorization": "Bearer server-secreT"}, http.StatusUnauthorized, `{"error":"invalid HARK_SERVER_TOKEN"}`},
		{map[string]string{"Authorization": "Bearer server-secret", "Hark-Session-Token": "x"}, http.StatusUnauthorized, `{"error":"HARK_SESSION_TOKEN is only accepted on the server's socket"}`},
	} {
		req := httptest.NewRequest(http.MethodGet, "/sessions", nil)
		for name, value := range c.headers {
			req.Header.Set(name, value)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != c.status || strings.TrimSpace(rec.Body.String()) != c.body {
			t.Errorf("%v: got %d %q, want %d %q", c.headers, rec.Code, rec.Body.String(), c.status, c.body)
		}
		if challenge := rec.Header().Get("WWW-Authenticate"); (c.status == http.StatusUnauthorized) != (challenge == "Bearer") {
			t.Errorf("%v: WWW-Authenticate is %q", c.headers, challenge)
		}
	}
}
