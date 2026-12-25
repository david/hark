package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"hark/client/conversation"
)

func (f *feeder) turn(text string) {
	f.add("message-received.v1", `{"messageId":"m`+text+`","from":"user","text":"`+text+`"}`)
	f.add("turn-started.v1", `{"messageIds":["m`+text+`"]}`)
}

func (f *feeder) call(id, description string, exitCode ...int) {
	f.add("tool-call-requested.v1", `{"toolCallId":"`+id+`","description":"`+description+`"}`)
	if len(exitCode) > 0 {
		f.add("tool-call-completed.v1", fmt.Sprintf(`{"toolCallId":"%s","exitCode":%d}`, id, exitCode[0]))
	}
}

func (f *feeder) text(id, text string) {
	f.add("assistant-text-appended.v1", `{"messageId":"`+id+`","text":"`+text+`"}`)
}

func (f *feeder) end(reason string) {
	f.add("turn-ended.v1", `{"reason":"`+reason+`","errors":["boom"]}`)
}

func (m *model) shown() string {
	return trimRows(strings.Join(m.lines, "\n"))
}

func TestCallsInARunningRunStackWithoutBlankLines(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two", 1)
	f.call("c3", "Three")
	if want := "you: go\n\n ✓ One\n ✗ Two\n ⠋ Three\n\n ⠋ Working…\n"; m.shown() != want {
		t.Errorf("got %q, want %q", m.shown(), want)
	}
	if !strings.Contains(m.snapshot, "you: go\n✓ One\n✗ Two\n⠋ Three\nWorking…\nstatus: ") {
		t.Errorf("plain view:\n%s", m.snapshot)
	}
}

func TestARunFoldsIntoOneLineWhenTextFollowsItEvenIfACallFailed(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two", 1)
	f.call("c3", "Three", 0)
	f.text("a1", "done")
	if want := "you: go\n\n ≡ Ran 3 commands\n\n done\n\n ⠋ Working…\n"; m.shown() != want {
		t.Errorf("got %q, want %q", m.shown(), want)
	}
	if !strings.Contains(m.snapshot, "you: go\n≡ Ran 3 commands\n● done\n") {
		t.Errorf("plain view:\n%s", m.snapshot)
	}
}

func TestARunOfOneCallKeepsItsLineAndAnotherFoldsAtTheTurnsEnd(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two", 0)
	f.text("a1", "halfway")
	f.call("c3", "Three", 0)
	f.end("completed")
	if want := "you: go\n\n ≡ Ran 2 commands\n\n halfway\n\n ✓ Three\n\n · completed\n"; m.shown() != want {
		t.Errorf("got %q, want %q", m.shown(), want)
	}

	m = testModel(t, &fakeAPI{})
	f = &feeder{m: m}
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two", 0)
	f.end("completed")
	if want := "you: go\n\n ≡ Ran 2 commands\n\n · completed\n"; m.shown() != want {
		t.Errorf("a run before the turn's end: got %q, want %q", m.shown(), want)
	}
}

func TestATurnThatStopsInARunKeepsThatRunExpanded(t *testing.T) {
	for _, reason := range []string{"interrupted", "error"} {
		t.Run(reason, func(t *testing.T) {
			m := testModel(t, &fakeAPI{})
			f := &feeder{m: m}
			f.turn("go")
			f.call("c1", "One", 0)
			f.call("c2", "Two", 0)
			f.text("a1", "halfway")
			f.call("c3", "Three", 0)
			f.call("c4", "Four")
			f.end(reason)
			want := "you: go\n\n ≡ Ran 2 commands\n\n halfway\n\n ✓ Three\n ✗ Four\n\n"
			if got := m.shown(); !strings.HasPrefix(got, want) || strings.Contains(got, "Ran 2 commands\n\n halfway\n\n ≡") {
				t.Errorf("got %q, want it to start %q", got, want)
			}
			f.turn("again")
			if !strings.Contains(m.shown(), " ✓ Three\n ✗ Four\n") {
				t.Errorf("the next turn folded the stopped run:\n%s", m.shown())
			}
		})
	}
}

func TestAttachingShowsPastRunsFolded(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	e := (&events{}).
		add("message-received.v1", `{"messageId":"m1","from":"user","text":"go"}`).
		add("turn-started.v1", `{"messageIds":["m1"]}`)
	for i := range 4 {
		e.add("tool-call-requested.v1", fmt.Sprintf(`{"toolCallId":"c%d","description":"Call %d"}`, i, i))
		e.add("tool-call-completed.v1", fmt.Sprintf(`{"toolCallId":"c%d","exitCode":0}`, i))
	}
	e.add("assistant-text-appended.v1", `{"messageId":"a1","text":"done"}`).
		add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	m.events(e.list...)
	if want := "you: go\n\n ≡ Ran 4 commands\n\n done\n\n · completed\n"; m.shown() != want {
		t.Errorf("got %q, want %q", m.shown(), want)
	}
}

func TestAViewScrolledIntoARunHoldsOnToItsLineWhenItFolds(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 8})
	m.messages(1, 6)
	f := &feeder{m: m, e: events{position: 6}}
	f.add("turn-started.v1", `{"messageIds":["m6"]}`)
	for i := range 8 {
		f.call(fmt.Sprintf("c%d", i), fmt.Sprintf("Call %d", i), 0)
	}
	m.press("pgup")
	m.view.SetYOffset(m.starts[slices.IndexFunc(m.parts, func(p any) bool {
		it, ok := p.(*conversation.Item)
		return ok && it.Description == "Call 3"
	})])
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if m.topLine() != okGlyph+"  Call 3" {
		t.Fatalf("set up: the top line is %q", m.topLine())
	}
	f.text("a1", "done")
	if m.topLine() != foldedGlyph+"  Ran 8 commands" || m.view.AtBottom() {
		t.Errorf("after the fold, the top line is %q", m.topLine())
	}
}

func TestACopyAcrossStackedCallsHasNoBlankLines(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	var copied []string
	m.copier = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	f := &feeder{m: m}
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two", 0)
	f.call("c3", "Three")
	dragCopy(t, m, 0, 4, 20, 6)
	if want := []string{"One\nTwo\nThree"}; !slices.Equal(copied, want) {
		t.Errorf("copied %q, want %q", copied, want)
	}
}

func TestARunFoldsBeforeACompactionButNotBeforeAKill(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	f.turn("go")
	f.call("c1", "One", 0)
	f.call("c2", "Two", 0)
	f.add("session-compacted.v1", `{}`)
	f.call("c3", "Three", 0)
	f.call("c4", "Four")
	f.add("session-killed.v1", `{}`)
	if want := "you: go\n\n ≡ Ran 2 commands\n\n · context compacted\n\n ✓ Three\n ✗ Four\n\n · session killed by user\n"; m.shown() != want {
		t.Errorf("got %q, want %q", m.shown(), want)
	}
}
