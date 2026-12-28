package main

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/david/hark/hark-client/conversation"
)

const noticeIcon = ""

// The label hark gives each notice's message (hark-server's loop/notify.go).
const noticeClient = "notify"

type childNotice struct {
	sentence string
	errors   []string
	spent    conversation.Metrics
}

// A parent subscribed to a child's events gets each as a message from the child whose text is the event's notice as
// JSON (hark-server's events/notice.go), labelled notify. Only such a message is a notice, so one a session wrote in the same shape
// shows as written. Fields this doesn't know are ignored, so a newer server's notice is still drawn as one. title is
// the sender's, or "" when the TUI couldn't learn it, which leaves the subagent unnamed.
func notice(it *conversation.Item, title string) (childNotice, bool) {
	if !strings.HasPrefix(it.From, "session:") || it.Client != noticeClient {
		return childNotice{}, false
	}
	var n struct {
		Type       string          `json:"type"`
		Reason     string          `json:"reason"`
		Errors     *[]string       `json:"errors"`
		By         string          `json:"by"`
		DurationMs json.RawMessage `json:"durationMs"`
		Tokens     json.RawMessage `json:"tokens"`
	}
	if json.Unmarshal([]byte(it.Text), &n) != nil {
		return childNotice{}, false
	}
	subagent := "Subagent"
	if title != "" {
		subagent = `Subagent "` + title + `"`
	}
	switch n.Type {
	case "turn-ended.v1":
		if n.Errors == nil {
			return childNotice{}, false
		}
		ended := childNotice{spent: spent(n.DurationMs, n.Tokens)}
		switch n.Reason {
		case "completed":
			ended.sentence = subagent + " turn finished"
			if title == "" {
				ended.sentence = "Subagent finished its turn"
			}
		case "interrupted":
			ended.sentence = subagent + " turn interrupted"
			if title == "" {
				ended.sentence = "Subagent's turn was interrupted"
			}
		case "error":
			ended.sentence, ended.errors = subagent+" turn failed", *n.Errors
			if title == "" {
				ended.sentence = "Subagent's turn failed"
			}
		default:
			return childNotice{}, false
		}
		return ended, true
	case "session-killed.v1", "session-archived.v1":
		if n.By == "" {
			return childNotice{}, false
		}
		verb := "was killed"
		if n.Type == "session-archived.v1" {
			verb = "was archived"
		}
		return childNotice{sentence: subagent + " " + verb + " by " + conversation.Sender(n.By)}, true
	}
	return childNotice{}, false
}

// What a turn-end notice says the turn took. A value that is missing, or "none", stays unknown.
func spent(duration, tokens json.RawMessage) (m conversation.Metrics) {
	var ms int64
	if json.Unmarshal(duration, &ms) == nil {
		m.Elapsed = time.Duration(ms) * time.Millisecond
	}
	var t struct{ In, Out *int64 }
	if json.Unmarshal(tokens, &t) == nil && t.In != nil && t.Out != nil {
		m.In, m.Out = *t.In, *t.Out
	}
	return m
}

// What a message from another session or a schedule says: the sender's name, which a copy leaves out and a notice doesn't have, the
// text, and why a subagent's turn failed.
func senderWords(it *conversation.Item, title string) (sender, text, why string) {
	if n, ok := notice(it, title); ok {
		return "", n.sentence, strings.Join(n.errors, "; ")
	}
	return senderName(it.From, title), it.Text, ""
}

// Unlike conversation.Sender, this starts a message, so it is capitalised and names a session by its title.
func senderName(from, title string) string {
	if name, why, ok := conversation.Schedule(from); ok {
		return "Schedule " + name + ": " + why
	}
	id, ok := strings.CutPrefix(from, "session:")
	switch {
	case !ok:
		return conversation.Sender(from)
	case title != "":
		return `Session "` + title + `"`
	}
	return "Session " + id
}

// senderText is a message from another session or a schedule in one piece, as the plain style shows it.
func senderText(it *conversation.Item, title string) string {
	sender, text, why := senderWords(it, title)
	if sender != "" {
		text = sender + ": " + text
	}
	if why != "" {
		text += ": " + why
	}
	if it.Queued {
		text += " (queued)"
	}
	return text
}

func userText(it *conversation.Item) string {
	if it.Queued {
		return it.Text + " (queued)"
	}
	return it.Text
}
