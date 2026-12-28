package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/david/hark/hark-client/conversation"
)

type feeder struct {
	m *model
	e events
}

func (f *feeder) add(typ, data string) {
	f.e.add(typ, data)
	f.m.events(f.e.list[len(f.e.list)-1])
}

func (m *model) lastLines(n int) string {
	lines := m.lines[max(0, len(m.lines)-n):]
	return ansi.Strip(strings.Join(lines, "\n"))
}

func TestASentMessageShowsWorkingUntilTheReplyArrives(t *testing.T) {
	m := testModel(t, &fakeAPI{id: "m1"})
	m.Update(result(m.enter("hello")))
	if !strings.HasSuffix(m.snapshot, "you: hello (sending…)\nWorking…\nstatus: "+m.statusText()) {
		t.Fatalf("while sending:\n%s", m.snapshot)
	}
	f := &feeder{m: m}
	f.add("message-received.v1", `{"messageId":"m1","from":"user","text":"hello"}`)
	if got := m.lastLines(5); !strings.Contains(got, "█"+bandIcon+"  hello") || !strings.HasSuffix(got, "\n\n \uee06  Working…\n") {
		t.Fatalf("recorded: %q", got)
	}
	f.add("turn-started.v1", `{"messageIds":["m1"]}`)
	f.add("assistant-thinking-appended.v1", `{"messageId":"a1","text":"hmm"}`)
	if !strings.Contains(m.snapshot, "you: hello\nWorking…\nstatus: ") {
		t.Fatalf("thinking:\n%s", m.snapshot)
	}
	f.add("assistant-text-appended.v1", `{"messageId":"a1","text":"hi there"}`)
	if !strings.Contains(m.snapshot, "you: hello\n● hi there\nWorking…\nstatus: ") {
		t.Errorf("while the reply streams, Working… isn't below it:\n%s", m.snapshot)
	}
	f.add("turn-ended.v1", `{"reason":"completed","errors":[]}`)
	if !strings.Contains(m.snapshot, "● hi there\n· completed\nstatus: ") {
		t.Errorf("after the turn:\n%s", m.snapshot)
	}
}

func TestWorkingStaysPutWhileABashCallRuns(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	f.add("message-received.v1", `{"messageId":"m1","from":"user","text":"hello"}`)
	f.add("turn-started.v1", `{"messageIds":["m1"]}`)
	f.add("assistant-text-appended.v1", `{"messageId":"a1","text":"counting"}`)
	if got := m.lastLines(2); got != " "+workingFrames[0]+"  Working…\n" {
		t.Fatalf("before the call, the end is %q", got)
	}
	f.add("tool-call-requested.v1", `{"toolCallId":"c1","description":"Count"}`)
	running := m.lastLines(4)
	if want := " " + runningGlyph + "  Count\n\n " + workingFrames[0] + "  Working…\n"; running != want {
		t.Fatalf("while the call runs, the end is %q, want %q", running, want)
	}
	if !strings.Contains(m.snapshot, "⠋ Count\nWorking…\nstatus: ") {
		t.Errorf("plain view while the call runs:\n%s", m.snapshot)
	}
	f.add("message-received.v1", `{"messageId":"m2","from":"user","text":"more"}`)
	if !strings.Contains(m.snapshot, "⠋ Count\nWorking…\nyou: more (queued)\nstatus: ") {
		t.Errorf("a queued message isn't below Working…:\n%s", m.snapshot)
	}
	before := trimRows(m.View().Content)
	f.add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0,"stdout":"","stderr":""}`)
	after := trimRows(m.View().Content)
	if want := strings.Replace(before, "⠋ Count", "✓ Count", 1); after != want {
		t.Errorf("the call's end changed more than its marker:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	f.add("turn-ended.v1", `{"reason":"interrupted","errors":[]}`)
	if strings.Contains(m.snapshot, "Working") {
		t.Errorf("after an interrupted turn:\n%s", m.snapshot)
	}
}

func TestAFailedSendClearsWorking(t *testing.T) {
	m := testModel(t, &fakeAPI{err: errors.New("boom")})
	m.Update(result(m.enter("hello")))
	if strings.Contains(m.snapshot, "Working") {
		t.Errorf("got:\n%s", m.snapshot)
	}
}

func TestAttachingToATurnWaitingOnTheLLMShowsWorking(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	e := (&events{}).
		add("message-received.v1", `{"messageId":"m1","from":"user","text":"hello"}`).
		add("turn-started.v1", `{"messageIds":["m1"]}`).
		add("tool-call-requested.v1", `{"toolCallId":"c1","description":"Count"}`).
		add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0,"stdout":"","stderr":""}`)
	m.events(e.list...)
	if !strings.Contains(m.snapshot, "✓ Count\nWorking…\nstatus: ") {
		t.Errorf("got:\n%s", m.snapshot)
	}
}

