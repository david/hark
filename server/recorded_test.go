package server_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"hark/api/recorded"
	"hark/client/clienttest"
	"hark/core"
	"hark/events"
	"hark/harktest"
	"hark/harktest/servertest"
	"hark/harktest/storetest"
	"hark/migrations"
	"hark/runner/protocol"
	"hark/server"
)

var update = flag.Bool("update", false, "write the recordings of the API anew, from what the server answers")

// The names of what is in the recorded log, each followed by the last digits of its ID.
var logIDs = strings.NewReplacer(func() (pairs []string) {
	for i, name := range []string{
		"@main", "@child", "@fork", "@archived", "@busy", "@window", "@nobody",
		"@turn1", "@turn2", "@turn3",
		"@asked", "@thought", "@answered", "@noticed", "@cataloged", "@again", "@more", "@waiting", "@go",
		"@call1", "@call2", "@run1", "@run2",
	} {
		pairs = append(pairs, name, fmt.Sprintf("00000000-0000-7000-8000-%012d", 101+i))
	}
	return pairs
}()...)

// recordedHome stands for the directory of the test in what is recorded.
const recordedHome, sessionToken, serverToken = "/home/you", "the-session-token", "the-server-token"

const gif = "GIF89a, or so it says"

func of[E core.Event](data string) core.Event {
	return storetest.Must(core.Decode[E]([]byte(logIDs.Replace(data))))
}

