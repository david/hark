package main

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	api "github.com/david/hark/hark-api"
)

const sampleReply = "## Plan\n\nI'll **check** the `config` first, then:\n\n1. read the file\n2. fix the [bug](https://example.com)\n\n```go\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```\n\n| name | value |\n|---|---|\n| a | 1 |\n| b | 2 |\n\nDone, with one line\nand another.\n"

func longSession(tb testing.TB, turns int) *model {
	m := newModel(tb.Context(), &fakeAPI{}, "hark-tui", api.Session{SessionID: "s1", Model: "opus"})
	e := &events{}
	for i := range turns {
		e.add("message-received.v1", fmt.Sprintf(`{"messageId":"m%d","from":"user","text":"message %d"}`, i, i))
		e.add("turn-started.v1", fmt.Sprintf(`{"messageIds":["m%d"]}`, i))
		e.add("assistant-text-appended.v1", fmt.Sprintf(`{"messageId":"a%d","text":%q}`, i, sampleReply))
		e.add("tool-call-requested.v1", fmt.Sprintf(`{"toolCallId":"c%d","command":"seq 1 8","description":"Count to 8"}`, i))
		e.add("tool-call-completed.v1", fmt.Sprintf(`{"toolCallId":"c%d","exitCode":0,"stdout":%q}`, i, strings.Repeat("output line\n", 8)))
		e.add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	}
	e.add("turn-started.v1", `{"messageIds":[]}`)
	for _, event := range e.list {
		m.conv.Apply(event)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	return m
}

func BenchmarkRedrawLongSession(b *testing.B) {
	m := longSession(b, 1000)
	for b.Loop() {
		m.Update(spinner.TickMsg{})
	}
}

func TestASpinnerTickOrAKeyDoesntRebuildTheConversation(t *testing.T) {
	m := longSession(t, 3)
	lines := &m.lines[0]
	m.Update(spinner.TickMsg{})
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if &m.lines[0] != lines {
		t.Error("the conversation was rebuilt")
	}
	m.events(received(1000, "m9", "more"))
	if &m.lines[0] == lines || !strings.Contains(m.content, "more") {
		t.Error("a new event didn't rebuild it")
	}
}

func BenchmarkAStreamingDelta(b *testing.B) {
	text := strings.Repeat(sampleReply+"\n", 40)
	for _, test := range []struct {
		name  string
		cache *blockCache
	}{{"last block", &blockCache{}}, {"whole reply", nil}} {
		b.Run(test.name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			delta := text
			for b.Loop() {
				delta += "x"
				colored.markdown(delta, 98, test.cache)
			}
		})
	}
}

func BenchmarkTickWithARunningCommand(b *testing.B) {
	m := longSession(b, 300)
	e := &events{position: 100000}
	m.events(e.add("tool-call-requested.v1", `{"toolCallId":"run","command":"sleep 900","description":"Wait"}`).list...)
	b.ReportAllocs()
	for b.Loop() {
		m.Update(m.spin.Tick())
		m.View()
	}
}

func BenchmarkADeltaInALongSession(b *testing.B) {
	for name, clicks := range map[string]int{"nothing selected": 0, "a word selected": 2, "all selected": -1} {
		b.Run(name, func(b *testing.B) {
			m := longSession(b, 1000)
			e := &events{position: 100000}
			for range clicks {
				press(m, 3, 20)
			}
			if clicks < 0 {
				m.sel.dragging = true
				m.take(m.between(point{}, point{len(m.lines), 0}))
			}
			for b.Loop() {
				e.list = nil
				m.events(e.add("assistant-text-appended.v1", `{"messageId":"new","text":"word "}`).list...)
			}
			if (clicks != 0) != m.sel.shown() {
				b.Fatal("the selection is gone, or there never was none")
			}
		})
	}
}
