package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"hark/client"
	"hark/client/conversation"
)

const (
	wheelLines     = 3
	inputHeight    = 1
	inputMaxHeight = 10
	inputMaxLines  = 10000
	requestTimeout = 10 * time.Second
)

type api interface {
	NewSession(ctx context.Context, s client.NewSession) (string, error)
	Send(ctx context.Context, id, text string, images ...client.Image) (string, error)
	Interrupt(ctx context.Context, id string) (bool, error)
	Follow(ctx context.Context, path string, since int64, onEvent func(client.Event) error, onState func(client.State, error)) error
	Head(ctx context.Context, path string, since int64) (int64, error)
	Session(ctx context.Context, id string) (client.Session, error)
	Sessions(ctx context.Context) ([]client.Listed, error)
	Image(ctx context.Context, id string) ([]byte, error)
}

type titleMsg struct {
	id, title string
}

type headMsg struct {
	attachment *attachment
	head       int64
	err        error
}

// notSent is where a message is until it is sent: after everything else.
const notSent = -1

// at is how many items there were when the message was sent. after is the message sent before it from the queue, whose
// item may come only later.
type pendingSend struct {
	at        int
	after     string
	text      string
	sentAt    time.Time
	images    []client.Image
	messageID string
	err       error
}

type sentMsg struct {
	attachment *attachment
	send       *pendingSend
	messageID  string
	err        error
}

type createdMsg struct {
	session client.Session
	err     error
}

type interruptedMsg struct {
	attachment  *attachment
	interrupted bool
	err         error
}

// attachment is what belongs to one session, or to a new one the server doesn't have yet. The rest of the model belongs to the window, whatever session it shows.
type attachment struct {
	session   client.Session
	conv      *conversation.Conversation
	pending   []*pendingSend
	renders   map[*conversation.Item]*rendered
	nextImage int
	// queue is the messages entered while the session was created, and those entered until they are all sent. The first
	// is being sent, and its answer sends the next, so that the server gets them in order.
	queue []*pendingSend
	// queueSent is the last message of the queue the server took.
	queueSent string
}

type model struct {
	*attachment
	feed       *feed
	request    client.NewSession
	creating   bool
	api        api
	label      string
	timeout    time.Duration
	ctx        context.Context
	cancel     context.CancelFunc
	changes    chan change
	tally      tally
	workers    count
	sessions   count
	limits     limits
	limitsID   int
	now        func() time.Time
	input      textarea.Model
	view       viewport.Model
	spin       spinner.Model
	still      string
	stale      bool
	width      int
	height     int
	live       bool
	conn       string
	alertText  string
	notice     string
	noticeID   int
	noticeFor  time.Duration
	atEnd      bool
	sel        selection
	dragTicks  int
	lines      []string
	parts      []any
	starts     []int
	ends       []int
	copier     func(string) error
	seen       int
	content    string
	drawn      drawn
	drawnSends []drawnSend
	titles     map[string]string
	asked      map[string]bool
	observe    func(string)
	snapshot   string
	paster     func() ([]byte, error)
	draft      []draftImage
	styles     styles
	thumbs     map[string]*thumb
	placed     []placement
	// left is the sessions shown before, by ID. due is the session to show once the input is empty, and switches
	// numbers the requests, so that only the latest counts. pasting is how many reads of the clipboard are under way.
	left     map[string]*attachment
	due      *client.Session
	switches int
	pasting  int
}

type drawn struct {
	revision, width, titles int
	cell                    cellSize
	shown                   bool
	from, to                point
}

type drawnSend struct {
	send   *pendingSend
	failed bool
}

type rendered struct {
	version, width int
	cell           cellSize
	title, text    string
	blocks         blockCache
}

func newAttachment(session client.Session) *attachment {
	a := &attachment{conv: conversation.New(), renders: map[*conversation.Item]*rendered{}}
	a.setSession(session)
	return a
}

func (a *attachment) setSession(session client.Session) {
	home := session.Home
	if home == "" {
		// An older server sends none, and is most likely on this machine.
		home, _ = os.UserHomeDir()
	}
	a.session = session
	a.conv.SetHome(home)
}

