package claudecode

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"hark/runtimes"
)

const (
	minimumVersion = "2.1.248"
	// noTimeout is the largest tool timeout claude takes: bash calls run as long as their command does.
	noTimeout = 2147483647
)

type session struct {
	rt    *Runtime
	spec  runtimes.SessionSpec
	tools runtimes.Tools

	mu       sync.Mutex
	proc     *proc
	turn     *turn
	claudeID string
	closed   bool
	started  bool
	calls    inflight
	// opening is how the running claude was started, until a turn's prompt reached it: only then is it reported as bound,
	// so a turn stopped earlier loses neither the binding nor the text that goes before the prompt.
	opening *start
	// rawTurn is the turn raw lines belong to: set when a turn starts, cleared by its result.
	rawTurn string
	running bool
	idle    *time.Timer
	// starting covers a turn's startup, before its prompt reached claude; an interrupt then waits in pending.
	starting, pending bool
}

type turn struct {
	id      string
	inbox   *inbox
	timer   *time.Timer
	timeout bool
	done    chan struct{}
}

// start is how a claude starts. forkOf is the session that sessionID is made a copy of: --resume ID --fork-session
// --session-id NEW copies ID as NEW and leaves ID as it was, and with the same other flags, system prompt and tool the
// copy reads the original's cache (seen with 2.1.354). bind is the start to report the session as bound with, empty when
// it already is. Its first prompt begins with note, then with told, which tells of the earlier turns.
type start struct {
	sessionID        string
	resume           bool
	forkOf           string
	bind, note, told string
}

// errRefused is claude exiting before it answered initialize, as it does when it can't resume a session.
var errRefused = errors.New("claude exited before it started")

func (s *session) Turn(ctx context.Context, in runtimes.TurnInput) (<-chan runtimes.Event, error) {
	s.mu.Lock()
	closed := s.closed || s.started && (s.proc == nil || s.proc.exited())
	if !closed {
		s.starting, s.pending = true, false
	}
	s.mu.Unlock()
	if closed {
		return nil, runtimes.ErrClosed
	}
	events := make(chan runtimes.Event)
	go func() {
		defer close(events)
		s.run(ctx, in, events)
	}()
	return events, nil
}

func (s *session) run(ctx context.Context, in runtimes.TurnInput, events chan<- runtimes.Event) {
	send := func(e runtimes.Event) bool {
		select {
		case events <- e:
			return true
		case <-ctx.Done():
			return false
		}
	}
	fail := func(message string) {
		send(runtimes.Event{Type: runtimes.TurnResult, StopReason: "none", Errors: []string{message}})
	}
	s.mu.Lock()
	s.rawTurn = in.TurnID
	s.running = true
	if s.idle != nil {
		s.idle.Stop()
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.rawTurn == in.TurnID {
			s.rawTurn = ""
		}
		s.running = false
		s.starting, s.pending = false, false
		if s.proc != nil && !s.closed {
			s.idle = time.AfterFunc(s.rt.cfg.IdleTimeout, s.stopIdle)
		}
	}()
	p, err := s.ensureProc(ctx)
	if err != nil {
		if ctx.Err() == nil {
			fail(err.Error())
		}
		return
	}
	t := &turn{id: in.TurnID, inbox: newInbox(), done: make(chan struct{})}
	s.mu.Lock()
	s.turn = t
	pending := s.pending
	opening := s.opening
	s.mu.Unlock()
	defer s.endTurn(t)
	if pending {
		send(runtimes.Event{Type: runtimes.TurnResult, StopReason: "none"})
		return
	}
	var before []string
	var named []runtimes.InputImage
	if opening != nil {
		before = []string{opening.note, opening.told}
	}
	if opening != nil && opening.told != "" {
		// It tells of the turns before the one this session was opened for, but only names their images. One lost since
		// then isn't in it.
		in.Missed = slices.DeleteFunc(slices.Clone(in.Missed), func(t runtimes.MissedTurn) bool {
			if t.Number >= s.spec.Resume.Before {
				return false
			}
			for _, m := range t.Messages {
				named = append(named, m.Images...)
			}
			return true
		})
	}
	if err := p.write(newUserLine(in, before, named...)); err != nil {
		fail("writing to claude failed: " + err.Error())
		return
	}
	s.mu.Lock()
	s.starting, pending = false, s.pending
	s.opening = nil
	s.mu.Unlock()
	if opening != nil && opening.bind != "" && !send(runtimes.Event{Type: runtimes.SessionBound, RuntimeSessionID: opening.sessionID, Start: opening.bind, CopyOf: opening.forkOf}) {
		s.abandon(p)
		return
	}
	if pending {
		interrupt, cancel := context.WithTimeout(ctx, 5*time.Second)
		s.Interrupt(interrupt)
		cancel()
	}
	tr := newTranslator(s.spec.Model)
	var result *runtimes.Event
	handle := func() bool {
		for _, l := range t.inbox.take() {
			if l.barrier != nil {
				close(l.barrier)
				continue
			}
			var translated []runtimes.Event
			if l.Type == "result" {
				translated = tr.result(l.raw)
			} else {
				translated = tr.translate(l)
			}
			for _, e := range translated {
				if e.Type == runtimes.TurnResult {
					result = &e
					continue
				}
				if !send(e) {
					return false
				}
			}
			if result != nil {
				return true
			}
		}
		return true
	}
	for result == nil {
		select {
		case <-t.inbox.signal:
			if !handle() {
				s.abandon(p)
				s.waitCalls(true)
				return
			}
		case <-p.done:
			if !handle() {
				s.dropProc(p)
				s.waitCalls(true)
				return
			}
			if result == nil {
				message := p.failure("claude exited")
				if s.timedOut(t) {
					message = fmt.Sprintf("claude did not stop within %s of the interrupt, so hark killed it", s.rt.cfg.InterruptGrace)
				}
				result = &runtimes.Event{Type: runtimes.TurnResult, StopReason: "none", Errors: []string{message}}
			}
			s.dropProc(p)
			s.waitCalls(true)
		case <-ctx.Done():
			s.abandon(p)
			s.waitCalls(true)
			return
		}
	}
	s.waitCalls(false)
	send(*result)
}

