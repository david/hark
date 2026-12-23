package loop

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"hark/core"
	"hark/events"
	"hark/sessions"
)

const (
	checkpointOutput = 4 << 10
	checkpointLimit  = 400 << 10
	// leftOutSize is room for the line that says what a turn left out.
	leftOutSize = 100
)

const checkpointIntro = `This is your earlier conversation in this hark session. Your previous runtime
session was lost. Treat it as history, not a new request; the new messages
follow the checkpoint.`

const logSearch = `When you need an exact detail, search it, with
WORD replaced by a regular expression. These print only the matching lines, of
messages, and of commands and their output:
hark message read --session "$HARK_SESSION_ID" | jq -r '.[] | .role as $who | .text | split("\n")[] | select(test("WORD"; "i")) | "\($who): \(.)"'
hark events "$HARK_SESSION_ID" --type tool-call-requested,tool-call-completed | jq -r '.data | .command, .stdout, .stderr | strings | split("\n")[] | select(test("WORD"; "i"))'`

const compactionNote = `<conversation-compacted>
Your conversation before this point was compacted: you have a summary of it. The
full history is in hark's log. ` + logSearch + `
</conversation-compacted>`

const shortenedNote = `It was too long to repeat whole: what is left out or cut off is marked. All of it
is in hark's log. `

const catchUpIntro = `These are the turns that happened while your conversation was compacted, from
hark's log; the summary may already tell of a part of them. Treat them as
history, not a new request; the new messages follow.`

// Checkpoint is the session's history before the current turn as text, for a runtime session that starts empty.
func Checkpoint(ctx context.Context, store *core.EventStore, session events.SessionID, current events.TurnID) (string, error) {
	turns, err := renderedTurns(ctx, store, session, current, 0)
	return wrapTurns("conversation-checkpoint", checkpointIntro, logSearch, turns), err
}

// Briefing is what a compacted fork is told before its first messages: that it was compacted and how to search the full
// history, then the turns that started after the position the fork covers and before the current one, if any.
func Briefing(ctx context.Context, store *core.EventStore, session events.SessionID, current events.TurnID, after int64) (string, error) {
	turns, err := renderedTurns(ctx, store, session, current, after)
	if len(turns) == 0 {
		return compactionNote, err
	}
	return compactionNote + "\n\n" + wrapTurns("conversation-catch-up", catchUpIntro, "Search it as told above.", turns), err
}

func renderedTurns(ctx context.Context, store *core.EventStore, session events.SessionID, current events.TurnID, after int64) ([]*checkpointTurn, error) {
	history, err := sessions.HistoryOf(ctx, store, session)
	if err != nil {
		return nil, err
	}
	happened, err := history.Read(ctx, store,
		events.MessageReceived{}.Type(),
		events.TurnStarted{}.Type(),
		events.AssistantTextAppended{}.Type(),
		events.AssistantMessageCompleted{}.Type(),
		events.ToolCallRequested{}.Type(),
		events.ToolCallCompleted{}.Type(),
		events.TurnEnded{}.Type(),
	)
	if err != nil {
		return nil, err
	}
	return renderTurns(happened, current, after)
}

type itemKind int

const (
	messageItem itemKind = iota
	replyItem
	callItem
	noteItem
)

// checkpointItem is a line of a turn's history. short is what it is cut to when the history is too long; a call is left
// out instead, with its output.
type checkpointItem struct {
	kind        itemKind
	text, short string
	leftOut     bool
}

func (i *checkpointItem) set(text, short string) {
	i.text, i.short = text, short
}

// checkpointTurn's first item is its note, blank unless the runtime may never have received the turn's messages. others
// says that some of them weren't from the user.
type checkpointTurn struct {
	items  []*checkpointItem
	others bool
}

type unreceivedTurn struct {
	*checkpointTurn
	reason events.TurnEndReason
}

type reply struct {
	text      strings.Builder
	completed bool
	position  int64
	item      *checkpointItem
}

