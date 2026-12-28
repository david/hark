package client

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	api "github.com/david/hark/hark-api"
)

func TestAClientCanReadAnAnswerWhateverItDoesntUseOfIt(t *testing.T) {
	const row = `{"sessionId":"s1","status":"idle","context":"none","forkedFrom":7,"title":["new"],"new":{}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "["+row+"]")
	}))
	defer srv.Close()
	c, err := New(srv.URL, "", "", "secret")
	if err != nil {
		t.Fatal(err)
	}
	list, err := c.Sessions(t.Context())
	if want := (api.ListedSession{SessionID: "s1", Status: "idle"}); err != nil || len(list) != 1 || list[0] != want {
		t.Errorf("got %+v, %v", list, err)
	}
}
