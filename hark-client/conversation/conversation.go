package conversation

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

type Kind int

const (
	UserMessage Kind = iota
	AssistantText
	BashCall
	TurnEnd
	Notice
	ContextChanged
	// Forked is where a fork's own part begins. From is the session it was forked from.
	Forked
)

// Version changes with the item, so its render can be cached.
type Item struct {
	Kind      Kind
	Version   int
	MessageID string
	From      string
	Text      string
	Images    []api.ReceivedImage
	// Client is the label a message's sender gave the server, "none" when it gave none.
	Client string
	// At is when the server received a message, or when a turn ended; zero when it isn't known.
	At          time.Time
	Queued      bool
	Description string
	Done        bool
	ExitCode    int
	Unfinished  bool
	Cost        Cost
	Reason      string
	By          string
	Errors      []string
	Folded      int
	FoldedInto  *Item
	Totals      Totals
	Metrics     Metrics
	Context     *ContextChange
}

// ContextChange is what a run of messages from system told a session of its watched files and skill catalog, by
// name: skills by their name, other files by their path relative to the session's cwd or the home folder.
type ContextChange struct {
	Skills, Files, NotText  []string
	Added, Changed, Removed []string
}

// Metrics are a turn's: its time from when it began, the part of it its commands ran, counted once where they ran
// at once, and its tokens. In is the input new to the turn, written to the cache or not, leaving out what was read
// from it. A zero means unknown.
type Metrics struct {
	Elapsed, Commands time.Duration
	In, Out           int64
}

// Cost is the time from when a bash call was requested until it ended, and an estimate of the tokens it added to the
// conversation. A zero means unknown.
type Cost struct {
	Time   time.Duration
	Tokens int64
}

// Totals are of the calls folded into an item, its own included, that have ended.
type Totals struct {
	Ended int
	Cost  Cost
}

type Status string

const (
	Idle     Status = "idle"
	Running  Status = "running"
	Killed   Status = "killed"
	Archived Status = "archived"
)

// Decoding only the members it needs, by unversioned type, keeps a newer server's additions from breaking it.
type Conversation struct {
	items    []*Item
	queued   []*Item
	messages map[string]*Item
	tools    map[string]*Item
	status   Status
	waiting  bool
	last     int64
	revision int

	received  map[string]receipt
	requested map[string]request
	began     time.Time
	ran       []span

	contextUsed, contextWindow int64

	cwd, home string
	skills    map[string]string

	// beside holds the lines of what happened to the context beside the running turn: they wait for the turn's end, since the
	// turn keeps its context and a line among its replies would cut one in two.
	beside []string

	// runs has the lines of commands asked for with hark run that haven't ended, by run ID.
	runs map[string]*runLine
}

// runLine's item is nil for a compaction that hasn't started, or that started beside another one: only one line says so.
type runLine struct {
	item       *Item
	command    string
	compaction bool
	started    bool
}

// compactionRuns says whether a command that compacts the session is running.
func (c *Conversation) compactionRuns() bool {
	for _, line := range c.runs {
		if line.compaction && line.started {
			return true
		}
	}
	return false
}

// notice adds a line, or, during a turn, keeps it for the turn's end.
func (c *Conversation) notice(text string) {
	if c.status == Running {
		c.beside = append(c.beside, text)
		return
	}
	c.add(&Item{Kind: Notice, Text: text})
}

// A command that compacts the session is worded as what it is, also as it ends. That it worked is told by the replaced
// context.
func (c *Conversation) compactionStarted(line *runLine) {
	if !c.compactionRuns() {
		line.item = &Item{Kind: Notice, Text: "compacting context"}
		c.add(line.item)
	}
	line.started = true
}

