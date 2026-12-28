package loop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-server/internal/events"
	"github.com/david/hark/hark-server/internal/messages/send_message"
	"github.com/david/hark/hark-server/internal/turns/start_turn"
)

// lostNote tells the model whether to act on the messages of a turn it may never have received. One that was stopped is
// off; one that a fault ended was cancelled by nobody. others says that some of its messages tell news
// rather than ask for something.
func lostNote(reason events.TurnEndReason, others bool) string {
	note := "This turn failed before you answered; nobody cancelled it. Its requests still stand unless the new messages say otherwise."
	if reason == events.TurnInterrupted {
		note = "This turn was stopped before you answered. Don't carry out its requests unless the new messages ask for it."
	}
	if others {
		note += " Notices about changed files, skills or other sessions still hold."
	}
	return note
}

// tellsNews is whether a sender's messages may be notices. A schedule's are requests, like the user's.
func tellsNews(from events.Sender) bool {
	return from.String() != "user" && !from.IsSchedule()
}

// toldAgainNote is for a lost turn in a history that goes on: what became of its messages is told by the later turns.
func toldAgainNote(reason events.TurnEndReason) string {
	how := "failed"
	if reason == events.TurnInterrupted {
		how = "was stopped"
	}
	return "This turn " + how + " before you answered; a later turn gave you its messages again."
}

// missedTurns is what the runtime may never have received, for it to tell the model before the new messages: all of it,
// but for what would fill the model's context or make the message too big, and then the text says how to read the rest.
func (m *Manager) missedTurns(w *worker, lost []start_turn.Turn, added []protocol.InputMessage) []protocol.MissedTurn {
	room := send_message.MaxMessageImageBytes
	for _, message := range added {
		for _, image := range message.Images {
			room -= len(image.Data)
		}
	}
	missed := make([]protocol.MissedTurn, len(lost))
	texts := make([]*checkpointTurn, len(lost))
	for i, turn := range slices.Backward(lost) {
		others := slices.ContainsFunc(turn.Messages, func(m events.MessageReceived) bool { return tellsNews(m.From) })
		missed[i] = protocol.MissedTurn{Number: turn.Number, Note: lostNote(turn.Reason, others), Messages: make([]protocol.InputMessage, len(turn.Messages))}
		texts[i] = &checkpointTurn{items: make([]*checkpointItem, len(turn.Messages))}
		for j, message := range slices.Backward(turn.Messages) {
			images, note := m.missedImages(w, message.Images, &room)
			missed[i].Messages[j] = protocol.InputMessage{MessageID: message.MessageID.String(), From: message.From.String(), Images: images}
			text := message.Text.String()
			short := clipTo(text, fmt.Sprintf("\n[cut off here; read all of it with: hark message read --session \"$HARK_SESSION_ID\" | jq -r '.[] | select(.messageId == \"%s\") | .text']", message.MessageID))
			texts[i].items[j] = &checkpointItem{kind: messageItem, text: text + note, short: short + note}
		}
	}
	kept, _ := shorten(texts, checkpointLimit)
	dropped := len(texts) - len(kept)
	for i, turn := range kept {
		for j, item := range turn.items {
			missed[dropped+i].Messages[j].Text = item.text
		}
	}
	if dropped == 0 {
		return missed
	}
	return append([]protocol.MissedTurn{{
		Number: lost[dropped-1].Number,
		Note:   fmt.Sprintf("The %d oldest of these turns are left out, as they were too long. Read them with: hark message read --session \"$HARK_SESSION_ID\"", dropped),
	}}, missed[dropped:]...)
}

// missedImages loads a message's images, the last first, while there is room. One that is left out, or can't be loaded,
// is named with how to get it: it must not fail the turn.
func (m *Manager) missedImages(w *worker, refs events.ImageList, room *int) ([]protocol.InputImage, string) {
	var images []protocol.InputImage
	var left []string
	for _, ref := range slices.Backward(refs.Images()) {
		size := int(ref.Size.Int())
		if size <= *room {
			image, err := m.cfg.Store.Image(w.ctx, ref.ID.String())
			if err == nil {
				*room -= size
				images = append(images, protocol.InputImage{Number: ref.Number.Int(), MediaType: image.MediaType, Data: image.Data})
				continue
			}
			m.cfg.Log.Warn("loading an image of a lost message failed", "session", w.sessionID, "image", ref.ID, "err", err)
		}
		left = append(left, fmt.Sprintf("\n[not shown here: [image %d]; save it with: curl -sf --unix-socket \"$HARK_SERVER\" -o image http://hark/images/%s]", ref.Number.Int(), ref.ID))
	}
	slices.Reverse(images)
	slices.Reverse(left)
	return images, strings.Join(left, "")
}