// isNew says whether the session is still to be created, by its first message.
func (a *attachment) isNew() bool { return a.session.SessionID == "" }

func newModel(ctx context.Context, a api, label string, session client.Session) *model {
	ctx, cancel := context.WithCancel(ctx)
	input := textarea.New()
	input.Placeholder = "Message"
	input.ShowLineNumbers = false
	input.DynamicHeight = true
	input.MinHeight = inputHeight
	input.MaxHeight = inputMaxHeight
	// With no content limit of its own, the textarea would stop new lines at MaxHeight.
	input.MaxContentHeight = inputMaxLines
	input.Prompt = " "
	input.KeyMap.InsertNewline.SetKeys("shift+enter", "alt+enter", "ctrl+j")
	styles := input.Styles()
	styles.Cursor.Blink = false
	input.SetStyles(defaultTheme.input(styles))
	input.Focus()
	m := &model{
		api:       a,
		label:     label,
		timeout:   requestTimeout,
		ctx:       ctx,
		cancel:    cancel,
		changes:   make(chan change, 64),
		tally:     tally{},
		now:       time.Now,
		input:     input,
		view:      viewport.New(),
		spin:      spinner.New(spinner.WithSpinner(spinner.Spinner{Frames: workingFrames, FPS: 115 * time.Millisecond})),
		noticeFor: noticeFor,
		titles:    map[string]string{},
		asked:     map[string]bool{},
		thumbs:    map[string]*thumb{},
		left:      map[string]*attachment{},
		styles:    colored,
	}
	m.attach(newAttachment(session))
	return m
}

// attach shows a's session in place of the one shown, if any, and follows it from the last event a has. Messages from
// commands of the one before may still arrive: each names its feed or attachment, so update can tell.
func (m *model) attach(a *attachment) tea.Cmd {
	if m.feed != nil {
		m.feed.cancel()
	}
	m.attachment, m.feed = a, newFeed(m.ctx)
	m.live, m.conn, m.alertText = false, "connecting…", ""
	if m.isNew() {
		m.conn = ""
	}
	m.holdNotice("")
	m.workers, m.sessions = m.tally.count(a.session.SessionID)
	m.sel, m.atEnd, m.seen, m.still = selection{}, true, 0, ""
	m.lines, m.parts, m.starts, m.ends, m.placed = nil, nil, nil, nil, nil
	m.drawn, m.drawnSends, m.content = drawn{}, nil, ""
	m.view.SetContent("")
	return m.follow()
}

func (m *model) Init() tea.Cmd {
	go m.followSessions()
	// Bubble Tea would ask for the size of a cell only once a picture shows, and the answer could move the text then.
	return tea.Batch(tea.RequestImageSupport, m.follow(), m.nextChanges)
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, tick := msg.(spinner.TickMsg); !tick {
		m.stale = true
	}
	was, noticeID := m.spinning(), m.noticeID
	cmd := m.update(msg)
	m.prune()
	cmd = tea.Batch(cmd, m.switchIfDue(noticeID))
	if m.spinning() && !was {
		cmd = tea.Batch(cmd, m.spin.Tick)
	}
	m.refresh()
	return m, tea.Batch(cmd, m.fetch())
}