// writeLog makes the database that each recorded request finds. Its sessions have nothing left to do, but for @busy,
// whose turn runs in the process of a runner.
func writeLog(t *testing.T, path string) {
	db, err := migrations.Open(t.Context(), servertest.Config(t.TempDir(), nil, nil).Log, path, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := core.NewEventStore(db, harktest.Clock())
	record := func(actor, client string, images []core.Image, recorded ...core.Event) {
		t.Helper()
		by := core.NoClient()
		if client != "" {
			by = storetest.Must(core.ParseClientLabel(client))
		}
		// One at a time, as each is recorded a second after the one before it.
		for _, event := range recorded {
			err := core.ExecuteWithImages(t.Context(), store, storetest.Must(core.ParseActor(logIDs.Replace(actor))), by, images, func() ([]core.Event, error) { return []core.Event{event}, nil })
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	image := events.ImageIDOf([]byte(gif)).String()
	hash := strings.Repeat("0a", 32)
	ended := func(session, turn, reason, errors string, contextTokens int) core.Event {
		return of[events.TurnEnded](fmt.Sprintf(`{"sessionId":%q,"turnId":%q,"reason":%q,"errors":%s,"stopReason":"end_turn","usage":{"inputTokens":120,"outputTokens":80,"cacheReadTokens":3000,"cacheCreationTokens":900},"contextTokens":%d,"runtimeCostUsd":0.5,"costUsd":0.25,"durationMs":4200,"runtimeApiDurationMs":3100,"apiDurationMs":1500,"prompt":"received"}`, session, turn, reason, errors, contextTokens))
	}

	record("user", "hark-tui", nil,
		of[events.SessionCreated](`{"sessionId":"@main","runtime":"claude-code","model":"opus","effort":"high","cwd":"/home/you/project","systemPrompt":"Use hark.","spawnedBy":"none","forkedFrom":"none"}`),
		of[events.SessionTitled](`{"sessionId":"@main","title":"Fix the login"}`),
	)
	record("system", "", nil,
		of[events.ContextLoaded](`{"sessionId":"@main","files":[{"path":"/home/you/AGENTS.md","sha256":"`+hash+`"}],"skills":[{"name":"deploy","description":"How to deploy","path":"/home/you/project/.agents/skills/deploy/SKILL.md","sha256":"`+hash+`"}]}`),
	)
	record("user", "hark-tui", []core.Image{{ID: image, MediaType: "image/gif", Data: []byte(gif)}},
		of[events.MessageReceived](`{"sessionId":"@main","messageId":"@asked","from":"user","text":"Look at [image 1] and [image 2]","images":[{"number":1,"id":"`+image+`","mediaType":"image/gif","size":21,"dimensions":{"width":640,"height":480}},{"number":2,"id":"`+image+`","mediaType":"image/gif","size":21,"dimensions":"unknown"}]}`),
	)
	record("system", "", nil,
		of[events.TurnStarted](`{"sessionId":"@main","turnId":"@turn1","messageIds":["@asked"]}`),
		of[events.RuntimeSessionBound](`{"sessionId":"@main","turnId":"@turn1","runtimeSessionId":"runtime-session-1","start":"new","copyOf":"none"}`),
		of[events.AssistantThinkingAppended](`{"sessionId":"@main","turnId":"@turn1","messageId":"@thought","text":"Which skill is it?"}`),
		of[events.ToolCallRequested](`{"sessionId":"@main","turnId":"@turn1","toolCallId":"@call1","command":"hark skill add deploy; exit 2","description":"Load the skill","env":{"STAGE":"test"},"stdin":"yes\n"}`),
	)
	record("session:@main", "", nil,
		of[events.SkillAdded](`{"sessionId":"@main","turnId":"@turn1","toolCallId":"@call1","skill":"deploy","path":"/home/you/project/.agents/skills/deploy/SKILL.md"}`),
		of[events.SessionCreated](`{"sessionId":"@child","runtime":"scripted","model":"scripted","effort":"default","cwd":"/home/you/project","systemPrompt":"Use hark.","spawnedBy":"@main","forkedFrom":"none"}`),
		of[events.ScriptAttached](`{"sessionId":"@child","script":"reply done\n"}`),
		of[events.Subscribed](`{"sessionId":"@child","subscriber":"@main","events":["turn-ended","session-killed"]}`),
		of[events.Unsubscribed](`{"sessionId":"@child","subscriber":"@main"}`),
	)
	record("system", "", nil,
		of[events.ToolCallCompleted](`{"sessionId":"@main","turnId":"@turn1","toolCallId":"@call1","exitCode":2,"stdout":"File …\n","stderr":"no\n"}`),
		of[events.AssistantTextAppended](`{"sessionId":"@main","turnId":"@turn1","messageId":"@answered","text":"It is <fixed> & done."}`),
		of[events.AssistantMessageCompleted](`{"sessionId":"@main","turnId":"@turn1","messageId":"@answered","runtimeMessageId":"msg_1","model":"opus","usage":{"inputTokens":120,"outputTokens":80,"cacheReadTokens":3000,"cacheCreationTokens":900},"stopReason":"end_turn"}`),
		of[events.ContextWindowReported](`{"sessionId":"@main","turnId":"@turn1","model":"opus","contextWindow":200000}`),
	)
	record("user", "", nil,
		of[events.RunRequested](`{"sessionId":"@main","runId":"@run1","after":"turn-ended","holdNextTurn":true,"command":["make","test"],"cwd":"/home/you/project"}`),
		of[events.RunRequested](`{"sessionId":"@main","runId":"@run2","after":"turn-ended","holdNextTurn":false,"command":["sleep","60"],"cwd":"/home/you"}`),
	)
	record("system", "", nil,
		ended("@main", "@turn1", "completed", "[]", 5000),
		of[events.RunStarted](`{"sessionId":"@main","runId":"@run1"}`),
		of[events.RunEnded](`{"sessionId":"@main","runId":"@run1","exitCode":3,"error":"none","stdout":"1 test\n","stderr":"1 failed\n"}`),
		of[events.RunStarted](`{"sessionId":"@main","runId":"@run2"}`),
		of[events.RunEnded](`{"sessionId":"@main","runId":"@run2","exitCode":"none","error":"the server stopped","stdout":"","stderr":""}`),
		of[events.MessageReceived](`{"sessionId":"@main","messageId":"@noticed","from":"system","text":"/home/you/AGENTS.md changed","images":[]}`),
		of[events.FileChangeSent](`{"sessionId":"@main","messageId":"@noticed","path":"/home/you/AGENTS.md","content":"text"}`),
		of[events.MessageReceived](`{"sessionId":"@main","messageId":"@cataloged","from":"system","text":"The skills changed","images":[]}`),
		of[events.CatalogChangeSent](`{"sessionId":"@main","messageId":"@cataloged","added":["release"],"changed":["deploy"],"removed":["build"]}`),
		of[events.MessageReceived](`{"sessionId":"@main","messageId":"@again","from":"schedule:nightly:check-passed","text":"Go on","images":[]}`),
		of[events.TurnStarted](`{"sessionId":"@main","turnId":"@turn2","messageIds":["@noticed","@cataloged","@again"]}`),
		ended("@main", "@turn2", "error", `["the model is overloaded"]`, 9000),
	)
	record("user", "my-policy", nil,
		storetest.Must(events.ClientEvent{Name: storetest.Must(events.ParseClientEventName("client:recap")), SessionID: storetest.Must(events.ParseSessionID(logIDs.Replace("@main"))), Payload: storetest.Must(events.ParseClientPayload([]byte(`{"lines":2}`)))}, error(nil)),
	)
	forkedAt := storetest.Saved(t, store)
	record("user", "", nil,
		of[events.SessionCreated](`{"sessionId":"@fork","runtime":"claude-code","model":"opus","effort":"high","cwd":"/home/you/project","systemPrompt":"Use hark.","spawnedBy":"none","forkedFrom":{"sessionId":"@main","position":`+strconv.Itoa(len(forkedAt))+`}}`),
		of[events.MessageReceived](`{"sessionId":"@fork","messageId":"@waiting","from":"user","text":"Never read","images":[]}`),
		of[events.SessionKilled](`{"sessionId":"@fork"}`),
		of[events.SessionCreated](`{"sessionId":"@archived","runtime":"claude-code","model":"opus","effort":"low","cwd":"/home/you","systemPrompt":"Use hark.","spawnedBy":"none","forkedFrom":"none"}`),
		of[events.ContextReplaced](`{"sessionId":"@archived","upTo":12,"content":{"text":"A summary"},"usage":"unknown","costUsd":"unknown"}`),
		of[events.ContextReplaced](`{"sessionId":"@archived","upTo":12,"content":{"runtimeSessionId":"runtime-session-2"},"usage":{"inputTokens":10,"outputTokens":20,"cacheReadTokens":30,"cacheCreationTokens":40},"costUsd":0.125}`),
		of[events.SessionArchived](`{"sessionId":"@archived"}`),
		of[events.SessionUnarchived](`{"sessionId":"@archived"}`),
		of[events.SessionArchived](`{"sessionId":"@archived"}`),
		of[events.SessionCreated](`{"sessionId":"@busy","runtime":"scripted","model":"scripted","effort":"default","cwd":"/home/you","systemPrompt":"Use hark.","spawnedBy":"none","forkedFrom":"none"}`),
		of[events.ScriptAttached](`{"sessionId":"@busy","script":"reply done\n"}`),
		of[events.MessageReceived](`{"sessionId":"@busy","messageId":"@more","from":"user","text":"Work","images":[]}`),
	)
	record("system", "", nil, of[events.TurnStarted](`{"sessionId":"@busy","turnId":"@turn3","messageIds":["@more"]}`))
	record("session:@busy", "", nil, of[events.Subscribed](`{"sessionId":"@main","subscriber":"@busy","events":["turn-ended"]}`))

	process, turn, busy := asleep(t), logIDs.Replace("@turn3"), logIDs.Replace("@busy")
	secret, token := sha256.Sum256([]byte(runnerSecret)), sha256.Sum256([]byte(sessionToken))
	err = store.Do(t.Context(), func(ctx context.Context, q *core.Queries) error {
		if err := q.InsertRunner(ctx, core.InsertRunnerParams{ID: runnerID, SessionID: busy, SecretSum: secret[:], Boot: process.Boot, Pid: int64(process.PID), Started: process.Started, Leader: int64(process.Session)}); err != nil {
			return err
		}
		if err := q.InsertOpenTurn(ctx, turn); err != nil {
			return err
		}
		if err := q.SetOpenTurnRunner(ctx, core.SetOpenTurnRunnerParams{TurnID: turn, RunnerID: runnerID}); err != nil {
			return err
		}
		return q.InsertSessionToken(ctx, core.InsertSessionTokenParams{Sum: token[:], SessionID: busy})
	})
	if err != nil {
		t.Fatal(err)
	}
}

// recordedServer is a server of its own for one exchange, on a copy of the log, so that no exchange changes another.
type recordedServer struct {
	*testServer
	home string
	tcp  string
}

func startRecorded(t *testing.T, log string) *recordedServer {
	t.Helper()
	dir := t.TempDir()
	s := &recordedServer{home: filepath.Join(dir, "home")}
	for name, text := range map[string]string{
		"AGENTS.md":                              "Be brief.\n",
		"blank.md":                               "\n",
		"project/AGENTS.md":                      "Run the tests.\n",
		"project/.agents/skills/deploy/SKILL.md": "---\nname: deploy\ndescription: How to deploy\n---\nPush the button.\n",
		"project/.agents/skills/undescribed/SKILL.md": "Nothing says what this is for.\n",
	} {
		path := filepath.Join(s.home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "hark.db")
	if err := os.WriteFile(db, data, 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.tcp = "http://" + listener.Addr().String()
	// A runner that a server leaves to the next one says that no server came.
	quiet, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { quiet.Close() })
	// It only restarts at the end, which leaves @busy to the next one.
	s.testServer = startServerUntil(t, server.ErrRestart, func(cfg *server.Config) {
		cfg.Home, cfg.ContextCeiling, cfg.DB, cfg.Listener, cfg.ServerToken = s.home, s.home, db, listener, serverToken
		cfg.Now = func() time.Time { return harktest.Start }
		cfg.RunnerLog = quiet
	})
	return s
}

// recordedRequest is a request of the recording. The server gets it on TCP when it names no token of a session and tcp
// is set, and before is what has to happen first.
type recordedRequest struct {
	method, path, body string
	headers            []string
	tcp                bool
	before             func(*testing.T, *recordedServer)
}

func recordedRequests() []recordedRequest {
	asSession := []string{"Hark-Session-Token", sessionToken}
	return []recordedRequest{
		{method: "POST", path: "/sessions", body: `{"title":"New","runtime":"scripted","script":"reply ok\n","cwd":"/home/you/project","noParent":true}`},
		{method: "GET", path: "/sessions?archived=all&children=true"},
		{method: "GET", path: "/sessions?archived=only&cwd=/nowhere"},
		{method: "GET", path: "/sessions/@main"},
		{method: "GET", path: "/sessions/@child"},
		{method: "GET", path: "/sessions/@fork"},
		{method: "GET", path: "/sessions/@archived"},
		{method: "GET", path: "/sessions/@busy"},
		{method: "GET", path: "/sessions/@fork/events?type=session-created,session-killed&history=1"},
		{method: "GET", path: "/sessions/@archived/events?type=session-unarchived&follow=1"},
		{method: "GET", path: "/events?type=session-killed", before: dropEvents},
		{method: "GET", path: "/events?since=1&type=session-titled"},
		{method: "POST", path: "/sessions/@main/events", body: `{"type":"client:recap","payload":{"lines":3}}`},
		{method: "POST", path: "/sessions/@main/events", body: `{"type":"client:note","payload":{"open":"a.go"},"window":"@window"}`, before: func(t *testing.T, s *recordedServer) {
			s.showing(t, logIDs.Replace("@main"), logIDs.Replace("@window"))
		}},
		{method: "POST", path: "/sessions/@child/messages", body: `{"text":"Look at [image 1]","images":[{"number":1,"data":"R0lGODlh"}]}`},
		{method: "GET", path: "/sessions/@main/messages"},
		{method: "GET", path: "/sessions/@fork/messages"},
		{method: "GET", path: "/sessions/@main/messages?last=1"},
		{method: "POST", path: "/sessions/@main/kill"},
		{method: "POST", path: "/sessions/@child/archive"},
		{method: "POST", path: "/sessions/@archived/unarchive"},
		{method: "GET", path: "/sessions/@main/history"},
		{method: "POST", path: "/sessions/@main/context", body: `{"upTo":31,"text":"A summary","usage":{"inputTokens":1,"outputTokens":2,"cacheReadTokens":3,"cacheCreationTokens":4},"costUsd":0.5}`},
		{method: "POST", path: "/sessions/@main/fork", body: `{"title":"Try plan B"}`},
		{method: "POST", path: "/sessions/@main/runs", body: `{"after":"turn-ended","holdNextTurn":false,"command":["true"],"cwd":"/home/you/project"}`},
		{method: "POST", path: "/sessions/@main/title", body: `{"title":"Fix the login page"}`},
		{method: "POST", path: "/sessions/@main/interrupt"},
		{method: "POST", path: "/sessions/@busy/interrupt", before: connectRunner},
		{method: "POST", path: "/sessions/@child/subscribe", body: `{"events":["turn-ended:error","session-killed"]}`, headers: asSession},
		{method: "POST", path: "/sessions/@main/unsubscribe", headers: asSession},
		{method: "GET", path: "/images/" + events.ImageIDOf([]byte(gif)).String()},
		{method: "GET", path: "/sessions/@main/next-image"},
		{method: "GET", path: "/context?cwd=/home/you/project&effort=high"},
		{method: "POST", path: "/context/files", body: `{"path":"/home/you/AGENTS.md"}`},
		{method: "POST", path: "/skills/deploy/add", body: `{"cwd":"/home/you/project"}`},
		{method: "GET", path: "/version"},

		{method: "GET", path: "/events?type=session-created,no-such-event"},
		{method: "GET", path: "/version", headers: []string{"Hark-Session-Token", "of-no-session"}},
		{method: "GET", path: "/version", tcp: true},
		{method: "POST", path: "/sessions/@main/messages", body: `{"text":"hello"}`, headers: append([]string{"Hark-Schedule", "nightly:check-passed"}, asSession...)},
		{method: "GET", path: "/sessions/@nobody"},
		{method: "POST", path: "/sessions/@fork/messages", body: `{"text":"hello"}`},
		{method: "POST", path: "/context/files", body: `{"path":"/home/you/blank.md"}`},
		{method: "GET", path: "/no-such-route"},
	}
}

func dropEvents(t *testing.T, s *recordedServer) {
	db, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.home), "hark.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("drop table events"); err != nil {
		t.Fatal(err)
	}
}

// connectRunner returns once the server knows that the turn goes on.
func connectRunner(t *testing.T, s *recordedServer) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://hark"+protocol.PathFor(protocol.OrdersPath, runnerID)+"?"+protocol.TurnParameter+"="+logIDs.Replace("@turn3"), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+runnerSecret)
	resp, err := s.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the runner's orders: %s", resp.Status)
	}
}