func (c *Conversation) compactionEnded(run api.RunEnded) {
	switch {
	case succeeded(run):
	case hasError(run):
		c.notice("compaction failed: " + short(oneLine(run.Error)))
	case run.ExitCode.Value == 127:
		c.notice("compaction failed: " + client.CompactProgram + " isn't installed next to hark on the server's machine")
	case oneLine(run.Stderr) == "":
		c.notice("compaction failed: " + exitCode(run))
	default:
		c.notice("compaction failed: " + short(strings.TrimPrefix(oneLine(run.Stderr), "error: ")))
	}
}

func (l *runLine) show(state string) {
	l.item.Text = "command " + state + ": " + l.command
	l.item.Version++
}

type receipt struct {
	at     time.Time
	queued bool
}

// A request's size is in characters.
type request struct {
	at   time.Time
	size int
}

type span struct{ from, to time.Time }

func New() *Conversation {
	return &Conversation{messages: map[string]*Item{}, tools: map[string]*Item{}, status: Idle, received: map[string]receipt{}, requested: map[string]request{}, skills: map[string]string{}, runs: map[string]*runLine{}}
}

// ContextLeft is the percentage of the context window the last turn left free, 100 until a turn and a window are
// known. A compaction or a replaced context shows only when the next turn ends.
func (c *Conversation) ContextLeft() int {
	if c.contextUsed <= 0 || c.contextWindow <= 0 {
		return 100
	}
	used := int(math.Round(float64(c.contextUsed) * 100 / float64(c.contextWindow)))
	return 100 - min(100, used)
}

func (c *Conversation) Items() []*Item { return c.items }

func (c *Conversation) Queued() []*Item { return c.queued }

func (c *Conversation) Status() Status { return c.status }

func (c *Conversation) Last() int64 { return c.last }

func (c *Conversation) Revision() int { return c.revision }