func (m *model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.sel = selection{}
		m.width, m.height = msg.Width, msg.Height
		m.input.SetWidth(msg.Width - 1)
		m.view.SetWidth(msg.Width)
		return nil
	case tea.ImageSupportMsg:
		if cell := (cellSize{msg.CellWidth, msg.CellHeight}); cell != m.styles.cell {
			m.sel = selection{}
			m.styles.cell = cell
		}
		return nil
	case noticeExpired:
		m.expire(msg)
		return nil
	case tea.KeyPressMsg:
		return m.key(msg)
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.view.ScrollUp(wheelLines)
		case tea.MouseWheelDown:
			m.view.ScrollDown(wheelLines)
		}
		m.atEnd = m.view.AtBottom()
		return nil
	case tea.MouseClickMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg, dragTick:
		return m.mouse(msg)
	case copiedMsg:
		if msg.err != nil {
			return m.say("copied with OSC 52 only: " + msg.err.Error())
		}
		return m.say("copied")
	case streamMsg:
		if msg.feed != m.feed {
			return nil
		}
		return tea.Batch(append(m.received(msg), m.feed.next)...)
	case changesMsg:
		return m.counted(msg)
	case limitsTick:
		return m.limitsDue(msg)
	case titleMsg:
		m.titles[msg.id] = msg.title
		return nil
	case sentMsg:
		return tea.Batch(m.sent(msg), m.dequeue(msg.attachment, msg))
	case createdMsg:
		return m.created(msg)
	case targetMsg:
		return m.targeted(msg)
	case clipboardTextMsg:
		m.pasting--
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg.msg)
		return cmd
	case clipboardMsg:
		m.pasting--
		if msg.attachment != m.attachment {
			return nil
		}
		return m.pasted(msg)
	case thumbMsg:
		m.fetched(msg)
		return nil
	case headMsg:
		if msg.attachment != m.attachment {
			return nil
		}
		return m.retry(msg)
	case interruptedMsg:
		switch {
		case msg.attachment != m.attachment:
			return nil
		case msg.err != nil:
			return m.say("interrupt failed: " + msg.err.Error())
		case !msg.interrupted:
			return m.say("nothing to interrupt")
		}
		m.holdNotice("")
		return nil
	case spinner.TickMsg:
		if !m.spinning() {
			return nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return cmd
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd
}

func (m *model) key(msg tea.KeyPressMsg) tea.Cmd {
	m.sel = selection{}
	switch msg.String() {
	case "ctrl+c", "ctrl+d":
		m.cancel()
		return tea.Quit
	case "enter":
		return m.submit()
	case "ctrl+v":
		return m.paste(msg)
	case "ctrl+r":
		return m.checkRetry()
	case "esc":
		return m.interrupt()
	case "pgup":
		m.view.PageUp()
		m.atEnd = m.view.AtBottom()
		return nil
	case "pgdown":
		m.view.PageDown()
		m.atEnd = m.view.AtBottom()
		return nil
	case "ctrl+end":
		m.atEnd = true
		return nil
	case "end":
		if m.input.Value() == "" {
			m.atEnd = true
			return nil
		}
	}
	if m.deleteTag(msg) {
		return nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd
}

func (m *model) submit() tea.Cmd {
	text := m.input.Value()
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if m.archived() {
		return m.say("not sent: the session is archived; bring it back with hark session unarchive " + m.session.SessionID)
	}
	images, refused := m.uploads()
	if refused != "" {
		return m.say(refused)
	}
	m.input.Reset()
	m.draft = nil
	m.atEnd = true
	return m.send(text, images)
}

// create asks the server for the session of the first message. Messages entered until the answer are sent after it.
func (m *model) create() tea.Cmd {
	if m.creating {
		return nil
	}
	m.creating = true
	m.alertText = ""
	m.holdNotice("creating the session…")
	known := m.session
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		defer cancel()
		id, err := m.api.NewSession(ctx, m.request)
		if err != nil {
			return createdMsg{err: requestError(ctx, err)}
		}
		session, err := m.api.Session(ctx, id)
		if err != nil {
			// The session exists: failing here would have Enter create another.
			session = known
			session.SessionID, session.Model = id, m.request.Model
		}
		return createdMsg{session: session}
	}
}

func (m *model) created(msg createdMsg) tea.Cmd {
	m.creating = false
	if msg.err != nil {
		m.holdNotice("")
		m.alertText = "the session wasn't created: " + cleanError(msg.err.Error())
		m.takeBack()
		return nil
	}
	m.setSession(msg.session)
	follow := m.attach(m.attachment)
	m.queue = slices.Clone(m.pending)
	return tea.Batch(follow, m.deliver(m.attachment, m.queue[0]))
}

// dequeue sends a's next queued message once the one before is answered, whatever session shows by then.
func (m *model) dequeue(a *attachment, answered sentMsg) tea.Cmd {
	if len(a.queue) == 0 || a.queue[0] != answered.send {
		return nil
	}
	if answered.err == nil {
		a.queueSent = answered.messageID
	}
	a.queue = a.queue[1:]
	if len(a.queue) == 0 {
		return nil
	}
	a.queue[0].after = a.queueSent
	return m.deliver(a, a.queue[0])
}

