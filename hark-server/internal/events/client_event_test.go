package events

import (
	"strings"
	"testing"

	"github.com/david/hark/hark-server/internal/core"
)

func TestAClientEventIsStoredUnderItsOwnTypeAndTaggedToItsSession(t *testing.T) {
	event := ClientEvent{
		Name:      must(ParseClientEventName("client:note")),
		SessionID: must(ParseSessionID("00000000-0000-7000-8000-000000000001")),
		Payload:   must(ParseClientPayload([]byte(`{ "a": [1, 2] }`))),
	}
	data, err := core.Encode(event)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"sessionId":"00000000-0000-7000-8000-000000000001","payload":{"a":[1,2]}}`; string(data) != want {
		t.Errorf("got %s, want %s", data, want)
	}
	if event.Type() != "client:note" || len(event.Tags()) != 1 || event.Tags()[0].String() != "session:00000000-0000-7000-8000-000000000001" {
		t.Errorf("type %s, tags %v", event.Type(), event.Tags())
	}
}

func TestClientEventNamesAreKebabCaseAfterTheClientPrefix(t *testing.T) {
	for _, good := range []string{"client:note", "client:a", "client:session-recap2", "client:" + strings.Repeat("a", 63)} {
		if _, err := ParseClientEventName(good); err != nil {
			t.Errorf("ParseClientEventName(%q): %v", good, err)
		}
	}
	for _, bad := range []string{"note", "client:", "client:Note", "client:note.v1", "client:-note", "client:note-", "client:a--b", "client:1note", "client:a_b", "Client:note", "client:" + strings.Repeat("a", 64)} {
		if _, err := ParseClientEventName(bad); err == nil {
			t.Errorf("ParseClientEventName(%q) succeeded", bad)
		}
	}
}

func TestAClientPayloadIsAJSONObjectOfAtMost64KiB(t *testing.T) {
	fits := `{"a":"` + strings.Repeat("x", MaxClientPayload-8) + `"}`
	for _, good := range []string{`{}`, `{"a":{"b":null}}`, fits, " " + fits + "\n"} {
		if _, err := ParseClientPayload([]byte(good)); err != nil {
			t.Errorf("ParseClientPayload(%.20q): %v", good, err)
		}
	}
	tooBig := `{"a":"` + strings.Repeat("x", MaxClientPayload-7) + `"}`
	for _, bad := range []string{``, `[]`, `1`, `"a"`, `null`, `{`, `{"a":1,"a":2}`, `{} {}`, tooBig} {
		if _, err := ParseClientPayload([]byte(bad)); err == nil {
			t.Errorf("ParseClientPayload(%.20q) succeeded", bad)
		}
	}
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}