// Apply skips events at or before the last one, which keeps a resumed stream from showing one twice.
func (c *Conversation) Apply(e client.Event) {
	if e.Position <= c.last {
		return
	}
	c.last = e.Position
	switch e.Name() {
	case api.EventMessageReceived:
		var d api.MessageReceived
		if decode(e.Data, &d) {
			var m api.Metadata
			decode(e.Metadata, &m)
			it := &Item{Kind: UserMessage, MessageID: d.MessageID, From: d.From, Text: d.Text, Images: d.Images, Client: m.Client, At: at(e), Queued: c.status == Running}
			c.received[d.MessageID] = receipt{it.At, it.Queued}
			c.messages[d.MessageID] = it
			c.waiting = c.waiting || c.status == Idle
			if it.Queued {
				c.queued = append(c.queued, it)
			} else {
				c.add(it)
			}
		}
	case api.EventTurnStarted:
		var d api.TurnStarted
		decode(e.Data, &d)
		c.began, c.ran = turnBegan(e, d.MessageIDs, c.received), nil
		for _, id := range d.MessageIDs {
			delete(c.received, id)
			if it, ok := c.messages[id]; ok && it.Queued {
				it.Queued = false
				it.Version++
				c.queued = slices.DeleteFunc(c.queued, func(q *Item) bool { return q == it })
				c.add(it)
			}
		}
		c.waiting = false
		if c.status != Killed {
			c.status = Running
		}
	case api.EventAssistantTextAppended:
		var d api.AssistantTextAppended
		if !decode(e.Data, &d) {
			return
		}
		it, ok := c.messages[d.MessageID]
		if !ok || it.Kind != AssistantText || it != c.items[len(c.items)-1] {
			it = &Item{Kind: AssistantText, MessageID: d.MessageID}
			c.messages[d.MessageID] = it
			c.add(it)
		}
		it.Text += d.Text
		it.Version++
	case api.EventToolCallRequested:
		var d api.ToolCallRequested
		if decode(e.Data, &d) {
			it := &Item{Kind: BashCall, Description: d.Description}
			c.tools[d.ToolCallID] = it
			size := characters(d.Command, d.Description, d.Stdin)
			for name, value := range d.Env {
				size += characters(name, value)
			}
			c.requested[d.ToolCallID] = request{at(e), size}
			c.items = append(c.items, it)
		}
	case api.EventToolCallCompleted:
		var d api.ToolCallCompleted
		if decode(e.Data, &d) {
			if it, ok := c.tools[d.ToolCallID]; ok {
				asked := c.requested[d.ToolCallID]
				ran := span{asked.at, at(e)}
				c.ran = append(c.ran, ran)
				delete(c.requested, d.ToolCallID)
				delete(c.tools, d.ToolCallID)
				it.Done, it.ExitCode = true, d.ExitCode
				it.Cost = Cost{ran.length(), estimate(asked.size + characters(d.Stdout, d.Stderr))}
				it.ended()
			}
		}
	case api.EventTurnEnded:
		var d api.TurnEnded
		decode(e.Data, &d)
		ended := at(e)
		for id := range c.tools {
			c.ran = append(c.ran, span{c.requested[id].at, ended})
		}
		c.abandon()
		end := &Item{Kind: TurnEnd, At: ended, Reason: d.Reason, Errors: d.Errors, By: actor(e.Metadata), Metrics: Metrics{
			In:  d.Usage.InputTokens + d.Usage.CacheCreationTokens,
			Out: d.Usage.OutputTokens,
		}}
		if !c.began.IsZero() && ended.After(c.began) {
			end.Metrics.Elapsed = ended.Sub(c.began)
			end.Metrics.Commands = union(c.ran, c.began, ended)
		}
		c.began, c.ran = time.Time{}, nil
		if d.ContextTokens > 0 {
			c.contextUsed = d.ContextTokens
		}
		if d.Reason == "completed" {
			c.add(end)
		} else {
			c.items = append(c.items, end)
		}
		for _, text := range c.beside {
			c.add(&Item{Kind: Notice, Text: text})
		}
		c.beside = nil
		for _, it := range c.queued {
			if it.Kind == Notice {
				c.add(it)
			}
		}
		c.queued = slices.DeleteFunc(c.queued, func(it *Item) bool { return it.Kind == Notice })
		if c.status == Running {
			c.status = Idle
		}
	case api.EventSessionKilled:
		c.abandon()
		c.items = append(c.items, &Item{Kind: Notice, Text: "session killed by " + actor(e.Metadata)})
		c.status = Killed
		c.waiting = false
	case api.EventSessionArchived:
		c.items = append(c.items, &Item{Kind: Notice, Text: "session archived by " + actor(e.Metadata)})
		if c.status != Killed {
			c.status = Archived
		}
		c.waiting = false
	case api.EventSessionUnarchived:
		c.items = append(c.items, &Item{Kind: Notice, Text: "session unarchived by " + actor(e.Metadata)})
		if c.status == Archived {
			c.status = Idle
		}
	case api.EventContextReplaced:
		var d api.ContextReplaced
		if decode(e.Data, &d) && d.Content.RuntimeSessionID != "" && c.compactionRuns() {
			c.notice("context compacted")
		} else {
			c.notice("context replaced")
		}
	case api.EventRunRequested:
		var d api.RunRequested
		if !decode(e.Data, &d) {
			return
		}
		if len(d.Command) > 0 && d.Command[0] == client.CompactProgram {
			c.runs[d.RunID] = &runLine{compaction: true}
			return
		}
		line := &runLine{item: &Item{Kind: Notice}, command: shortTo(oneLine(strings.Join(d.Command, " ")), 100)}
		line.show("waiting")
		c.runs[d.RunID] = line
		// Below the running turn until it ends, as a line among its replies would cut one in two.
		if c.status == Running {
			c.queued = append(c.queued, line.item)
		} else {
			c.add(line.item)
		}
	case api.EventRunStarted:
		var d api.RunStarted
		if !decode(e.Data, &d) || c.runs[d.RunID] == nil {
			return
		}
		if line := c.runs[d.RunID]; line.compaction {
			c.compactionStarted(line)
		} else {
			line.show("running")
		}
	case api.EventRunEnded:
		var d api.RunEnded
		if !decode(e.Data, &d) || c.runs[d.RunID] == nil {
			return
		}
		line := c.runs[d.RunID]
		switch {
		case line.compaction:
			c.compactionEnded(d)
		case succeeded(d):
			line.show("done")
		case hasError(d):
			line.show("failed")
			line.item.Text += ": " + short(oneLine(d.Error))
		default:
			line.show("failed")
			line.item.Text += ": " + short(oneLine(exitCode(d)+" "+d.Stderr))
		}
		delete(c.runs, d.RunID)
	case api.EventSessionCreated:
		var d api.SessionCreated
		if decode(e.Data, &d) {
			c.cwd = d.Cwd
		}
		original, forked := ForkedFrom(e)
		if !forked {
			return
		}
		c.fork(original)
	case api.EventSkillAdded:
		var d api.SkillAdded
		if decode(e.Data, &d) {
			c.skills[d.Path] = d.Skill
		}
		return
	case api.EventFileChangeSent:
		var d api.FileChangeSent
		if !decode(e.Data, &d) || !c.told(d.MessageID, func(cc *ContextChange) {
			skill, isSkill := c.skills[d.Path]
			switch {
			case d.Content == "not-text" && isSkill:
				cc.NotText = append(cc.NotText, "skill "+skill)
			case d.Content == "not-text":
				cc.NotText = append(cc.NotText, c.fileName(d.Path))
			case isSkill:
				cc.Skills = append(cc.Skills, skill)
			default:
				cc.Files = append(cc.Files, c.fileName(d.Path))
			}
		}) {
			return
		}
	case api.EventCatalogChangeSent:
		var d api.CatalogChangeSent
		if !decode(e.Data, &d) || !c.told(d.MessageID, func(cc *ContextChange) {
			cc.Added = append(cc.Added, d.Added...)
			cc.Changed = append(cc.Changed, d.Changed...)
			cc.Removed = append(cc.Removed, d.Removed...)
		}) {
			return
		}
	case api.EventContextWindowReported:
		var d api.ContextWindowReported
		if decode(e.Data, &d) && d.ContextWindow > 0 {
			c.contextWindow = d.ContextWindow
		}
		return
	default:
		return
	}
	c.revision++
}