// takeBack puts the messages of a session that wasn't created back into the input, before what was typed since, and
// leaves the cursor where it was in that.
func (m *model) takeBack() {
	var texts []string
	var images []draftImage
	for _, p := range m.pending {
		texts = append(texts, p.text)
		for _, image := range p.images {
			images = append(images, draftImage{number: image.Number, id: imageID(image.Data), data: image.Data, dimensions: dimensions(image.Data)})
		}
	}
	m.pending = nil
	m.draft = append(images, m.draft...)
	typed, below, col := m.input.Value(), m.input.LineCount()-1-m.input.Line(), m.input.Column()
	if typed != "" {
		texts = append(texts, typed)
	}
	m.input.SetValue(strings.Join(texts, "\n"))
	if typed == "" {
		return
	}
	for row := m.input.Line() - below; m.input.Line() > row; {
		m.input.CursorUp()
	}
	m.input.SetCursorColumn(col)
}

func (a *attachment) failed() int {
	i := len(a.pending) - 1
	for i >= 0 && a.pending[i].err == nil {
		i--
	}
	return i
}

// A message whose answer was lost may be recorded in events the stream hasn't delivered yet, and a retry would send it
// twice, so Ctrl-R waits until the stream is live and has every event the server had when it was pressed.
func (m *model) checkRetry() tea.Cmd {
	switch {
	case m.isNew():
		return nil
	case m.failed() < 0:
		return m.say("nothing to retry")
	case !m.live:
		return m.say("can't retry until the connection is back")
	}
	a, id, since := m.attachment, m.session.SessionID, m.conv.Last()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		defer cancel()
		head, err := m.api.Head(ctx, "/sessions/"+id+"/events", since)
		return headMsg{a, head, requestError(ctx, err)}
	}
}

func (m *model) retry(msg headMsg) tea.Cmd {
	i := m.failed()
	switch {
	case msg.err != nil:
		return m.say("can't retry: " + msg.err.Error())
	case i < 0:
		return m.say("nothing to retry")
	case !m.live || m.conv.Last() < msg.head:
		return m.say("still catching up; Ctrl-R again in a moment")
	}
	p := m.pending[i]
	m.pending = slices.Delete(m.pending, i, i+1)
	changed := m.renumber(p)
	cmd := m.send(p.text, p.images)
	if changed != "" {
		return tea.Batch(cmd, m.say(changed))
	}
	return cmd
}

func (m *model) send(text string, images []client.Image) tea.Cmd {
	if !m.creating {
		m.holdNotice("")
	}
	p := &pendingSend{at: notSent, text: text, sentAt: m.now(), images: images}
	m.pending = append(m.pending, p)
	if m.isNew() {
		return m.create()
	}
	if len(m.queue) > 0 {
		m.queue = append(m.queue, p)
		return nil
	}
	return m.deliver(m.attachment, p)
}

func (m *model) deliver(a *attachment, p *pendingSend) tea.Cmd {
	p.at = len(a.conv.Items())
	id, text, images := a.session.SessionID, p.text, p.images
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		defer cancel()
		messageID, err := m.api.Send(ctx, id, text, images...)
		return sentMsg{attachment: a, send: p, messageID: messageID, err: requestError(ctx, err)}
	}
}

func (m *model) interrupt() tea.Cmd {
	if m.isNew() {
		return nil
	}
	if m.conv.Status() != conversation.Running {
		return m.say("nothing to interrupt: the session is " + string(m.conv.Status()))
	}
	m.holdNotice("interrupting…")
	a, id := m.attachment, m.session.SessionID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		defer cancel()
		interrupted, err := m.api.Interrupt(ctx, id)
		return interruptedMsg{a, interrupted, requestError(ctx, err)}
	}
}

func (m *model) sent(msg sentMsg) tea.Cmd {
	// The session's events already showed that the server has it.
	if !slices.Contains(msg.attachment.pending, msg.send) {
		return nil
	}
	if msg.err != nil {
		msg.send.err = msg.err
		if msg.attachment != m.attachment {
			return m.say("not sent to " + shortNames([]client.Session{msg.attachment.session}, longestName/2) + ": " + msg.err.Error())
		}
		if numbersTaken(msg.err) {
			return m.say("Ctrl-R sends it again with new image numbers")
		}
		return nil
	}
	if msg.attachment.conv.Received(msg.messageID) {
		msg.attachment.dropPending(msg.send)
		return nil
	}
	msg.send.messageID = msg.messageID
	return nil
}