func (s *session) endTurn(t *turn) {
	close(t.done)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turn == t {
		s.turn = nil
	}
	if t.timer != nil {
		t.timer.Stop()
	}
}

func (s *session) timedOut(t *turn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return t.timeout
}

// received stores a line claude wrote and routes it to the open turn; a result closes the turn for every line after it.
func (s *session) received(p *proc, l line) {
	if l.Type == "keep_alive" {
		return
	}
	s.mu.Lock()
	rawTurn := s.rawTurn
	t := s.turn
	if s.proc != p {
		t = nil
	}
	if l.Type == "result" && t != nil {
		s.rawTurn = ""
		s.turn = nil
	}
	s.mu.Unlock()
	if !isDelta(l) {
		s.record(rawTurn, "in", l.raw)
	}
	switch l.Type {
	case "control_request", "control_response", "control_cancel_request":
		return
	}
	if t != nil {
		t.inbox.push(l)
	}
}

// barrier marks where a control request came in the turn's lines, so a bash call is recorded after everything claude
// wrote before it, such as the thinking that led to it. It returns nil outside a turn.
func (s *session) barrier(p *proc) *turn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc != p {
		return nil
	}
	return s.turn
}

func (s *session) sent(data []byte) {
	s.mu.Lock()
	rawTurn := s.rawTurn
	s.mu.Unlock()
	s.record(rawTurn, "out", data)
}

func (s *session) record(turnID, direction string, data []byte) {
	if raw := s.rt.cfg.Raw; raw != nil {
		raw.Record(s.spec.SessionID, turnID, direction, bytes.Clone(data))
	}
}

// isDelta is a streamed token delta, whose text the events already hold; its tool input and signature are in the
// complete assistant frame.
func isDelta(l line) bool {
	return l.Type == "stream_event" && bytes.Contains(l.raw, []byte(`"type":"content_block_delta"`))
}

func controlError(id, message string) map[string]any {
	return map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": id, "error": message}}
}

