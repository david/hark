package main

import (
	"context"
	"encoding/json/v2"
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

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
	"github.com/david/hark/hark-client/conversation"
)

const (
	wheelLines     = 3
	inputHeight    = 1
	inputMaxHeight = 10
	inputMaxLines  = 10000
	requestTimeout = 10 * time.Second
)

type serverAPI interface {
	NewSession(ctx context.Context, s api.NewSession) (string, error)
	Send(ctx context.Context, id, text string, images ...api.Image) (string, error)
	Interrupt(ctx context.Context, id string) (bool, error)
	Follow(ctx context.Context, path string, since int64, onEvent func(client.Event) error, onState func(client.State, error)) error
	Head(ctx context.Context, path string, since int64) (int64, error)
	Session(ctx context.Context, id string) (api.Session, error)
	Sessions(ctx context.Context) ([]api.ListedSession, error)
	Image(ctx context.Context, id string) ([]byte, error)
}

type titleMsg struct {
	id, title string
}

type headMsg struct {
	head int64
	err  error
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
	images    []api.Image
	messageID string
	err       error
}

type sentMsg struct {
	send      *pendingSend
	messageID string
	err       error
}

type createdMsg struct {
	session api.Session
	err     error
}

type interruptedMsg struct {
	interrupted bool
	err         error
}

// attachment is what belongs to the session, which the server may not have yet. The rest of the model belongs to the window.
type attachment struct {
	session   api.Session
	conv      *conversation.Conversation
	pending   []*pendingSend
	renders   map[any]*rendered
	nextImage int
	// queue is the messages entered while the session was created, and those entered until they are all sent. The first
	// is being sent, and its answer sends the next, so that the server gets them in order.
	queue []*pendingSend
	// queueSent is the last message of the queue the server took.
	queueSent string
	// expanded holds the folded runs opened by a click.
	expanded map[*conversation.Item]bool
}

type model struct {
	*attachment
	feed       *feed
	request    api.NewSession
	creating   bool
	api        serverAPI
	label      string
	timeout    time.Duration
	ctx        context.Context
	cancel     context.CancelFunc
	changes    chan change
	tally      tally
	workers    count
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
	replies    replies
	sel        selection
	dragTicks  int
	clicks     clicks
	pointer    pointer
	menu       menu
	configured menu
	lines      []string
	parts      []any
	partRows   [][]row
	starts     []int
	ends       []int
	above      int
	below      int
	painted    painted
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
	// stay keeps a view at the end from following it, once a run was opened, until the user goes to the end.
	stay bool
}

type drawn struct {
	revision, width, titles int
	cell                    cellSize
}

// replies is what a view that follows the end must know to stop at the first line of a long reply.
type replies struct {
	// caughtUp is whether the session's history has arrived, and opened whether it was drawn, which never stops the view.
	caughtUp, opened bool
	// growing is the index of the last item drawn, the only one of them that can still get more text.
	growing int
	// passed is the latest reply that stopped the view, was too long for it while it didn't follow the end, or was being
	// written when a message was sent. It doesn't stop the view again.
	passed *conversation.Item
	// held is the reply the view stopped at, until it is finished: if it then fits, the view follows the end again.
	held *conversation.Item
}

// painted is what the view's content holds beyond the lines.
type painted struct {
	pieces       []piece
	above, below int
}

type drawnSend struct {
	send   *pendingSend
	failed bool
}

type rendered struct {
	version, width int
	cell           cellSize
	title, text    string
	rows           []row
	blocks         blockCache
}

func newAttachment(session api.Session) *attachment {
	a := &attachment{conv: conversation.New(), renders: map[any]*rendered{}, expanded: map[*conversation.Item]bool{}}
	a.setSession(session)
	return a
}

func (a *attachment) setSession(session api.Session) {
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

func newModel(ctx context.Context, a serverAPI, label string, session api.Session) *model {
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
		attachment: newAttachment(session),
		feed:       newFeed(ctx),
		api:        a,
		label:      label,
		timeout:    requestTimeout,
		ctx:        ctx,
		cancel:     cancel,
		changes:    make(chan change, 64),
		tally:      tally{},
		now:        time.Now,
		input:      input,
		view:       viewport.New(),
		spin:       spinner.New(spinner.WithSpinner(spinner.Spinner{Frames: workingFrames, FPS: 115 * time.Millisecond})),
		noticeFor:  noticeFor,
		titles:     map[string]string{},
		asked:      map[string]bool{},
		thumbs:     map[string]*thumb{},
		styles:     colored,
	}
	m.attach()
	return m
}