func requestError(ctx context.Context, err error) error {
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("no answer from the server")
	}
	return err
}

func (a *attachment) dropPending(send *pendingSend) {
	a.pending = slices.DeleteFunc(a.pending, func(p *pendingSend) bool { return p == send })
}

func (m *model) received(msg streamMsg) []tea.Cmd {
	var lookups []tea.Cmd
	for _, e := range msg.events {
		if lookUp, ok := m.switchAsked(e); ok {
			lookups = append(lookups, lookUp)
			continue
		}
		m.conv.Apply(e)
		m.retitle(e)
		if id, ok := otherSession(e); ok && !m.asked[id] {
			m.asked[id] = true
			lookups = append(lookups, m.lookUp(id))
		}
		answered := len(m.pending)
		m.pending = slices.DeleteFunc(m.pending, func(p *pendingSend) bool {
			return p.messageID != "" && m.conv.Received(p.messageID)
		})
		if len(m.pending) < answered {
			continue
		}
		// The event can beat the send's answer, which may then be lost and fail the send although the server recorded it.
		// A message a fork inherited was sent to its original, so it says nothing of one typed here with the same text.
		if text, label, ok := conversation.SentByUser(e); ok && label == m.label && !m.inherited(e) {
			if i := slices.IndexFunc(m.pending, func(p *pendingSend) bool { return p.at != notSent && p.messageID == "" && p.text == text }); i >= 0 {
				m.pending = slices.Delete(m.pending, i, i+1)
			}
		}
	}
	// The status bar says nothing while the stream is live, and "offline" while it retries.
	switch msg.state {
	case client.Live:
		m.live, m.conn, m.alertText = true, "", ""
	case client.Reconnecting:
		m.live, m.conn, m.alertText = false, "offline", "reconnecting: "+msg.err.Error()
	}
	if msg.ended {
		reason := "the stream ended"
		if msg.err != nil {
			reason = msg.err.Error()
		}
		m.live, m.conn, m.alertText = false, "disconnected", "disconnected: "+reason
	}
	return lookups
}

// inherited says whether the event is of a session that the one shown was forked from.
func (m *model) inherited(e client.Event) bool {
	var data struct {
		SessionID string `json:"sessionId"`
	}
	return json.Unmarshal(e.Data, &data) == nil && data.SessionID != "" && data.SessionID != m.session.SessionID
}

// otherSession is the other session an event names on the screen: the one that sent its message, or that a fork is of.
func otherSession(e client.Event) (string, bool) {
	if id, ok := conversation.ForkedFrom(e); ok {
		return id, true
	}
	if e.Type != "message-received.v1" {
		return "", false
	}
	var data struct {
		From string `json:"from"`
	}
	if json.Unmarshal(e.Data, &data) != nil {
		return "", false
	}
	return strings.CutPrefix(data.From, "session:")
}

// A notice names its subagent by the subagent's title, looked up once, so the notice text in the parent's context stays
// as short as hark sends it. A failed lookup leaves the subagent unnamed.
func (m *model) lookUp(id string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		defer cancel()
		session, err := m.api.Session(ctx, id)
		if err != nil {
			return nil
		}
		return titleMsg{id, session.Title}
	}
}

func (m *model) titleOf(it *conversation.Item) string {
	if id, ok := strings.CutPrefix(it.From, "session:"); ok && (it.Kind == conversation.UserMessage || it.Kind == conversation.Forked) {
		return m.titles[id]
	}
	return ""
}

func (m *model) refresh() {
	m.redraw()
	if m.observe != nil {
		if snapshot := m.plain(); snapshot != m.snapshot {
			m.snapshot = snapshot
			m.observe(snapshot)
		}
	}
}

