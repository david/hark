package api_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	api "github.com/david/hark/hark-api"
	"github.com/david/hark/hark-api/recorded"
)

func TestTheAnswersHaveWhatTheAPIPromises(t *testing.T) {
	exchanges, err := recorded.Answers()
	if err != nil {
		t.Fatal(err)
	}
	const failed = "a request that failed"
	answers := map[string][]jsontext.Value{}
	for _, e := range exchanges {
		switch {
		case e.Answer == nil:
		case e.Status >= 400:
			answers[failed] = append(answers[failed], e.Answer)
		default:
			answers[e.Route] = append(answers[e.Route], e.Answer)
		}
	}
	for route, promise := range map[string]any{
		"POST /sessions":                api.CreatedSession{},
		"GET /sessions":                 []api.ListedSession{},
		"GET /sessions/{id}":            api.Session{},
		"POST /sessions/{id}/messages":  api.SentMessage{},
		"POST /sessions/{id}/context":   api.ReplacedContext{},
		"POST /sessions/{id}/runs":      api.RequestedRun{},
		"POST /sessions/{id}/interrupt": api.Interrupted{},
		"POST /sessions/{id}/archive":   api.ArchivedSession{},
		"GET /sessions/{id}/next-image": api.NextImage{},
		"GET /context":                  api.Context{},
		"POST /context/files":           api.LoadedText{},
		"POST /skills/{name}/add":       api.LoadedText{},
		failed:                          api.Error{},
	} {
		checkPromise(t, route, answers[route], promise)
	}
}

func TestTheEventsHaveWhatTheAPIPromises(t *testing.T) {
	events, err := recorded.Events()
	if err != nil {
		t.Fatal(err)
	}
	var metadata, data []jsontext.Value
	of := map[string][]jsontext.Value{}
	for _, line := range events {
		var e api.Event
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatal(err)
		}
		metadata, data = append(metadata, e.Metadata), append(data, e.Data)
		of[e.Type] = append(of[e.Type], e.Data)
	}
	checkPromise(t, "the envelope", events, api.Event{})
	checkPromise(t, "the metadata", metadata, api.Metadata{})
	checkPromise(t, "every event", data, api.OfSession{})
	for name, promise := range map[string]any{
		api.EventSessionCreated:        api.SessionCreated{},
		api.EventSessionTitled:         api.SessionTitled{},
		api.EventMessageReceived:       api.MessageReceived{},
		api.EventTurnStarted:           api.TurnStarted{},
		api.EventTurnEnded:             api.TurnEnded{},
		api.EventAssistantTextAppended: api.AssistantTextAppended{},
		api.EventToolCallRequested:     api.ToolCallRequested{},
		api.EventToolCallCompleted:     api.ToolCallCompleted{},
		api.EventRunRequested:          api.RunRequested{},
		api.EventRunStarted:            api.RunStarted{},
		api.EventRunEnded:              api.RunEnded{},
		api.EventContextReplaced:       api.ContextReplaced{},
		api.EventContextWindowReported: api.ContextWindowReported{},
		api.EventSkillAdded:            api.SkillAdded{},
		api.EventFileChangeSent:        api.FileChangeSent{},
		api.EventCatalogChangeSent:     api.CatalogChangeSent{},
	} {
		checkPromise(t, name, of[name+".v1"], promise)
	}
}

var index = regexp.MustCompile(`/[0-9]+`)

// checkPromise reads what the server sent as a value of promise's type. Each field of that has to be what was sent under
// the same name, and has to have a value somewhere, or a name that the server doesn't use would go unnoticed.
func checkPromise(t *testing.T, what string, sent []jsontext.Value, promise any) {
	t.Helper()
	proved := map[string]bool{}
	for _, one := range sent {
		value := reflect.New(reflect.TypeOf(promise)).Interface()
		if err := json.Unmarshal(one, value); err != nil {
			t.Errorf("%s: %T can't read %s: %v", what, promise, one, err)
			continue
		}
		read, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		all := flat(t, one)
		for path, value := range flat(t, read) {
			field := index.ReplaceAllString(path, "")
			if value == nil || reflect.ValueOf(value).IsZero() {
				proved[field] = proved[field]
				continue
			}
			proved[field] = true
			if all[path] != value {
				t.Errorf("%s: %T reads %v at %s of %s", what, promise, value, path, one)
			}
		}
	}
	if len(proved) == 0 {
		t.Errorf("%s: nothing recorded for %T", what, promise)
	}
	for field, ok := range proved {
		// A list or an object that is missing here has values in another one.
		for other, has := range proved {
			ok = ok || has && strings.HasPrefix(other, field+"/")
		}
		if !ok {
			t.Errorf("%s: nothing recorded has a value for %s of %T", what, field, promise)
		}
	}
}

// flat has the value of each path in JSON: nil for an empty list.
func flat(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	all := map[string]any{}
	var add func(at string, value any)
	add = func(at string, value any) {
		switch value := value.(type) {
		case map[string]any:
			for name, field := range value {
				add(at+"/"+name, field)
			}
		case []any:
			if len(value) == 0 {
				all[at] = nil
			}
			for i, element := range value {
				add(at+"/"+strconv.Itoa(i), element)
			}
		default:
			all[at] = value
		}
	}
	add("", value)
	return all
}

func TestTheRequestsHaveEveryFieldThatTheServerTakes(t *testing.T) {
	exchanges, err := recorded.Answers()
	if err != nil {
		t.Fatal(err)
	}
	requests := map[string]any{
		"POST /sessions":               &api.NewSession{},
		"POST /sessions/{id}/messages": &api.SendMessage{},
		"POST /sessions/{id}/runs":     &api.RequestRun{},
		"POST /sessions/{id}/events":   &api.AppendEvent{},
	}
	seen := map[string]bool{}
	for _, e := range exchanges {
		request := requests[e.Route]
		if request == nil {
			continue
		}
		seen[e.Route] = true
		if err := json.Unmarshal(e.Request.Body, request, json.RejectUnknownMembers(true)); err != nil {
			t.Errorf("%s: %v in %s", e.Route, err, e.Request.Body)
		}
	}
	if len(seen) < len(requests) {
		t.Errorf("the recordings have only %v", seen)
	}
}

func TestOnlyAValueThatCanBeReadIsKnown(t *testing.T) {
	for data, want := range map[string]api.Or[int]{
		`{"n":3,"new":1}`: {Value: 3, Known: true},
		`{"n":0}`:         {Known: true},
		`{"n":"none"}`:    {},
		`{"n":null}`:      {},
		`{"n":[3]}`:       {},
		`{}`:              {},
	} {
		var got struct {
			N api.Or[int] `json:"n"`
		}
		if err := json.Unmarshal([]byte(data), &got); err != nil || got.N != want {
			t.Errorf("%s was read as %+v, %v", data, got.N, err)
		}
	}
}

// The server's test holds that the recorded events have every type.
func TestTheAPINamesEveryTypeOfEvent(t *testing.T) {
	parsed, err := parser.ParseFile(token.NewFileSet(), "events.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	ast.Inspect(parsed, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok && strings.HasPrefix(spec.Names[0].Name, "Event") {
			name, _ := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
			got = append(got, name+".v1")
		}
		return true
	})
	events, err := recorded.Events()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range events {
		var e api.Event
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(e.Type, "client:") {
			want = append(want, e.Type)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if want = slices.Compact(want); !slices.Equal(got, want) {
		t.Errorf("events.go names %q, and the recorded events have %q", got, want)
	}
}