// fork begins the fork's own part. What was unfinished in the original stays there, so it doesn't make the fork look busy.
func (c *Conversation) fork(original string) {
	c.abandon()
	for _, line := range c.runs {
		c.items = slices.DeleteFunc(c.items, func(it *Item) bool { return it == line.item })
	}
	clear(c.runs)
	c.status, c.waiting, c.queued, c.beside = Idle, false, nil, nil
	c.began, c.ran = time.Time{}, nil
	c.add(&Item{Kind: Forked, From: "session:" + original, Text: "forked here from session " + original})
}

func succeeded(run api.RunEnded) bool { return run.ExitCode.Known && run.ExitCode.Value == 0 }

func hasError(run api.RunEnded) bool { return run.Error != "" && run.Error != "none" }

func exitCode(run api.RunEnded) string {
	if !run.ExitCode.Known {
		return "exit code unknown"
	}
	return "exit code " + strconv.Itoa(run.ExitCode.Value)
}

// ForkedFrom is the session that a session-created event's session was forked from, when it is a fork.
func ForkedFrom(e client.Event) (string, bool) {
	var d api.SessionCreated
	if e.Name() != api.EventSessionCreated || !decode(e.Data, &d) {
		return "", false
	}
	original := d.ForkedFrom.Value.SessionID
	return original, original != ""
}

// A crash's error holds its stderr, which can be very long.
func short(reason string) string {
	return shortTo(reason, 300)
}

