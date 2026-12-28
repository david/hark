// Package recorded has what a server and its clients send each other, for the tests that hold both to it. Its files are
// lines of JSON, so a client that isn't written in Go can test itself against them too:
//
//   - events.jsonl has a log with every type of event, each as the data of its frame in an event stream, and after it
//     two events that aren't stored;
//   - answers.jsonl has the answer of every route to a server with that log, and the main errors: the one in a stream is
//     that of a broken database, and the one for a missing HARK_SERVER_TOKEN that of a request on TCP;
//   - client-requests.jsonl and cli-requests.jsonl have the requests of the functions of package client, and of hark's
//     commands.
//
// Whatever changes one of these files changes the API. The tests write them anew with -update.
package recorded

import (
	"bytes"
	"embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

const (
	AnswersFile        = "answers.jsonl"
	EventsFile         = "events.jsonl"
	ClientRequestsFile = "client-requests.jsonl"
	CLIRequestsFile    = "cli-requests.jsonl"
)

//go:embed *.jsonl
var files embed.FS

// Exchange is a request and its answer: JSON, without the newline that ends it, or else Text. Route is empty when the
// server has none for the request.
type Exchange struct {
	Route       string         `json:"route"`
	Request     Request        `json:"request"`
	Status      int            `json:"status"`
	ContentType string         `json:"contentType"`
	Answer      jsontext.Value `json:"answer,omitzero"`
	Text        string         `json:"text,omitzero"`
}

// Request has the headers that Go doesn't add by itself.
type Request struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    jsontext.Value    `json:"body,omitzero"`
}

// Sent is what a function or a command sent. The members of a body are sorted, as their order means nothing.
type Sent struct {
	By       string    `json:"by"`
	Requests []Request `json:"requests"`
}

func Answers() ([]Exchange, error) { return read[Exchange](AnswersFile) }

func Events() ([]jsontext.Value, error) { return read[jsontext.Value](EventsFile) }

func read[T any](name string) ([]T, error) {
	data, err := files.ReadFile(name)
	if err != nil {
		return nil, err
	}
	var all []T
	for line := range bytes.Lines(data) {
		var value T
		if err := json.Unmarshal(line, &value, json.RejectUnknownMembers(true)); err != nil {
			return nil, fmt.Errorf("%s, line %d: %w", name, len(all)+1, err)
		}
		all = append(all, value)
	}
	return all, nil
}

// Check compares what a test got with a file, byte for byte. With update, it writes the file in dir instead.
func Check[T any](t testing.TB, dir, name string, update bool, got []T) {
	t.Helper()
	var lines [][]byte
	for _, value := range got {
		line, err := json.Marshal(value, json.Deterministic(true))
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, append(line, '\n'))
	}
	if update {
		if err := os.WriteFile(filepath.Join(dir, name), bytes.Join(lines, nil), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := files.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Collect(bytes.Lines(data))
	for i := range max(len(want), len(lines)) {
		switch {
		case i >= len(want):
			t.Errorf("%s doesn't have:\n%s", name, lines[i])
		case i >= len(lines):
			t.Errorf("%s has what is gone:\n%s", name, want[i])
		case !bytes.Equal(want[i], lines[i]):
			t.Errorf("%s, line %d is\n%sand now it would be\n%s", name, i+1, want[i], lines[i])
		}
	}
}

// Recorder is a server that keeps the requests it gets.
type Recorder struct {
	*httptest.Server
	mu   sync.Mutex
	sent []Request
}

// NewRecorder's server answers a request with the one its path has in answers, else with {}.
func NewRecorder(t testing.TB, answers map[string]string) *Recorder {
	r := &Recorder{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
		}
		sent := Request{Method: req.Method, Path: req.URL.RequestURI(), Headers: map[string]string{}}
		if len(body) > 0 {
			sent.Body = body
			if err := sent.Body.Canonicalize(); err != nil {
				t.Errorf("%s %s: %v in %s", sent.Method, sent.Path, err, body)
			}
		}
		for name := range maps.Keys(req.Header) {
			if !slices.Contains([]string{"User-Agent", "Accept-Encoding", "Content-Length"}, name) {
				sent.Headers[name] = req.Header.Get(name)
			}
		}
		r.mu.Lock()
		r.sent = append(r.sent, sent)
		r.mu.Unlock()
		answer, ok := answers[req.URL.Path]
		if !ok {
			answer = "{}"
		}
		io.WriteString(w, answer)
	}))
	t.Cleanup(r.Close)
	return r
}

// Take returns the requests since it was last called.
func (r *Recorder) Take() []Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	sent := r.sent
	r.sent = nil
	return sent
}