// do returns the exchange as it is recorded.
func (s *recordedServer) do(t *testing.T, r recordedRequest) recorded.Exchange {
	t.Helper()
	real := strings.NewReplacer(recordedHome, s.home)
	base := "http://hark"
	client := s.http
	if r.tcp {
		base, client = s.tcp, &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	}
	ctx, cancel := context.WithTimeout(t.Context(), clienttest.WaitTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.method, base+real.Replace(logIDs.Replace(r.path)), strings.NewReader(real.Replace(logIDs.Replace(r.body))))
	if err != nil {
		t.Fatal(err)
	}
	for pair := range slices.Chunk(r.headers, 2) {
		req.Header.Set(pair[0], pair[1])
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body string
	if strings.Contains(r.path, "follow=1") {
		body = untilCaughtUp(t, resp.Body)
	} else {
		body = readAll(t, resp.Body)
	}
	body = strings.ReplaceAll(body, s.home, recordedHome)
	got := recorded.Exchange{
		Request:     recorded.Request{Method: r.method, Path: logIDs.Replace(r.path)},
		Status:      resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
	}
	if r.body != "" {
		got.Request.Body = jsontext.Value(logIDs.Replace(r.body))
	}
	for name := range req.Header {
		if got.Request.Headers == nil {
			got.Request.Headers = map[string]string{}
		}
		got.Request.Headers[name] = req.Header.Get(name)
	}
	if got.ContentType != "application/json" {
		got.Text = body
		return got
	}
	line, ended := strings.CutSuffix(body, "\n")
	if got.Answer = jsontext.Value(line); !ended || !got.Answer.IsValid() {
		t.Errorf("%s %s: the answer is no line of JSON: %q", r.method, r.path, body)
	}
	return got
}

func readAll(t *testing.T, r io.Reader) string {
	t.Helper()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func untilCaughtUp(t *testing.T, r io.Reader) string {
	t.Helper()
	const caughtUp = ": caught up\n\n"
	var body strings.Builder
	for in := bufio.NewReader(r); !strings.HasSuffix(body.String(), caughtUp); {
		line, err := in.ReadString('\n')
		if err != nil {
			t.Fatalf("%v, after %q", err, body.String())
		}
		body.WriteString(line)
	}
	return body.String()
}

func TestTheServerAnswersAsRecorded(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log.db")
	writeLog(t, log)
	routes := apiRoutes(t)
	mux := http.NewServeMux()
	for _, route := range routes {
		mux.HandleFunc(route, func(http.ResponseWriter, *http.Request) {})
	}
	requests := recordedRequests()
	got := make([]recorded.Exchange, len(requests))
	t.Run("exchanges", func(t *testing.T) {
		for i, r := range requests {
			t.Run(r.method+" "+r.path, func(t *testing.T) {
				t.Parallel()
				s := startRecorded(t, log)
				if r.before != nil {
					r.before(t, s)
				}
				got[i] = s.do(t, r)
				_, got[i].Route = mux.Handler(httptest.NewRequest(r.method, got[i].Request.Path, nil))
			})
		}
	})
	if t.Failed() {
		return
	}
	recorded.Check(t, "../api/recorded", recorded.AnswersFile, *update, got)
	for _, route := range routes {
		if !slices.ContainsFunc(got, func(e recorded.Exchange) bool { return e.Route == route && e.Status < 300 }) {
			t.Errorf("the route %s has no recording: add a request to recordedRequests", route)
		}
	}
}

var routePattern = regexp.MustCompile(`^(GET|HEAD|POST|PUT|PATCH|DELETE) /`)

// apiRoutes reads the routes from the server's source, as a mux doesn't tell them. Those of the runners are part of
// another protocol, which names them.
func apiRoutes(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			if literal, ok := n.(*ast.BasicLit); ok && literal.Kind == token.STRING {
				if text, _ := strconv.Unquote(literal.Value); routePattern.MatchString(text) {
					routes = append(routes, text)
				}
			}
			return true
		})
	}
	if len(routes) < 25 {
		t.Errorf("only %d routes were found: %q", len(routes), routes)
	}
	return routes
}

