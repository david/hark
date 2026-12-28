package main

import (
	"context"
	"os"
	"strings"
	"testing"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/clienttest"
	"github.com/david/hark/hark-server/internal/harktest"
	"github.com/david/hark/hark-server/internal/harktest/servertest"
	"github.com/david/hark/hark-server/internal/server"
)

const testSession = "00000000-0000-7000-8000-000000000001"

func serve(t *testing.T, cfg server.Config) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := server.Run(ctx, cfg); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() { cancel(); <-stopped })
	if err := clienttest.WaitReady(cfg.Socket, stopped); err != nil {
		t.Fatal(err)
	}
}

func TestAnAgentSendsAnEventToTheWindowItsUserTypedIn(t *testing.T) {
	linkHark(t)
	dir, err := os.MkdirTemp("", "hark")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	cfg := servertest.Config(dir, harktest.IDs(), harktest.Clock())
	serve(t, cfg)
	window, err := client.New(cfg.Socket, "", "", "", client.WithWindow("11111111-1111-4111-8111-111111111111"))
	if err != nil {
		t.Fatal(err)
	}
	script := `bash {"command":"hark events append --session $HARK_SESSION_ID --window $HARK_WINDOW_ID --type client:note --payload '{\"a\": 1}'","description":"Send an event to the window"}` + "\nreply-stdout\n"
	if _, err := window.NewSession(t.Context(), api.NewSession{Runtime: "scripted", Script: script, Cwd: dir}); err != nil {
		t.Fatal(err)
	}

	seen := clienttest.FollowUntil(t, window, "/sessions/"+testSession+"/events", func() {
		if _, err := window.Send(t.Context(), testSession, "go"); err != nil {
			t.Error(err)
		}
	}, func(e client.Event) bool { return e.Name() == "turn-ended" })

	var notes, replies []client.Event
	for _, e := range seen {
		switch e.Name() {
		case "client:note":
			notes = append(notes, e)
		case "assistant-text-appended":
			replies = append(replies, e)
		}
	}
	if len(notes) != 1 || !notes[0].Transient() || string(notes[0].Data) != `{"sessionId":"`+testSession+`","payload":{"a":1}}` || string(notes[0].Metadata) != `{"actor":"session:`+testSession+`","client":"none"}` {
		t.Errorf("the window got %+v, want the event once, with no position", notes)
	}
	if len(replies) != 1 || !strings.Contains(string(replies[0].Data), `"text":"{\"delivered\":true}\n"`) {
		t.Errorf("the command printed %+v", replies)
	}
}
