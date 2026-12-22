package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestABlankLineFollowsTheLastTurnsEnd(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 9})
	f := &feeder{m: m}
	for _, text := range []string{"one", "two", "three", "four"} {
		f.add("message-received.v1", `{"messageId":"m1","from":"user","text":"`+text+`"}`)
	}
	f.add("turn-started.v1", `{"messageIds":["m1"]}`)
	f.add("assistant-text-appended.v1", `{"messageId":"a1","text":"done"}`)
	f.add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	if rows := trimRows(m.view.View()); !strings.HasSuffix(rows, " done\n\n · completed\n") {
		t.Errorf("no blank row below the turn's end:\n%s", rows)
	}
}

func TestABlankLineFollowsTheLastItemWhateverItIs(t *testing.T) {
	callRuns := func(f *feeder) {
		f.add("message-received.v1", `{"messageId":"m1","from":"user","text":"hello"}`)
		f.add("turn-started.v1", `{"messageIds":["m1"]}`)
		f.add("tool-call-requested.v1", `{"toolCallId":"c1","description":"Count"}`)
	}
	cases := []struct {
		name, last string
		setup      func(m *model, f *feeder)
	}{
		{"queued message", "queued", func(m *model, f *feeder) {
			callRuns(f)
			f.add("message-received.v1", `{"messageId":"m2","from":"user","text":"more"}`)
		}},
		{"turn end", " \uf11e  completed", func(m *model, f *feeder) {
			callRuns(f)
			f.add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
		}},
		{"sending", "sending", func(m *model, f *feeder) {
			callRuns(f)
			m.api.(*fakeAPI).id = "m2"
			m.enter("more")
		}},
		{"not sent", "not sent", func(m *model, f *feeder) {
			callRuns(f)
			m.api.(*fakeAPI).err = errors.New("boom")
			m.Update(result(m.enter("more")))
		}},
		{"working", " \uee06  Working…", func(m *model, f *feeder) {
			f.add("message-received.v1", `{"messageId":"m1","from":"user","text":"hello"}`)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := testModel(t, &fakeAPI{})
			c.setup(m, &feeder{m: m})
			band := map[string]string{"queued": "more ", "sending": "more ", "not sent": "more "}[c.last]
			if band != "" {
				if got := m.lastLines(6); !strings.Contains(got, "█"+band) || !strings.Contains(got, "█"+bandIcon) && !strings.Contains(got, "█"+workingFrames[0]) || !strings.HasSuffix(got, "\n"+strings.Repeat("▀", m.width)+"\n") {
					t.Errorf("the end is %q, want a band with %q and one blank line", got, band)
				}
				return
			}
			if got, want := m.lastLines(3), "\n"+c.last+"\n"; !strings.HasSuffix(got, want) || len(m.lines) < 3 {
				t.Errorf("the end is %q, want %q and one blank line", got, c.last)
			}
		})
	}
}

func TestACopyPastTheLastItemTakesOnlyTheBlankLine(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	f := &feeder{m: m}
	f.add("message-received.v1", `{"messageId":"m1","from":"user","text":"alpha"}`)
	f.add("turn-started.v1", `{"messageIds":["m1"]}`)
	f.add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	drag(t, m, 0, 0, 20, 10)
	if want := []string{"alpha\n\ncompleted\n"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
}