// ensureProc returns the running claude, or starts one. The session to resume, or a copy of it, is used while Claude has
// its transcript; without one, or when claude refuses it, a new Claude session starts with hark's history.
func (s *session) ensureProc(ctx context.Context) (*proc, error) {
	s.mu.Lock()
	p := s.proc
	claudeID := s.claudeID
	once := s.started
	s.mu.Unlock()
	if p != nil && !p.exited() {
		return p, nil
	}
	if once {
		// The checkpoint dates from Open, so a session never starts a second claude; the loop opens a new session.
		return nil, errors.New("claude exited before the turn reached it")
	}
	resume := s.spec.Resume
	fresh := start{sessionID: s.rt.cfg.NewID().String(), bind: "new", note: resume.Note}
	if resume.Checkpoint != "" {
		fresh.bind, fresh.told = "checkpoint", resume.Checkpoint
	}
	if claudeID == "" || !s.rt.hasTranscript(claudeID) {
		return s.startProc(ctx, fresh)
	}
	resumed := start{sessionID: claudeID, resume: true}
	if resume.Copy {
		resumed = start{sessionID: s.rt.cfg.NewID().String(), forkOf: claudeID}
	}
	if resume.Start != "" {
		resumed.bind, resumed.note, resumed.told = resume.Start, resume.Note, resume.Briefing
	}
	p, err := s.startProc(ctx, resumed)
	if errors.Is(err, errRefused) {
		s.rt.cfg.Log.Warn("claude refused to resume; starting a new Claude session from hark's history", "session", s.spec.SessionID, "err", err)
		return s.startProc(ctx, fresh)
	}
	return p, err
}

func (s *session) startProc(ctx context.Context, start start) (*proc, error) {
	p, err := s.spawn(start)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.proc = p
	s.mu.Unlock()
	if err := s.initialize(ctx, p); err != nil {
		s.dropProc(p)
		go p.stop(0)
		return nil, err
	}
	s.mu.Lock()
	s.claudeID = start.sessionID
	s.started = true
	s.opening = &start
	s.mu.Unlock()
	return p, nil
}

func (s *session) initialize(ctx context.Context, p *proc) error {
	ctx, cancel := context.WithTimeout(ctx, s.rt.cfg.StartTimeout)
	defer cancel()
	response, err := p.request(ctx, map[string]any{
		"subtype":             "initialize",
		"systemPrompt":        []string{s.spec.SystemPrompt},
		"sdkMcpServers":       []string{"hark"},
		"sdkMcpServerConfigs": map[string]any{"hark": map[string]any{"timeout": noTimeout}},
		"skills":              []string{},
	})
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		// A failed write or a dropped request usually means claude is exiting; its exit status says why.
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
		}
	}
	switch {
	case p.exited():
		return fmt.Errorf("%w: %s", errRefused, p.failure("claude exited"))
	case errors.Is(err, context.DeadlineExceeded):
		message := fmt.Sprintf("claude did not start within %s", s.rt.cfg.StartTimeout)
		if tail := p.stderr.text(); tail != "" {
			message += ": " + tail
		}
		return errors.New(message)
	case err != nil:
		return fmt.Errorf("claude refused to start: %w", err)
	}
	var reply struct {
		Version string `json:"claude_code_version"`
	}
	if err := json.Unmarshal(response, &reply); err != nil {
		return fmt.Errorf("claude's initialize response could not be read: %w", err)
	}
	return checkVersion(reply.Version)
}

func checkVersion(version string) error {
	if version == "" {
		return fmt.Errorf("Claude Code did not report its version; %s or later is required. Run claude update.", minimumVersion)
	}
	if compareVersions(version, minimumVersion) < 0 {
		return fmt.Errorf("Claude Code %s is too old; %s or later is required. Run claude update.", version, minimumVersion)
	}
	return nil
}

func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(strings.TrimFunc(as[i], func(r rune) bool { return r < '0' || r > '9' }))
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x - y
		}
	}
	return 0
}

type userLine struct {
	Type            string      `json:"type"`
	UUID            string      `json:"uuid,omitempty"`
	SessionID       string      `json:"session_id"`
	Message         userMessage `json:"message"`
	ParentToolUseID *string     `json:"parent_tool_use_id"`
	ClientComposed  bool        `json:"client_composed"`
}

type userMessage struct {
	Role    string         `json:"role"`
	Content []contentBlock `json:"content"`
}

// contentBlock is a text block or an image block of a user message.
type contentBlock struct {
	Type   string       `json:"type"`
	Text   string       `json:"text,omitzero"`
	Source *imageSource `json:"source,omitzero"`
}

type imageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      []byte `json:"data"`
}

