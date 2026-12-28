package main

import (
	"encoding/json"
	"image/color"
	"net/http"
	"strings"
	"testing"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

func (s *testServer) fork(c *client.Client, id, title string) string {
	s.t.Helper()
	data, err := c.Call(s.t.Context(), http.MethodPost, "/sessions/"+id+"/fork", map[string]string{"title": title})
	var forked struct{ SessionID string }
	if err == nil {
		err = json.Unmarshal(data, &forked)
	}
	if err != nil {
		s.t.Fatal(err)
	}
	return forked.SessionID
}

func TestAForkShowsItsOriginalsConversationThenItsOwn(t *testing.T) {
	t.Parallel()
	s := startServer(t, false)
	c := s.client()
	say := func(id, text string, turn int, images ...api.Image) {
		t.Helper()
		if _, err := c.Send(t.Context(), id, text, images...); err != nil {
			t.Fatal(err)
		}
		s.await(id, "turn-ended", turn)
	}
	original, err := c.NewSession(t.Context(), api.NewSession{Title: "Birds", Runtime: "scripted", Script: "reply PELICAN\n---\nreply PELICAN\n---\nreply PELICAN\n", Cwd: s.dir})
	if err != nil {
		t.Fatal(err)
	}
	say(original, "look at [image 1]", 1, api.Image{Number: 1, Data: picture(t, 30, 20, color.RGBA{0, 128, 255, 255})})
	child := s.fork(c, original, "")
	say(original, "only in the original", 2)
	say(child, "in the child", 1)
	grandchild := s.fork(c, child, "Third")
	say(child, "only in the child", 2)

	a := attach(t, s.env(), grandchild)
	a.waitFor(t, "forked here from session "+child, `forked here from session "Birds"`, "thumbnails: [image 1]")
	a.typeLine("in the grandchild")
	s.await(grandchild, "turn-ended", 1)
	text := a.wait(t, "the last turn's end", func(text string) bool {
		_, after, found := strings.Cut(text, "you: in the grandchild")
		return found && strings.Contains(after, "● PELICAN") && strings.Contains(after, "\n· ")
	})
	last := 0
	for _, want := range []string{"you: look at [image 1]", `· forked here from session "Birds"`, "you: in the child", "· forked here from session " + child, "you: in the grandchild"} {
		if strings.Count(text, want) != 1 || strings.Index(text, want) < last {
			t.Errorf("%q isn't shown once and in order:\n%s", want, text)
		}
		last = strings.Index(text, want)
	}
	for _, hidden := range []string{"only in", "queued", "running", "Working"} {
		if strings.Contains(text, hidden) {
			t.Errorf("%q is shown:\n%s", hidden, text)
		}
	}
}