func renderTurns(history []core.StoredEvent, current events.TurnID, after int64) ([]*checkpointTurn, error) {
	received := map[events.MessageID]core.StoredEvent{}
	turns := map[events.TurnID]*checkpointTurn{}
	var order []*checkpointTurn
	replies := map[events.MessageID]*reply{}
	calls := map[events.ToolCallID]*checkpointItem{}
	var lost []unreceivedTurn
	add := func(turn events.TurnID, kind itemKind) *checkpointItem {
		t := turns[turn]
		if t == nil {
			return nil
		}
		item := &checkpointItem{kind: kind}
		t.items = append(t.items, item)
		return item
	}
	for _, stored := range history {
		switch stored.Type {
		case events.MessageReceived{}.Type():
			e, err := core.Decode[events.MessageReceived](stored.Data)
			if err != nil {
				return nil, err
			}
			received[e.MessageID] = stored
		case events.TurnStarted{}.Type():
			e, err := core.Decode[events.TurnStarted](stored.Data)
			if err != nil {
				return nil, err
			}
			if e.TurnID == current || stored.Position <= after {
				continue
			}
			t := &checkpointTurn{}
			turns[e.TurnID] = t
			order = append(order, t)
			add(e.TurnID, noteItem)
			for _, id := range e.MessageIDs.IDs() {
				message, ok := received[id]
				if !ok {
					continue
				}
				m, err := core.Decode[events.MessageReceived](message.Data)
				if err != nil {
					return nil, err
				}
				line := func(text string) string {
					return fmt.Sprintf("[message from %s] %s%s", m.From, text, imagesNote(m.Images))
				}
				t.others = t.others || m.From.String() != "user"
				add(e.TurnID, messageItem).set(line(m.Text.String()), line(clip(m.Text.String(), message.Position)))
			}
		case events.AssistantTextAppended{}.Type():
			e, err := core.Decode[events.AssistantTextAppended](stored.Data)
			if err != nil {
				return nil, err
			}
			r := replies[e.MessageID]
			if r == nil {
				item := add(e.TurnID, replyItem)
				if item == nil {
					continue
				}
				r = &reply{item: item, position: stored.Position}
				replies[e.MessageID] = r
			}
			r.text.WriteString(e.Text.String())
		case events.AssistantMessageCompleted{}.Type():
			e, err := core.Decode[events.AssistantMessageCompleted](stored.Data)
			if err != nil {
				return nil, err
			}
			if r := replies[e.MessageID]; r != nil {
				r.completed = true
			}
		case events.ToolCallRequested{}.Type():
			e, err := core.Decode[events.ToolCallRequested](stored.Data)
			if err != nil {
				return nil, err
			}
			if item := add(e.TurnID, callItem); item != nil {
				item.text = "[bash] $ " + e.Command.String() + callDetails(e)
				calls[e.ToolCallID] = item
			}
		case events.ToolCallCompleted{}.Type():
			e, err := core.Decode[events.ToolCallCompleted](stored.Data)
			if err != nil {
				return nil, err
			}
			if item := calls[e.ToolCallID]; item != nil {
				item.text += fmt.Sprintf("\n[exit %d] stdout: %s / stderr: %s", e.ExitCode.Int(),
					clip(e.Stdout.String(), stored.Position), clip(e.Stderr.String(), stored.Position))
			}
		case events.TurnEnded{}.Type():
			e, err := core.Decode[events.TurnEnded](stored.Data)
			if err != nil {
				return nil, err
			}
			t := turns[e.TurnID]
			if t == nil {
				continue
			}
			if e.Prompt == events.PromptUnconfirmed {
				lost = append(lost, unreceivedTurn{t, e.Reason})
				continue
			}
			// The runtime received this turn, and with it the lost ones before.
			for _, t := range lost {
				t.note(toldAgainNote(t.reason))
			}
			lost = nil
		}
	}
	for _, t := range lost {
		t.note(lostNote(t.reason, t.others))
	}
	for _, r := range replies {
		mark := "[assistant] "
		if !r.completed {
			mark = "[assistant, cut off] "
		}
		r.item.set(mark+r.text.String(), mark+clip(r.text.String(), r.position))
	}
	return order, nil
}

func (t *checkpointTurn) note(text string) {
	t.items[0].set("["+text+"]", "["+text+"]")
}

func (t *checkpointTurn) size() int {
	n := leftOutSize
	for _, item := range t.items {
		if !item.leftOut && item.text != "" {
			n += len(item.text) + 1
		}
	}
	return n
}

func (t *checkpointTurn) lastReply() *checkpointItem {
	for _, item := range slices.Backward(t.items) {
		if item.kind == replyItem {
			return item
		}
	}
	return nil
}