func (m *model) redraw() {
	if m.width == 0 {
		return
	}
	alert := len(m.alertRows())
	// The input never takes the conversation's last row, so a short terminal keeps its status bar on screen. SetWidth is
	// what makes the textarea fit its height to a new limit. It is one column short of the window: the box keeps a
	// grey margin on the right, like the bands.
	if limit := max(1, min(inputMaxHeight, m.height-alert-2-m.edges()-m.draftBand())); limit != m.input.MaxHeight {
		m.input.MinHeight, m.input.MaxHeight = min(inputHeight, limit), limit
		m.input.SetWidth(m.width - 1)
	}
	if height := m.height - m.input.Height() - 1 - alert - m.edges() - m.draftBand(); height != m.view.Height() {
		m.view.SetHeight(max(1, height))
	}
	m.view.SetYOffset(m.view.YOffset())
	top, within, gap := m.top()
	if m.changed() {
		m.rebuild()
	}
	if it, ok := top.(*conversation.Item); ok && it.FoldedInto != nil {
		top, within, gap = it.FoldedInto, 0, false
	}
	if !m.atEnd {
		if i := slices.Index(m.parts, top); i >= 0 {
			if gap {
				m.view.SetYOffset(m.nextStart(i) - 1)
			} else {
				m.view.SetYOffset(min(m.starts[i]+within, m.ends[i]-1))
			}
		}
		m.atEnd = m.view.AtBottom()
	}
	if m.atEnd {
		m.view.GotoBottom()
		m.seen = m.conv.Revision()
	}
}

// A spinner tick or a key mustn't rebuild a long conversation, so the content is rebuilt only when what it shows changed.
func (m *model) changed() bool {
	key := drawn{revision: m.conv.Revision(), width: m.width, cell: m.styles.cell, titles: len(m.titles), shown: m.sel.shown}
	if key.shown {
		key.from, key.to = m.sel.span()
	}
	same := key == m.drawn && len(m.drawnSends) == len(m.pending)
	for i := 0; same && i < len(m.pending); i++ {
		same = m.drawnSends[i] == drawnSend{m.pending[i], m.pending[i].err != nil}
	}
	if same {
		return false
	}
	m.drawn = key
	m.drawnSends = m.drawnSends[:0]
	for _, p := range m.pending {
		m.drawnSends = append(m.drawnSends, drawnSend{p, p.err != nil})
	}
	return true
}

func (m *model) rebuild() {
	var b strings.Builder
	m.parts, m.starts, m.ends, m.placed = m.parts[:0], m.starts[:0], m.ends[:0], m.placed[:0]
	line := 0
	m.each(func(part any) {
		var text string
		switch it := part.(type) {
		case working:
			text = colored.dim(colored.marker(workingFrames[0], "⠋") + workingText)
			m.parts = append(m.parts, it)
		case *pendingSend:
			text = pendingLine(m.styles, it, m.conv.Status() == conversation.Running, m.width)
			m.parts = append(m.parts, it)
		case *conversation.Item:
			title := m.titleOf(it)
			r, ok := m.renders[it]
			if !ok || r.version != it.Version || r.width != m.width || r.cell != m.styles.cell || r.title != title {
				if r == nil {
					r = &rendered{}
					m.renders[it] = r
				}
				r.version, r.width, r.cell, r.title = it.Version, m.width, m.styles.cell, title
				r.text = m.styles.draw(it, m.width, &r.blocks, title)
			}
			text = r.text
			m.parts = append(m.parts, it)
		}
		if n := len(m.parts); n > 1 {
			if stacked(m.parts[n-2], m.parts[n-1]) {
				b.WriteString("\n")
			} else {
				b.WriteString("\n\n")
				line++
			}
		}
		m.starts = append(m.starts, line)
		if it, ok := part.(*conversation.Item); ok {
			if row, boxes, ok := m.styles.thumbsAt(it, text, m.width); ok {
				for i, image := range it.Images {
					m.placed = append(m.placed, placement{line: line + row + boxes[i].Min.Y, x: boxes[i].Min.X, cols: boxes[i].Dx(), rows: boxes[i].Dy(), above: min(thumbGap, boxes[i].Min.Y), number: image.Number, id: image.ID})
				}
			}
		}
		line += strings.Count(text, "\n") + 1
		m.ends = append(m.ends, line)
		b.WriteString(text)
	})
	m.lines = strings.Split(b.String(), "\n")
	if len(m.parts) > 0 {
		m.lines = append(m.lines, "")
	}
	if content := strings.Join(m.highlight(m.lines), "\n"); content != m.content {
		m.content = content
		m.view.SetContent(content)
	}
}