func TestTheWorkingRowTurnsWhileTheMarkersAndTheStatusBarStayStill(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	f := &feeder{m: m}
	f.add("message-received.v1", `{"messageId":"m1","from":"user","text":"hello"}`)
	f.add("turn-started.v1", `{"messageIds":["m1"]}`)
	f.add("tool-call-requested.v1", `{"toolCallId":"c1","description":"Count"}`)
	f.add("tool-call-completed.v1", `{"toolCallId":"c1","exitCode":0}`)
	if !m.working() {
		t.Fatal("the spinner doesn't tick while Working… shows")
	}
	before := ansi.Strip(m.View().Content)
	if !strings.Contains(before, workingFrames[0]+"  Working…") {
		t.Fatalf("the Working… row doesn't start on the first frame:\n%s", before)
	}
	content := m.content
	_, cmd := m.Update(m.spin.Tick())
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, workingFrames[1]+"  Working…") || strings.Contains(view, workingFrames[0]) || cmd == nil {
		t.Errorf("the Working… row doesn't turn to the next frame, or the tick stops:\n%s", view)
	}
	if !strings.Contains(view, okGlyph+"  Count") {
		t.Errorf("the call's marker changed:\n%s", view)
	}
	if status := view[strings.LastIndex(view, "\n")+1:]; strings.ContainsAny(status, strings.Join(workingFrames, "")) || strings.Contains(status, "running") {
		t.Errorf("the status bar shows a spinner or the state: %q", status)
	}
	if m.content != content {
		t.Error("the tick rebuilt the conversation")
	}
	f.add("tool-call-requested.v1", `{"toolCallId":"c2","description":"Count again"}`)
	view = ansi.Strip(m.View().Content)
	if !m.working() || !strings.Contains(view, "Working…") || !strings.Contains(view, workingFrames[1]+"  Count again") && !strings.Contains(view, runningGlyph+"  Count again") {
		t.Errorf("a running call stops the spinner or hides Working…:\n%s", view)
	}
	content = m.content
	for range 2 {
		_, cmd = m.Update(m.spin.Tick())
		if cmd == nil {
			t.Fatal("the tick stops while a command runs")
		}
	}
	view = ansi.Strip(m.View().Content)
	if !strings.Contains(view, workingFrames[3]+"  Count again") || !strings.Contains(view, workingFrames[3]+"  Working…") || !strings.Contains(view, okGlyph+"  Count") {
		t.Errorf("the running call doesn't turn, or the finished one changed:\n%s", view)
	}
	if m.content != content {
		t.Error("the tick rebuilt the conversation for a running command")
	}
	f.add("tool-call-requested.v1", `{"toolCallId":"c3","description":"And another"}`)
	_, cmd = m.Update(m.spin.Tick())
	view = ansi.Strip(m.View().Content)
	if cmd == nil || !strings.Contains(view, workingFrames[4]+"  Count again") || !strings.Contains(view, workingFrames[4]+"  And another") {
		t.Errorf("several running commands don't all turn:\n%s", view)
	}
	f.add("tool-call-completed.v1", `{"toolCallId":"c2","exitCode":0}`)
	f.add("tool-call-completed.v1", `{"toolCallId":"c3","exitCode":1}`)
	view = ansi.Strip(m.View().Content)
	if !m.working() || !strings.Contains(view, "Working…") || !strings.Contains(view, failGlyph+"  And another") {
		t.Errorf("Working… went away after the commands:\n%s", view)
	}
	if _, cmd = m.Update(m.spin.Tick()); cmd == nil {
		t.Error("the tick stopped between a command and Working…")
	}
	f.add("turn-ended.v1", `{"reason":"completed"}`)
	if m.working() {
		t.Error("the spinner still runs after the turn ended")
	}
	if _, cmd = m.Update(m.spin.Tick()); cmd != nil {
		t.Error("the tick goes on with nothing to animate")
	}
}

// ticks reports whether cmd, or a command it batches, produces a spinner tick. Each runs in its own goroutine, as the
// stream's next command blocks.
func ticks(cmd tea.Cmd) bool {
	found := make(chan struct{}, 1)
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		go func() {
			switch msg := c().(type) {
			case tea.BatchMsg:
				for _, sub := range msg {
					if sub != nil {
						run(sub)
					}
				}
			case spinner.TickMsg:
				select {
				case found <- struct{}{}:
				default:
				}
			}
		}()
	}
	if cmd != nil {
		run(cmd)
	}
	select {
	case <-found:
		return true
	case <-time.After(time.Second):
		return false
	}
}

func TestARunningCommandScrolledBelowTheViewDoesntTurnTheInput(t *testing.T) {
	m := longSession(t, 30)
	e := &events{position: 100000}
	m.events(e.add("tool-call-requested.v1", `{"toolCallId":"run","command":"sleep 900","description":"Wait"}`).list...)
	run := slices.IndexFunc(m.parts, func(p any) bool { it, ok := p.(*conversation.Item); return ok && isRunning(it) })
	m.view.SetYOffset(m.starts[run] - m.view.Height() - 1)
	m.input.SetValue(workingFrames[0] + " typed")
	m.stale = true
	m.spin, _ = m.spin.Update(m.spin.Tick())
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, workingFrames[0]+" typed") {
		t.Errorf("the input's text turned:\n%s", view)
	}
}