// The log, and the events that aren't stored, each as a stream sends it.
func TestTheServerSendsEventsAsRecorded(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log.db")
	writeLog(t, log)
	s := startRecorded(t, log)
	connectRunner(t, s)
	got := frames(t, strings.ReplaceAll(readAll(t, s.open(t, "/events")), s.home, recordedHome))
	stored := len(got)

	s.runnerSays(t, `{"type":"rate-limits","turnId":"","event":{"type":"rate-limit","rateLimits":[{"name":"five_hour","utilization":0.25,"resetsAt":1767243600},{"name":"seven_day"}],"usage":{"inputTokens":0,"outputTokens":0,"cacheReadTokens":0,"cacheCreationTokens":0}}}`)
	window := s.open(t, "/sessions/@main/events?follow=1&since="+strconv.Itoa(stored), "Hark-Window", logIDs.Replace("@window"))
	untilCaughtUp(t, window)
	s.expectDelivery(t, logIDs.Replace("@main"), logIDs.Replace("@window"))
	for _, stream := range []io.Reader{window, s.open(t, "/events?type=rate-limit-observed&follow=1")} {
		var frame strings.Builder
		for in := bufio.NewReader(stream); !strings.HasSuffix(frame.String(), "\n\n") || strings.HasPrefix(frame.String(), ":"); {
			if strings.HasSuffix(frame.String(), "\n\n") {
				frame.Reset()
			}
			line, err := in.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			frame.WriteString(line)
		}
		got = append(got, frames(t, frame.String())...)
	}

	recorded.Check(t, "../api/recorded", recorded.EventsFile, *update, got)
	for _, eventType := range events.Registry {
		if !slices.ContainsFunc(got, func(e jsontext.Value) bool { return strings.Contains(string(e), `"type":"`+eventType+`"`) }) {
			t.Errorf("the event type %s has no recording: add an event to writeLog", eventType)
		}
	}
}