// Rewrapping changes line numbers, so a view scrolled up holds on to the entry at its top, and the line within it.
func (m *model) top() (part any, within int, gap bool) {
	offset := m.view.YOffset()
	i, _ := slices.BinarySearch(m.starts, offset+1)
	if i == 0 {
		return nil, 0, false
	}
	return m.parts[i-1], offset - m.starts[i-1], offset >= m.ends[i-1]
}

// Calls in a run that's still going stack without a blank line between them.
func stacked(a, b any) bool {
	call := func(part any) bool {
		it, ok := part.(*conversation.Item)
		return ok && it.Kind == conversation.BashCall && it.Folded == 0
	}
	return call(a) && call(b)
}

func (m *model) nextStart(i int) int {
	if i+1 < len(m.starts) {
		return m.starts[i+1]
	}
	return len(m.lines)
}

// A message stays where it was sent, among the items there were then, so a failed one doesn't drift below later turns.
func (m *model) each(fn func(any)) {
	waiting := slices.Clone(m.pending)
	passed := map[string]bool{"": true}
	draw := func(here func(*pendingSend) bool) {
		waiting = slices.DeleteFunc(waiting, func(p *pendingSend) bool {
			if p.at == notSent || !passed[p.after] || !here(p) {
				return false
			}
			fn(p)
			return true
		})
	}
	at := func(i int) {
		draw(func(p *pendingSend) bool { return p.at <= i })
	}
	for i, it := range m.conv.Items() {
		at(i)
		if it.FoldedInto == nil {
			fn(it)
		}
		if len(waiting) > 0 {
			passed[it.MessageID] = true
		}
	}
	busy := m.conv.Status() == conversation.Running
	if busy && m.working() {
		fn(working{})
	}
	for _, it := range m.conv.Queued() {
		// A failed one of the queue goes before the messages that wait for a turn, but after the one it was entered after.
		draw(func(p *pendingSend) bool { return p.after != "" && p.err != nil })
		fn(it)
		passed[it.MessageID] = true
	}
	for _, p := range waiting {
		fn(p)
	}
	if !busy && m.working() {
		fn(working{})
	}
}

type working struct{}

const workingText = "Working…"

// Nerd Font's progress frames.
var workingFrames = []string{"\uee06", "\uee07", "\uee08", "\uee09", "\uee0a", "\uee0b"}

func (m *model) working() bool {
	if m.conv.Status() == conversation.Idle && slices.ContainsFunc(m.pending, isSending) {
		return true
	}
	return m.conv.Working()
}

// A message being sent turns the spinner too, in a session that is no longer working.
func (m *model) spinning() bool {
	return m.working() || slices.ContainsFunc(m.pending, isSending)
}

func isSending(p *pendingSend) bool { return p.err == nil }

func isRunning(it *conversation.Item) bool {
	return it.Kind == conversation.BashCall && !it.Done && it.FoldedInto == nil
}

// The Working… row, the running commands and the messages being sent are drawn with the first frame, and turn in the
// drawn rows only, so a tick doesn't rebuild the conversation.
func (m *model) spinRows(view string) string {
	frame := m.spin.View()
	if frame == workingFrames[0] {
		return view
	}
	var spinners []int
	for i, part := range m.parts {
		switch it := part.(type) {
		case working:
			spinners = append(spinners, m.starts[i])
		case *conversation.Item:
			if isRunning(it) && m.conv.Status() == conversation.Running {
				spinners = append(spinners, m.starts[i])
			}
		case *pendingSend:
			// In the row above the bottom edge: its footer, or its only row.
			if isSending(it) {
				spinners = append(spinners, m.ends[i]-2)
			}
		}
	}
	if len(spinners) == 0 {
		return view
	}
	rows := strings.Split(view, "\n")
	for _, line := range spinners {
		if row := line - m.view.YOffset(); row >= 0 && row < min(m.view.Height(), len(rows)) {
			rows[row] = strings.Replace(rows[row], workingFrames[0], frame, 1)
		}
	}
	return strings.Join(rows, "\n")
}

