package server_test

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/server"
)

func TestTheRunnersEndpointsAreOnTheSocketAndForRunnersOnly(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := startServer(t, func(cfg *server.Config) { cfg.Listener, cfg.ServerToken = listener, "server-secret" })
	for _, tc := range []struct {
		name, base string
		http       *http.Client
		status     int
		body       string
	}{
		{"socket", "http://hark", srv.http, http.StatusUnauthorized, "unknown runner"},
		{"TCP", "http://" + listener.Addr().String(), http.DefaultClient, http.StatusNotFound, "not found"},
	} {
		for method, path := range map[string]string{http.MethodGet: "/runners/x/orders", http.MethodPost: "/runners/x/records"} {
			req, err := http.NewRequestWithContext(t.Context(), method, tc.base+path, strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer server-secret")
			resp, err := tc.http.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != tc.status || !strings.Contains(string(body), tc.body) {
				t.Errorf("%s, %s %s: got %s %s, want %d", tc.name, method, path, resp.Status, body, tc.status)
			}
		}
	}
}