func TestTheAPINamesEveryTypeOfEvent(t *testing.T) {
	parsed, err := parser.ParseFile(token.NewFileSet(), "../api/events.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	ast.Inspect(parsed, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok && strings.HasPrefix(spec.Names[0].Name, "Event") {
			name, _ := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
			got = append(got, name+".v1")
		}
		return true
	})
	want := slices.Clone(events.Registry)
	slices.Sort(want)
	if slices.Sort(got); !slices.Equal(got, want) {
		t.Errorf("api/events.go names %q, and the server has %q", got, want)
	}
}

func (s *recordedServer) open(t *testing.T, path string, headers ...string) io.Reader {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://hark"+logIDs.Replace(path), nil)
	if err != nil {
		t.Fatal(err)
	}
	for pair := range slices.Chunk(headers, 2) {
		req.Header.Set(pair[0], pair[1])
	}
	resp, err := s.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp.Body
}

func (s *recordedServer) runnerSays(t *testing.T, record string) {
	t.Helper()
	if status, got := s.request(t, http.MethodPost, protocol.PathFor(protocol.RecordsPath, runnerID), record, "Authorization", "Bearer "+runnerSecret); status != http.StatusOK || got != "{}" {
		t.Fatalf("the record got %d %s", status, got)
	}
}