func (m *model) plain() string {
	var parts []string
	m.each(func(part any) {
		switch it := part.(type) {
		case working:
			parts = append(parts, workingText)
		case *pendingSend:
			parts = append(parts, pendingLine(plain, it, false, 0))
		case *conversation.Item:
			parts = append(parts, plain.draw(it, 0, nil, m.titleOf(it)))
		}
	})
	var thumbs []string
	for _, p := range m.placed {
		if t := m.thumbs[p.id]; t != nil && t.img != nil {
			thumbs = append(thumbs, tag(p.number))
		}
	}
	if len(thumbs) > 0 {
		parts = append(parts, "thumbnails: "+strings.Join(thumbs, " "))
	}
	if alert := m.alert(); alert != "" {
		parts = append(parts, "alert: "+alert)
	}
	if len(m.draft) > 0 {
		var tags []string
		for _, d := range m.draft {
			tags = append(tags, tag(d.number))
		}
		parts = append(parts, "pasted: "+strings.Join(tags, " "))
	}
	return strings.Join(append(parts, "status: "+m.statusText()), "\n")
}

func (m *model) View() tea.View {
	var content string
	if m.width > 0 {
		// A tick changes only the spinner's cells, so the rest of the screen is drawn once, with the first frame, and
		// kept until something else happens.
		if m.stale || m.still == "" {
			rows := []string{m.view.View()}
			for _, row := range m.alertRows() {
				rows = append(rows, colored.failed(row))
			}
			status := m.statusRow()
			rows = append(rows, m.box()...)
			m.still, m.stale = lipgloss.JoinVertical(lipgloss.Left, append(rows, status)...), false
		}
		content = m.spinRows(m.still)
	}
	v := tea.NewView(content)
	if m.width > 0 {
		v.Images = m.images()
	}
	v.AltScreen = true
	v.WindowTitle = windowTitle(m.session)
	v.MouseMode = tea.MouseModeCellMotion
	return v
}

// The input sits in a box: a row of ▄ above, a row of ▀ below, directly above the status bar. A terminal too short for
// the conversation to keep a row beside them draws the input without them.
func (m *model) edges() int {
	if m.height-len(m.alertRows()) >= 5 {
		return 2
	}
	return 0
}

// The box's rows, the width of the window. The textarea is one column narrower, and the grey fills the rest.
func (m *model) box() []string {
	fill := lipgloss.NewStyle().Foreground(defaultTheme.box.fill).Render
	back := lipgloss.NewStyle().Background(defaultTheme.box.fill).Render
	faint := lipgloss.NewStyle().Foreground(defaultTheme.box.placeholder).Background(defaultTheme.box.fill).Render
	var rows []string
	if m.edges() > 0 {
		rows = append(rows, fill(strings.Repeat("▄", m.width)))
	}
	for _, row := range strings.Split(m.input.View(), "\n") {
		rows = append(rows, row+back(strings.Repeat(" ", max(0, m.width-ansi.StringWidth(row)))))
	}
	boxes, band := m.draftBoxes()
	for i := range band {
		text := ""
		if hidden := len(m.draft) - len(boxes); i == 0 && hidden > 0 {
			text = ansi.Truncate(fmt.Sprintf(" + %d more not shown here", hidden), m.width, "…")
		}
		rows = append(rows, faint(text)+back(strings.Repeat(" ", max(0, m.width-ansi.StringWidth(text)))))
	}
	if m.edges() > 0 {
		rows = append(rows, fill(strings.Repeat("▀", m.width)))
	}
	return rows
}

// The status bar is plain text on the terminal's own background, a space in from each side.
func (m *model) statusRow() string {
	line := m.statusLine(max(0, m.width-2))
	return " " + line + strings.Repeat(" ", max(0, m.width-2-ansi.StringWidth(line))) + " "
}

func (m *model) killed() bool {
	return m.conv.Status() == conversation.Killed
}

func (m *model) archived() bool {
	return m.conv.Status() == conversation.Archived
}
