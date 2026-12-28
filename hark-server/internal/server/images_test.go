package server_test

import (
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAnImageSentWithAMessageIsServedByItsID(t *testing.T) {
	srv := startServer(t)
	resp, err := srv.http.Post("http://hark/sessions", "application/json", strings.NewReader(`{"cwd":"`+t.TempDir()+`","runtime":"scripted","script":"reply ok\n"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	png := "\x89PNG\r\n\x1a\nabc"
	body := `{"text":"see [image 1]","images":[{"number":1,"data":"` + base64.StdEncoding.EncodeToString([]byte(png)) + `"}]}`
	resp, err = srv.http.Post("http://hark/sessions/00000000-0000-7000-8000-000000000001/messages", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("sending got %s", resp.Status)
	}

	for _, c := range []struct {
		id, status, mediaType, body string
	}{
		{"2cb922ecae93d405c9b9631a154ff097e354a411d5444196a182a0ffcbe63071", "200 OK", "image/png", png},
		{"0000000000000000000000000000000000000000000000000000000000000000", "404 Not Found", "application/json", `{"error":"image 0000000000000000000000000000000000000000000000000000000000000000 does not exist"}` + "\n"},
		{"nope", "400 Bad Request", "application/json", ""},
	} {
		resp, err := srv.http.Get("http://hark/images/" + c.id)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.Status != c.status || resp.Header.Get("Content-Type") != c.mediaType || c.body != "" && string(got) != c.body {
			t.Errorf("%s: got %s %s %q", c.id, resp.Status, resp.Header.Get("Content-Type"), got)
		}
	}
}

func TestAnImageNumberIsUsedOncePerSession(t *testing.T) {
	srv := startServer(t)
	resp, err := srv.http.Post("http://hark/sessions", "application/json", strings.NewReader(`{"cwd":"`+t.TempDir()+`","runtime":"scripted","script":"reply ok\n---\nreply ok\n"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	data := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nabc"))
	send := func(numbers ...string) (string, string) {
		t.Helper()
		var images []string
		for _, n := range numbers {
			images = append(images, `{"number":`+n+`,"data":"`+data+`"}`)
		}
		resp, err := srv.http.Post("http://hark/sessions/00000000-0000-7000-8000-000000000001/messages", "application/json", strings.NewReader(`{"text":"see","images":[`+strings.Join(images, ",")+`]}`))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.Status, string(body)
	}
	next := func() string {
		t.Helper()
		resp, err := srv.http.Get("http://hark/sessions/00000000-0000-7000-8000-000000000001/next-image")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}

	if got := next(); got != `{"nextImage":1}`+"\n" {
		t.Errorf("before any image: %s", got)
	}
	if status, body := send("2", "5"); status != "201 Created" {
		t.Fatalf("got %s %s", status, body)
	}
	if got := next(); got != `{"nextImage":6}`+"\n" {
		t.Errorf("after images 2 and 5: %s", got)
	}
	status, body := send("3", "5")
	if want := `{"error":"[image 5] already used in this session; the next free image number is 6"}` + "\n"; status != "409 Conflict" || body != want {
		t.Errorf("got %s %s", status, body)
	}
	if got := next(); got != `{"nextImage":6}`+"\n" {
		t.Errorf("the refused message was recorded: %s", got)
	}
	if status, body := send("3"); status != "201 Created" {
		t.Errorf("a gap's number was refused: %s %s", status, body)
	}
}
