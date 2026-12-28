package main

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHarkTuiNamesNoWindow(t *testing.T) {
	t.Parallel()
	s := startServer(t, true)
	id := s.newSession(s.client(), "bash {\"command\":\"printf %s ${HARK_WINDOW_ID-unset}\",\"description\":\"Print the window\"}\nreply-stdout\n")
	var named atomic.Bool
	env := s.env()
	env["HARK_SERVER"] = front(t, s, func(_ http.ResponseWriter, r *http.Request) bool {
		if len(r.Header.Values("Hark-Window")) > 0 {
			named.Store(true)
		}
		return false
	})
	a := attach(t, env, id)
	a.typeLine("which window")
	s.await(id, "turn-ended", 1)
	if got := string(s.await(id, "assistant-text-appended", 1)[0].Data); !strings.Contains(got, `"text":"unset"`) {
		t.Errorf("a message typed in hark tui brings a window: %s", got)
	}
	if named.Load() {
		t.Error("a request names a window")
	}
}