type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// newUserLine sends a turn's messages as one Claude user message, verbatim: no @path expansion or slash commands.
// Each image follows its message's text, after a sentence naming it by its [image n] tag, so the model knows which tag
// names it. The tags are hark's, numbered per session with gaps; Claude Code adds notes of its own naming the files it
// saves the images to, numbered differently, and the sentence keeps the two from reading as one numbering.
// before are the texts that go first, empty ones left out, followed by the images they name that the model may have
// missed; turns that they don't tell of come after them.
func newUserLine(in runtimes.TurnInput, before []string, named ...runtimes.InputImage) userLine {
	var content []contentBlock
	for _, text := range before {
		if text != "" {
			content = append(content, contentBlock{Type: "text", Text: text})
		}
	}
	for _, image := range named {
		content = append(content, imageContent(image)...)
	}
	content = append(content, missedContent(in.Missed)...)
	for _, m := range in.Messages {
		text := m.Text
		if m.From != "user" {
			text = "Message from " + m.From + ":\n\n" + text
		}
		content = append(content, contentBlock{Type: "text", Text: text})
		for _, image := range m.Images {
			content = append(content, imageContent(image)...)
		}
	}
	return userLine{Type: "user", UUID: in.TurnID, Message: userMessage{Role: "user", Content: content}, ClientComposed: true}
}

func imageContent(image runtimes.InputImage) []contentBlock {
	return []contentBlock{
		{Type: "text", Text: fmt.Sprintf("The next image is [image %d].", image.Number)},
		{Type: "image", Source: &imageSource{Type: "base64", MediaType: image.MediaType, Data: image.Data}},
	}
}

const missedIntro = `These earlier messages may not have reached you. They are in the order they were
sent; the new messages follow.`

// missedContent is one tagged text with the turns the model may have missed, then their images.
func missedContent(missed []runtimes.MissedTurn) []contentBlock {
	if len(missed) == 0 {
		return nil
	}
	var text strings.Builder
	var images []contentBlock
	text.WriteString("<undelivered-messages>\n" + missedIntro + "\n")
	for _, t := range missed {
		text.WriteString("\n" + t.Note + "\n")
		for _, m := range t.Messages {
			fmt.Fprintf(&text, "[message from %s] %s\n", m.From, m.Text)
			for _, image := range m.Images {
				images = append(images, imageContent(image)...)
			}
		}
	}
	text.WriteString("</undelivered-messages>")
	return append([]contentBlock{{Type: "text", Text: text.String()}}, images...)
}

func (s *session) Interrupt(ctx context.Context) error {
	s.mu.Lock()
	if s.starting {
		s.pending = true
		s.mu.Unlock()
		return nil
	}
	t, p := s.turn, s.proc
	if t != nil && p != nil && t.timer == nil {
		t.timer = time.AfterFunc(s.rt.cfg.InterruptGrace, func() {
			s.mu.Lock()
			still := s.turn == t
			t.timeout = still
			s.mu.Unlock()
			if still {
				p.kill()
			}
		})
	}
	s.mu.Unlock()
	if t == nil || p == nil {
		return nil
	}
	_, err := p.request(ctx, map[string]any{"subtype": "interrupt"})
	return err
}

func (s *session) abandon(p *proc) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	p.request(ctx, map[string]any{"subtype": "interrupt"})
	cancel()
	s.dropProc(p)
	p.stop(0)
}

// stopIdle stops a claude that had no turn for the idle timeout. The prompt cache is Anthropic's, so this costs only
// the next process's start.
func (s *session) stopIdle() {
	s.mu.Lock()
	p := s.proc
	if s.running || p == nil {
		s.mu.Unlock()
		return
	}
	s.proc = nil
	s.mu.Unlock()
	p.stop(2 * time.Second)
}

func (s *session) dropProc(p *proc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc == p {
		s.proc = nil
	}
}

func (s *session) Close() error {
	s.mu.Lock()
	s.closed = true
	if s.idle != nil {
		s.idle.Stop()
	}
	p := s.proc
	s.proc = nil
	s.mu.Unlock()
	if p != nil {
		p.stop(2 * time.Second)
	}
	return nil
}

// inbox is an unbounded queue, so the reader never waits for the turn and control requests are always answered.
type inbox struct {
	mu     sync.Mutex
	items  []line
	signal chan struct{}
}

func newInbox() *inbox {
	return &inbox{signal: make(chan struct{}, 1)}
}

func (q *inbox) push(l line) {
	q.mu.Lock()
	q.items = append(q.items, l)
	q.mu.Unlock()
	select {
	case q.signal <- struct{}{}:
	default:
	}
}

func (q *inbox) take() []line {
	q.mu.Lock()
	defer q.mu.Unlock()
	items := q.items
	q.items = nil
	return items
}