func shortTo(text string, most int) string {
	if r := []rune(text); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return text
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// A run of calls folds into one line once something other than a call follows it, except where it stopped: a turn's
// end that isn't completed, or the session killed, keeps the run's calls on their own lines.
func (c *Conversation) add(it *Item) {
	n := 0
	for i := len(c.items) - 1; i >= 0 && c.items[i].Kind == BashCall; i-- {
		n++
	}
	if n >= 2 {
		run := c.items[len(c.items)-n:]
		run[0].Folded = n
		run[0].Version++
		for _, call := range run[1:] {
			call.FoldedInto = run[0]
		}
		for _, call := range run {
			if call.Done {
				run[0].Totals.add(call)
			}
		}
	}
	c.items = append(c.items, it)
}

func (t *Totals) add(call *Item) {
	t.Ended++
	t.Cost.Time += call.Cost.Time
	t.Cost.Tokens += call.Cost.Tokens
}

// ended counts a call that is done in the run it was already folded into, if it was.
func (it *Item) ended() {
	it.Version++
	head := it
	if it.FoldedInto != nil {
		head = it.FoldedInto
	}
	if head.Folded > 0 {
		head.Totals.add(it)
		head.Version++
	}
}

// charactersPerToken is what commands and their output averaged in measured sessions on Claude: half as many as in prose.
const charactersPerToken = 2.2

func estimate(characters int) int64 {
	return int64(math.Round(float64(characters) / charactersPerToken))
}

func characters(texts ...string) int {
	n := 0
	for _, text := range texts {
		n += utf8.RuneCountInString(text)
	}
	return n
}

// told turns a message from system into the change it told of. A message just after another such one joins it, as
// FoldedInto: only the messages of one turn's start are next to each other, so turns never merge.
func (c *Conversation) told(messageID string, change func(*ContextChange)) bool {
	it, ok := c.messages[messageID]
	if !ok || it.From != "system" || it.Kind != UserMessage && it.Kind != ContextChanged {
		return false
	}
	if it.Kind == UserMessage {
		it.Kind, it.Context = ContextChanged, &ContextChange{}
		if i := slices.Index(c.items, it); i > 0 {
			before := c.items[i-1]
			if before.FoldedInto != nil {
				before = before.FoldedInto
			}
			if before.Kind == ContextChanged {
				it.FoldedInto = before
			}
		}
	}
	it.Version++
	if it.FoldedInto != nil {
		it = it.FoldedInto
	}
	change(it.Context)
	it.Text = it.Context.Sentence()
	it.Version++
	return true
}

// SetHome sets the home folder of the machine the session's paths are on, the server's, so a file under it is named from "~".
func (c *Conversation) SetHome(home string) {
	c.home = home
}

// fileName is a path relative to the session's cwd when it is inside it, else from "~" when it is under the home
// folder, else the whole path.
func (c *Conversation) fileName(p string) string {
	if rel, ok := under(p, c.cwd); ok {
		return rel
	}
	if rel, ok := under(p, c.home); ok {
		return "~/" + rel
	}
	return p
}

func under(p, dir string) (string, bool) {
	if dir == "" || dir == "/" {
		return "", false
	}
	return strings.CutPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// Sentence is the change in one line, such as "skills a, b and AGENTS.md changed; skill deploy added".
func (cc ContextChange) Sentence() string {
	var parts []string
	if names := append(slices.Clone(cc.Skills), cc.Files...); len(names) > 0 {
		parts = append(parts, skills(len(cc.Skills))+listed(names)+" changed")
	}
	if len(cc.NotText) > 0 {
		parts = append(parts, listed(cc.NotText)+" changed (not text)")
	}
	for _, change := range []struct {
		names []string
		verb  string
	}{{cc.Added, "added"}, {cc.Changed, "updated"}, {cc.Removed, "removed"}} {
		if len(change.names) > 0 {
			parts = append(parts, skills(len(change.names))+listed(change.names)+" "+change.verb)
		}
	}
	return strings.Join(parts, "; ")
}

func skills(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "skill "
	}
	return "skills "
}

func listed(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func (c *Conversation) Working() bool {
	switch c.status {
	case Running:
		return true
	case Idle:
		return c.waiting
	}
	return false
}

// A turn's time starts when its messages were sent, or, if one waited in the queue behind another turn, when it began.
func turnBegan(e client.Event, ids []string, received map[string]receipt) time.Time {
	began := at(e)
	var first time.Time
	for _, id := range ids {
		r, ok := received[id]
		if !ok || r.queued || r.at.IsZero() {
			return began
		}
		if first.IsZero() || r.at.Before(first) {
			first = r.at
		}
	}
	if first.IsZero() || began.IsZero() {
		return began
	}
	return first
}

// length is at least the millisecond that events are timed to, as zero means unknown.
func (s span) length() time.Duration {
	if s.from.IsZero() || s.to.IsZero() || s.to.Before(s.from) {
		return 0
	}
	return max(time.Millisecond, s.to.Sub(s.from))
}

// union is how long at least one of the spans ran within from and to.
func union(spans []span, from, to time.Time) time.Duration {
	var clipped []span
	for _, s := range spans {
		if s.from.IsZero() || s.to.IsZero() {
			continue
		}
		s.from, s.to = maxTime(s.from, from), minTime(s.to, to)
		if s.to.After(s.from) {
			clipped = append(clipped, s)
		}
	}
	slices.SortFunc(clipped, func(a, b span) int { return a.from.Compare(b.from) })
	var total time.Duration
	var end time.Time
	for _, s := range clipped {
		if s.from.Before(end) {
			s.from = end
		}
		if s.to.After(s.from) {
			total += s.to.Sub(s.from)
			end = s.to
		}
	}
	return total
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// at is when the event was recorded, zero when it isn't known.
func at(e client.Event) time.Time {
	t, err := time.Parse(time.RFC3339Nano, e.RecordedAt)
	if err != nil {
		return time.Time{}
	}
	return t
}

// A call still running when its turn ends never gets a result, so it shows as failed rather than running forever.
func (c *Conversation) abandon() {
	for id, it := range c.tools {
		it.Done, it.Unfinished = true, true
		it.ended()
		delete(c.tools, id)
	}
}

func (c *Conversation) Received(messageID string) bool {
	it, ok := c.messages[messageID]
	return ok && it.Kind == UserMessage
}

func SentByUser(e client.Event) (text, label string, ok bool) {
	var d api.MessageReceived
	var m api.Metadata
	if e.Name() != api.EventMessageReceived || !decode(e.Data, &d) || !decode(e.Metadata, &m) || d.From != "user" || m.Actor != "user" {
		return "", "", false
	}
	return d.Text, m.Client, true
}

func decode(data jsontext.Value, v any) bool {
	return json.Unmarshal(data, v) == nil
}

func actor(metadata jsontext.Value) string {
	var m api.Metadata
	if !decode(metadata, &m) || m.Actor == "" {
		return "unknown"
	}
	if id, ok := strings.CutPrefix(m.Actor, "session:"); ok {
		return "session " + id
	}
	if m.Client != "" {
		return m.Actor + " (" + m.Client + ")"
	}
	return m.Actor
}

// Schedule is the name of the hark schedule that sent a message and why it fired, in words.
func Schedule(from string) (name, why string, ok bool) {
	raw, ok := strings.CutPrefix(from, "schedule:")
	if !ok {
		return "", "", false
	}
	name, why, _ = strings.Cut(raw, ":")
	if at, timed := strings.CutPrefix(why, "set-for:"); timed {
		return name, "set for " + at, true
	}
	return name, strings.ReplaceAll(why, "-", " "), true
}

func Sender(from string) string {
	if name, why, ok := Schedule(from); ok {
		return "schedule " + name + ": " + why
	}
	if id, ok := strings.CutPrefix(from, "session:"); ok {
		return "session " + id
	}
	if from == "" || from == "user" {
		return "you"
	}
	return from
}
