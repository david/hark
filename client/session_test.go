package client

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// cutting serves each path by breaking its first answer in the middle.
func cutting(t *testing.T) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "s.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first := !seen[r.Method+r.URL.Path]
		seen[r.Method+r.URL.Path] = true
		if r.URL.Path == "/failing" {
			io.WriteString(w, "event: error\ndata: {\"error\":\"no such thing\"}\n\n")
			return
		}
		if r.URL.Path == "/events" {
			for id := range 3 {
				if fmt.Sprint(id) > r.Header.Get("Last-Event-ID") {
					fmt.Fprintf(w, "id: %d\nevent: e\ndata: %d\n\n", id, id)
				}
				if first && id == 1 {
					break
				}
			}
			if !first {
				return
			}
		} else {
			io.WriteString(w, "whole ")
			if !first {
				io.WriteString(w, "answer")
				return
			}
		}
		http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	})}
	go srv.Serve(listener)
	t.Cleanup(func() { srv.Close() })
	return socket
}

func TestInASessionAReadWhoseServerDiesGoesOn(t *testing.T) {
	for token, goesOn := range map[string]bool{"token": true, "": false} {
		t.Run(fmt.Sprintf("in a session: %v", goesOn), func(t *testing.T) {
			c, err := New(cutting(t), "", token, "")
			if err != nil {
				t.Fatal(err)
			}
			answer, err := c.Call(t.Context(), http.MethodGet, "/answer", nil)
			if (err == nil && string(answer) == "whole answer") != goesOn {
				t.Errorf("got %q, %v", answer, err)
			}
			var got []string
			err = c.Stream(t.Context(), "/events", func(f Frame) error { got = append(got, f.Data); return nil })
			want := []string{"0", "1", "2"}
			if !goesOn {
				want = want[:2]
			}
			if !slices.Equal(got, want) || (err == nil) != goesOn {
				t.Errorf("got %q, %v, want %q", got, err, want)
			}
			if _, err := c.Call(t.Context(), http.MethodPost, "/answer", "x"); err == nil {
				t.Error("what may have been done was done again")
			}
			if err := c.Stream(t.Context(), "/failing", func(Frame) error { return nil }); err == nil || !strings.Contains(err.Error(), "no such thing") {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestOnlyOutsideASessionIsStartingAServerSuggested(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s.sock")
	for token, want := range map[string]string{
		"token": "no hark server at " + socket + ": none came back within 60 seconds, and starting one is up to the user",
		"":      "no hark server at " + socket + " (start one with: hark-server run)",
	} {
		synctest.Test(t, func(t *testing.T) {
			c, err := New(socket, "", token, "")
			if err != nil {
				t.Fatal(err)
			}
			began := time.Now()
			if _, err := c.Call(t.Context(), http.MethodPost, "/answer", "x"); err == nil || err.Error() != want {
				t.Errorf("got %v, want %s", err, want)
			}
			if waited := time.Since(began); (waited >= sessionPatience) != (token != "") {
				t.Errorf("it waited %s", waited)
			}
		})
	}
}