// frames returns the data of each frame, once it is as its other lines say: a stored event's id is its position, and one
// that isn't stored has none.
func frames(t *testing.T, stream string) []jsontext.Value {
	t.Helper()
	var all []jsontext.Value
	for frame := range strings.SplitSeq(strings.TrimSuffix(stream, "\n\n"), "\n\n") {
		_, data, _ := strings.Cut(frame, "\ndata: ")
		var e struct {
			Position int64  `json:"position"`
			Type     string `json:"type"`
		}
		if err := json.Unmarshal([]byte(data), &e); err != nil {
			t.Fatalf("%v in %q", err, frame)
		}
		want := "event: " + e.Type + "\ndata: " + data
		if e.Position > 0 {
			want = fmt.Sprintf("id: %d\n%s", e.Position, want)
		}
		if frame != want {
			t.Errorf("got the frame\n%s\nwant\n%s", frame, want)
		}
		all = append(all, jsontext.Value(data))
	}
	return all
}

// A mistake in a request is told rather than ignored, so a client may send something new only once the server knows it.
func TestAnUnknownFieldInARequestIsRefused(t *testing.T) {
	exchanges, err := recorded.Answers()
	if err != nil {
		t.Fatal(err)
	}
	srv := startServer(t)
	tried := 0
	for _, e := range exchanges {
		if e.Request.Body == nil {
			continue
		}
		tried++
		body := `{"noSuchField":1,` + strings.TrimPrefix(string(e.Request.Body), "{")
		if status, got := srv.request(t, e.Request.Method, e.Request.Path, body); status != http.StatusBadRequest || !strings.Contains(got, "noSuchField") {
			t.Errorf("%s: got %d %s", e.Route, status, got)
		}
	}
	if tried < 10 {
		t.Errorf("only %d requests have a body", tried)
	}
}