// attach shows the session from its start and follows it: when the window opens, and again once a new one is created.
func (m *model) attach() tea.Cmd {
	m.live, m.conn, m.alertText = false, "connecting…", ""
	if m.isNew() {
		m.conn = ""
	}
	m.holdNotice("")
	m.workers = m.tally.count(m.session.SessionID)
	m.sel, m.menu, m.clicks, m.atEnd, m.seen, m.still = selection{}, nil, clicks{}, true, 0, ""
	m.replies, m.stay = replies{}, false
	m.lines, m.parts, m.partRows, m.starts, m.ends, m.placed, m.above = nil, nil, nil, nil, nil, nil, 0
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
	if m.pointer.follow(msg) && !m.drags(msg) {
		return m, m.shapePointer()
	}
	if _, tick := msg.(spinner.TickMsg); !tick {
		m.stale = true
	}
	was := m.spinning()
	cmd := m.update(msg)
	m.prune()
	if m.spinning() && !was {
		cmd = tea.Batch(cmd, m.spin.Tick)
	}
	m.refresh()
	return m, tea.Batch(cmd, m.fetch(), m.shapePointer())
}

func (m *model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.deselect()
		m.clicks = clicks{}
		m.width, m.height = msg.Width, msg.Height
		m.input.SetWidth(msg.Width - 1)
		m.view.SetWidth(msg.Width)
		return nil
	case tea.ImageSupportMsg:
		if cell := (cellSize{msg.CellWidth, msg.CellHeight}); cell != m.styles.cell {
			m.deselect()
			m.clicks = clicks{}
			m.styles.cell = cell
		}
		return nil
	case noticeExpired:
		m.expire(msg)
		return nil
	case tea.KeyPressMsg:
		m.clicks = clicks{}
		if m.menu != nil {
			return m.menuKey(msg.String())
		}
		return m.key(msg)
	case tea.PasteMsg:
		if m.menu != nil {
			return nil
		}
	case tea.MouseClickMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg, dragTick:
		return m.mouse(msg)
	case copiedMsg:
		if msg.err != nil {
			return m.say("copied with OSC 52 only: " + msg.err.Error())
		}
		return m.say("copied")
	case streamMsg:
		return tea.Batch(append(m.received(msg), m.feed.next)...)
	case changesMsg:
		return m.counted(msg)
	case titleMsg:
		m.titles[msg.id] = msg.title
		return nil
	case sentMsg:
		return tea.Batch(m.sent(msg), m.dequeue(msg))
	case createdMsg:
		return m.created(msg)
	case clipboardMsg:
		return m.pasted(msg)
	case thumbMsg:
		m.fetched(msg)
		return nil
	case headMsg:
		return m.retry(msg)
	case interruptedMsg:
		switch {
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
	switch msg.String() {
	case "ctrl+c", "ctrl+d":
		m.cancel()
		return tea.Quit
	case "enter":
		return m.submit()
	case "ctrl+v":
		if m.paster != nil {
			return m.paste(msg)
		}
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
	// The message goes below the reply being written, which would otherwise stop the view before the message shows.
	if items := m.conv.Items(); len(items) > 0 {
		m.replies.passed = items[len(items)-1]
	}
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
		m.alertText = "the session wasn't created: " + cleanText(msg.err.Error())
		m.takeBack()
		return nil
	}
	m.setSession(msg.session)
	follow := m.attach()
	// Its first reply can be there before the stream has caught up, and is no history.
	m.replies.opened = true
	m.queue = slices.Clone(m.pending)
	return tea.Batch(follow, m.deliver(m.queue[0]))
}

// dequeue sends the next queued message once the one before is answered.
func (m *model) dequeue(answered sentMsg) tea.Cmd {
	if len(m.queue) == 0 || m.queue[0] != answered.send {
		return nil
	}
	if answered.err == nil {
		m.queueSent = answered.messageID
	}
	m.queue = m.queue[1:]
	if len(m.queue) == 0 {
		return nil
	}
	m.queue[0].after = m.queueSent
	return m.deliver(m.queue[0])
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

func (m *model) failed() int {
	i := len(m.pending) - 1
	for i >= 0 && m.pending[i].err == nil {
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
	id, since := m.session.SessionID, m.conv.Last()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		defer cancel()
		head, err := m.api.Head(ctx, "/sessions/"+id+"/events", since)
		return headMsg{head, requestError(ctx, err)}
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

func (m *model) send(text string, images []api.Image) tea.Cmd {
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
	return m.deliver(p)
}

func (m *model) deliver(p *pendingSend) tea.Cmd {
	p.at = len(m.conv.Items())
	id, text, images := m.session.SessionID, p.text, p.images
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		defer cancel()
		messageID, err := m.api.Send(ctx, id, text, images...)
		return sentMsg{send: p, messageID: messageID, err: requestError(ctx, err)}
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
	id := m.session.SessionID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		defer cancel()
		interrupted, err := m.api.Interrupt(ctx, id)
		return interruptedMsg{interrupted, requestError(ctx, err)}
	}
}

func (m *model) sent(msg sentMsg) tea.Cmd {
	if msg.err != nil {
		msg.send.err = msg.err
		if numbersTaken(msg.err) {
			return m.say("Ctrl-R sends it again with new image numbers")
		}
		return nil
	}
	msg.send.messageID = msg.messageID
	if m.conv.Received(msg.messageID) {
		m.dropPending(msg.send)
	}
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
	m.replies.caughtUp = m.replies.caughtUp || msg.caughtUp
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
	var data api.OfSession
	return json.Unmarshal(e.Data, &data) == nil && data.SessionID != "" && data.SessionID != m.session.SessionID
}

// otherSession is the other session an event names on the screen: the one that sent its message, or that a fork is of.
func otherSession(e client.Event) (string, bool) {
	if id, ok := conversation.ForkedFrom(e); ok {
		return id, true
	}
	var data api.MessageReceived
	if e.Name() != api.EventMessageReceived || json.Unmarshal(e.Data, &data) != nil {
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
	m.stay = m.stay && !m.atEnd
	following := m.atEnd && !m.sel.active()
	alert := len(m.alertRows())
	// The input never takes the conversation's last row, so a short terminal keeps its status bar on screen. SetWidth is
	// what makes the textarea fit its height to a new limit. It is one column short of the window: the box keeps a
	// margin on the right, like the bands.
	if limit := max(1, min(inputMaxHeight, m.height-alert-2-m.edges()-m.draftBand())); limit != m.input.MaxHeight {
		m.input.MinHeight, m.input.MaxHeight = min(inputHeight, limit), limit
		m.input.SetWidth(m.width - 1)
	}
	was := m.view.Height()
	if height := m.height - m.input.Height() - 1 - alert - m.edges() - m.draftBand(); height != was {
		m.view.SetHeight(max(1, height))
	}
	if !m.sel.active() {
		m.view.SetYOffset(m.view.YOffset())
	}
	top, _, gap := m.top()
	at, rebuilt := m.view.YOffset()-m.above, m.changed()
	if rebuilt {
		at = m.move(m.view.YOffset(), was)
	}
	if m.atEnd || !m.sel.active() {
		m.pad(0)
		m.paint(rebuilt)
		m.view.SetYOffset(at)
		m.atEnd = m.atEnd || !m.stay && m.view.AtBottom()
	} else {
		m.pad(at)
		m.paint(rebuilt)
		m.view.SetYOffset(at + m.above)
	}
	if m.goesOn(at, following) {
		m.atEnd, following = true, true
	}
	// A reply that comes in above the view, as over long queued messages, doesn't move it back. One that takes the place
	// of the Working… row at its top isn't above it.
	if _, ok := top.(working); ok && !gap {
		at = 0
	}
	opened := m.replies.opened
	if it, start := m.tooLong(); it != nil && following && opened && start >= at {
		m.view.SetYOffset(start)
		m.atEnd, m.replies.held = false, it
	}
	m.replies.opened = opened || m.replies.caughtUp
	if m.atEnd {
		m.view.GotoBottom()
		m.seen = m.conv.Revision()
	}
}

// writing says whether the reply can still get more text.
func (m *model) writing(it *conversation.Item) bool {
	items := m.conv.Items()
	return m.conv.Status() == conversation.Running && len(items) > 0 && items[len(items)-1] == it
}

// goesOn lets go of the held reply once it is finished, or the view is at the end, and says whether the view, which
// begins at a line, now follows the end again: when it is still where it stopped and the finished reply fits.
func (m *model) goesOn(at int, following bool) bool {
	it := m.replies.held
	switch {
	case it == nil || m.sel.active():
		return false
	case m.atEnd:
		if !following {
			// The end came to the view, not the view to the end, so the reply may stop it again.
			m.replies.passed = nil
		}
		m.replies.held = nil
		return false
	case m.writing(it):
		return false
	}
	m.replies.held = nil
	i := slices.Index(m.parts, any(it))
	return i >= 0 && at == m.starts[i] && m.ends[i]-m.starts[i] <= m.view.Height()
}

// tooLong is the first reply since the last draw whose first line following the end would take off the screen, and that
// line. A finished one must be taller than the view by itself; one being written counts with the rows below it, or its
// first line would leave the screen and come back. It is asked at every draw, also when the view doesn't follow the end,
// so that going back there never stops at a reply that is long already. Replies finished before the last draw are left
// out, as a resize can make those taller too.
func (m *model) tooLong() (long *conversation.Item, start int) {
	items := m.conv.Items()
	for _, it := range items[min(m.replies.growing, len(items)):] {
		if it.Kind != conversation.AssistantText || it == m.replies.passed {
			continue
		}
		i := slices.Index(m.parts, any(it))
		if i < 0 {
			continue
		}
		end := m.ends[i]
		if m.writing(it) {
			end = len(m.lines)
		}
		if end-m.starts[i] <= m.view.Height() {
			continue
		}
		if long == nil {
			long, start = it, m.starts[i]
		}
		m.replies.passed = it
	}
	m.replies.growing = max(0, len(items)-1)
	return long, start
}

// move rebuilds the content, and says which of its lines the view should begin at, so that a selection stays where it
// was on the screen, or else the entry at the top.
func (m *model) move(offset, height int) int {
	at := offset - m.above
	top, within, gap := m.top()
	var c *carrier
	var grips []point
	if m.sel.active() || m.clicks.n > 0 && m.now().Sub(m.clicks.at) < clickEvery {
		grips = m.grips(height)
		c = &carrier{was: m.layout(), twins: map[int]*twin{}}
		m.parts, m.partRows, m.starts = nil, nil, nil
	}
	m.rebuild()
	if c != nil {
		c.is = m.layout()
		m.carry(c)
	}
	for _, grip := range grips {
		if now, ok := c.point(grip); ok {
			return now.line - (grip.line - offset)
		}
	}
	i := slices.Index(m.parts, top)
	if it, ok := top.(*conversation.Item); ok && i < 0 && it.FoldedInto != nil {
		i, within, gap = slices.Index(m.parts, any(it.FoldedInto)), 0, false
	}
	switch {
	case i < 0:
		return at
	case gap:
		return m.nextStart(i) - 1
	}
	return min(m.starts[i]+within, m.ends[i]-1)
}

func (m *model) layout() layout { return layout{m.parts, m.partRows, m.starts, m.above} }

// A spinner tick or a key mustn't rebuild a long conversation, so the content is rebuilt only when what it shows changed.
func (m *model) changed() bool {
	key := drawn{revision: m.conv.Revision(), width: m.width, cell: m.styles.cell, titles: len(m.titles)}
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
	m.parts, m.partRows, m.starts, m.ends, m.placed = m.parts[:0], m.partRows[:0], m.starts[:0], m.ends[:0], m.placed[:0]
	m.above = 0
	line := 0
	var parts []any
	m.each(func(part any) { parts = append(parts, part) })
	for i, part := range parts {
		var text string
		var rows []row
		switch part := part.(type) {
		case working:
			rows = colored.single(colored.dim, workingFrames[0], "⠋", workingText)
			rows[0].kind = hiddenRow
			text = joined(rows)
			m.parts = append(m.parts, part)
		case *pendingSend:
			rows = pendingRows(m.styles, part, m.conv.Status() == conversation.Running, m.width)
			text = joined(rows)
			m.parts = append(m.parts, part)
		case *conversation.Item, firstCall:
			it := itemOf(part)
			title := m.titleOf(it)
			r, ok := m.renders[part]
			if !ok || r.version != it.Version || r.width != m.width || r.cell != m.styles.cell || r.title != title {
				if r == nil {
					r = &rendered{}
					m.renders[part] = r
				}
				r.version, r.width, r.cell, r.title = it.Version, m.width, m.styles.cell, title
				r.rows = m.styles.rows(it, m.width, &r.blocks, title)
				r.text = joined(r.rows)
			}
			text, rows = r.text, r.rows
			above, below := i > 0 && stacked(parts[i-1], part), i+1 < len(parts) && stacked(part, parts[i+1])
			if above {
				rows = rows[1:]
			}
			if below && it.Folded > 0 {
				rows = m.styles.openRun(rows, m.width)
			} else if below {
				rows = rows[:len(rows)-1]
			}
			if above || below {
				text = joined(rows)
			}
			m.parts = append(m.parts, part)
		}
		m.partRows = append(m.partRows, rows)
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
	}
	m.lines = strings.Split(b.String(), "\n")
	if len(m.parts) > 0 {
		m.lines = append(m.lines, "")
	}
}

func (m *model) paint(rebuilt bool) {
	now := painted{m.sel.pieces, m.above, m.below}
	if !rebuilt && now.above == m.painted.above && now.below == m.painted.below && slices.Equal(now.pieces, m.painted.pieces) {
		return
	}
	m.painted = now
	if content := strings.Join(m.highlight(m.lines), "\n") + strings.Repeat("\n", m.below); content != m.content {
		m.content = content
		m.view.SetContent(content)
	}
}

// Rewrapping changes line numbers, so a view scrolled up holds on to the entry at its top, and the line within it.
func (m *model) top() (part any, within int, gap bool) {
	offset := m.view.YOffset()
	if len(m.parts) == 0 {
		return nil, 0, false
	}
	i, within := m.layout().at(offset)
	if i < 0 {
		return m.parts[0], offset - m.starts[0], false
	}
	return m.parts[i], within, offset >= m.ends[i]
}

// A firstCall is the first call of an open run by itself, as its item is drawn as the run's line.
type firstCall struct{ run *conversation.Item }

// itemOf is what an item's part is drawn from, nil for the other parts.
func itemOf(part any) *conversation.Item {
	switch part := part.(type) {
	case *conversation.Item:
		return part
	case firstCall:
		call := *part.run
		call.Folded = 0
		return &call
	}
	return nil
}

// Calls in a run that isn't folded share one band, and those of an open run share it with the run's line: no blank line
// or edge is between them.
func stacked(a, b any) bool {
	if _, ok := b.(firstCall); ok {
		return true
	}
	above, _ := a.(*conversation.Item)
	it, ok := b.(*conversation.Item)
	if !ok || it.Kind != conversation.BashCall || it.Folded > 0 {
		return false
	}
	return it.FoldedInto != nil || above != nil && above.Kind == conversation.BashCall && above.Folded == 0
}

// runAt is the folded run whose line, with its edges, is at a line of the content, or nil.
func (m *model) runAt(line int) *conversation.Item {
	i, at := m.layout().at(line)
	if i < 0 || at >= len(m.partRows[i]) {
		return nil
	}
	if it, ok := m.parts[i].(*conversation.Item); ok && it.Folded > 0 {
		return it
	}
	return nil
}

// toggle opens or closes the folded run whose line is at a line of the content.
func (m *model) toggle(line int) {
	it := m.runAt(line)
	if it == nil {
		return
	}
	m.expanded[it] = !m.expanded[it]
	m.stay = m.expanded[it]
	m.atEnd = m.atEnd && !m.stay
	m.drawn = drawn{}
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
	items := m.conv.Items()
	for i, it := range items {
		at(i)
		if it.FoldedInto == nil {
			fn(it)
		}
		if m.expanded[it] {
			fn(firstCall{it})
			for _, call := range items[i+1 : i+it.Folded] {
				fn(call)
			}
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
	if it.Folded > 0 {
		return it.Totals.Ended < it.Folded
	}
	return it.Kind == conversation.BashCall && !it.Done
}

// The Working… row, the running commands and the messages being sent are drawn with the first frame, and turn in the
// drawn rows only, so a tick doesn't rebuild the conversation.
func (m *model) spinRows(view string) string {
	frame := m.spin.View()
	if frame == workingFrames[0] {
		return view
	}
	type turning struct {
		line int
		last bool
	}
	var spinners []turning
	for i, part := range m.parts {
		switch it := part.(type) {
		case working:
			spinners = append(spinners, turning{line: m.starts[i]})
		case *conversation.Item, firstCall:
			if isRunning(itemOf(part)) && m.conv.Status() == conversation.Running {
				at := slices.IndexFunc(m.partRows[i], func(r row) bool { return r.spins })
				spinners = append(spinners, turning{m.starts[i] + at, true})
			}
		case *pendingSend:
			// In the row above the bottom edge: its footer, or its only row.
			if isSending(it) {
				spinners = append(spinners, turning{line: m.ends[i] - 2})
			}
		}
	}
	if len(spinners) == 0 {
		return view
	}
	rows := strings.Split(view, "\n")
	for _, s := range spinners {
		row := s.line - m.view.YOffset()
		if row < 0 || row >= min(m.view.Height(), len(rows)) {
			continue
		}
		at := strings.Index(rows[row], workingFrames[0])
		// A call's description, before its spinner, may have the same character.
		if s.last {
			at = strings.LastIndex(rows[row], workingFrames[0])
		}
		if at >= 0 {
			rows[row] = rows[row][:at] + frame + rows[row][at+len(workingFrames[0]):]
		}
	}
	return strings.Join(rows, "\n")
}

func (m *model) plain() string {
	var parts []string
	m.each(func(part any) {
		switch part := part.(type) {
		case working:
			parts = append(parts, workingText)
		case *pendingSend:
			parts = append(parts, pendingLine(plain, part, false, 0))
		case *conversation.Item, firstCall:
			it := itemOf(part)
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
	// The pointer's shape follows it with no button held too.
	v.MouseMode = tea.MouseModeAllMotion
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

// The box's rows, the width of the window. The textarea is one column narrower, and the box's fill takes the rest.
func (m *model) box() []string {
	fill := lipgloss.NewStyle().Foreground(defaultTheme.box.fill).Render
	back := lipgloss.NewStyle().Background(defaultTheme.box.fill).Render
	faint := lipgloss.NewStyle().Foreground(defaultTheme.box.placeholder).Background(defaultTheme.box.fill).Render
	var rows []string
	if m.edges() > 0 {
		rows = append(rows, m.topEdge(fill))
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

// The top edge holds the label of a view scrolled up, so that it takes no row and covers no text.
func (m *model) topEdge(fill func(...string) string) string {
	text, fresh := m.scrollLabel(m.width - 4)
	if text == "" {
		return fill(strings.Repeat("▄", m.width))
	}
	paint := colored.status
	if fresh {
		paint = colored.warning
	}
	rest := m.width - ansi.StringWidth(text) - 2
	return fill(strings.Repeat("▄", rest/2)) + " " + paint(text) + " " + fill(strings.Repeat("▄", rest-rest/2))
}

func (m *model) scrollLabel(width int) (text string, fresh bool) {
	below := len(m.lines) - m.view.YOffset() - m.view.Height()
	if below <= 0 {
		return "", false
	}
	fresh = m.seen != m.conv.Revision()
	// With text in the input, End only moves the cursor.
	key := "End"
	if m.input.Value() != "" {
		key = "Ctrl-End"
	}
	more := fmt.Sprintf("%d more lines", below)
	if below == 1 {
		more = "1 more line"
	}
	forms := []string{"↓ " + more + dotSep + key, fmt.Sprintf("↓ %d%s%s", below, dotSep, key), fmt.Sprintf("↓ %d", below)}
	if fresh {
		forms = slices.Insert(forms, 0, "↓ new messages"+dotSep+more+dotSep+key)
	}
	for _, form := range forms {
		if ansi.StringWidth(form) <= width {
			return form, fresh
		}
	}
	return "", false
}

const barMargin = 1

func (m *model) barWidth() int { return max(0, m.width-2*barMargin) }

// The bottom row is plain text on the terminal's own background, a space in from each side.
func (m *model) statusRow() string {
	line := m.statusLine(m.barWidth())
	margin := strings.Repeat(" ", barMargin)
	return margin + line + strings.Repeat(" ", max(0, m.barWidth()-ansi.StringWidth(line))) + margin
}

func (m *model) killed() bool {
	return m.conv.Status() == conversation.Killed
}

func (m *model) archived() bool {
	return m.conv.Status() == conversation.Archived
}