// render writes one mark for all the turn left out, where the first of it was.
func (t *checkpointTurn) render(b *strings.Builder) {
	var left [callItem + 1]int
	for _, item := range t.items {
		if item.leftOut {
			left[item.kind]++
		}
	}
	marked := false
	for _, item := range t.items {
		switch {
		case item.text == "":
		case !item.leftOut:
			b.WriteString(item.text + "\n")
		case !marked:
			fmt.Fprintf(b, "[left out from here on: %d commands with their output", left[callItem])
			if left[replyItem] > 0 {
				fmt.Fprintf(b, ", %d replies", left[replyItem])
			}
			b.WriteString("]\n")
			marked = true
		}
	}
}

// shorten makes the turns fit checkpointLimit, giving up what is needed least first, and the oldest of it first: the
// commands with their output, then the replies before a turn's last one, then all but the beginning of long messages
// and last replies. Only when the beginnings alone are too long does it leave out whole turns, as a text the model
// can't take would fail every turn from then on. It returns the turns left, and whether it changed any.
func shorten(turns []*checkpointTurn) ([]*checkpointTurn, bool) {
	size := 0
	for _, t := range turns {
		size += t.size()
	}
	if size <= checkpointLimit {
		return turns, false
	}
	leaveOut := func(unneeded func(item, lastReply *checkpointItem) bool) {
		for _, t := range turns {
			last := t.lastReply()
			for _, item := range t.items {
				if size > checkpointLimit && !item.leftOut && unneeded(item, last) {
					item.leftOut = true
					size -= len(item.text) + 1
				}
			}
		}
	}
	leaveOut(func(item, _ *checkpointItem) bool { return item.kind == callItem })
	leaveOut(func(item, last *checkpointItem) bool { return item.kind == replyItem && item != last })
	for _, t := range turns {
		for _, item := range t.items {
			if size > checkpointLimit && !item.leftOut {
				size -= len(item.text) - len(item.short)
				item.text = item.short
			}
		}
	}
	for len(turns) > 1 && size > checkpointLimit {
		size -= turns[0].size()
		turns = turns[1:]
	}
	return turns, true
}

// wrapTurns puts the turns in a tag, after the intro. When they had to be shortened it says so, and how to find the rest.
func wrapTurns(tag, intro, search string, turns []*checkpointTurn) string {
	if len(turns) == 0 {
		return ""
	}
	kept, shortened := shorten(turns)
	var b strings.Builder
	b.WriteString("<" + tag + ">\n" + intro + "\n")
	if shortened {
		b.WriteString(shortenedNote + search + "\n")
	}
	if dropped := len(turns) - len(kept); dropped > 0 {
		fmt.Fprintf(&b, "[left out: the %d oldest turns]\n", dropped)
	}
	for _, t := range kept {
		t.render(&b)
	}
	b.WriteString("</" + tag + ">")
	return b.String()
}

func callDetails(e events.ToolCallRequested) string {
	var details []string
	if env := e.Env.Vars(); len(env) > 0 {
		details = append(details, "env: "+strings.Join(slices.Sorted(maps.Keys(env)), ", "))
	}
	if stdin := e.Stdin.String(); stdin != "" {
		details = append(details, fmt.Sprintf("stdin: %d bytes", len(stdin)))
	}
	if len(details) == 0 {
		return ""
	}
	return "  (" + strings.Join(details, "; ") + ")"
}

func clip(output string, position int64) string {
	return clipTo(output, fmt.Sprintf("[truncated, see event %d]", position))
}

func clipTo(output, mark string) string {
	if len(output) <= checkpointOutput {
		return output
	}
	cut := checkpointOutput
	for cut > 0 && !utf8Start(output[cut]) {
		cut--
	}
	return output[:cut] + mark
}

func utf8Start(b byte) bool {
	return b&0xC0 != 0x80
}

// The checkpoint is text, so a message's images are named by their tags only.
func imagesNote(images events.ImageList) string {
	var tags []string
	for _, image := range images.Images() {
		tags = append(tags, fmt.Sprintf("[image %d]", image.Number.Int()))
	}
	if len(tags) == 0 {
		return ""
	}
	return " (attached, not shown here: " + strings.Join(tags, ", ") + ")"
}
