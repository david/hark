package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// holdClick clicks n times and keeps the button down.
func holdClick(t *testing.T, m *model, x, y, n int) {
	t.Helper()
	multiClick(t, m, x, y, n-1)
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func moveTo(m *model, x, y int) tea.Cmd {
	_, cmd := m.Update(tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
	return cmd
}

func checkSelected(t *testing.T, m *model, when, want string) {
	t.Helper()
	if m.sel.text != want {
		t.Errorf("%s: selected %q, want %q", when, m.sel.text, want)
	}
}

// A step moves the mouse to a place on the screen.
type step struct {
	x, y int
	want string
}

func checkSteps(t *testing.T, m *model, steps []step) {
	t.Helper()
	for i, s := range steps {
		moveTo(m, s.x, s.y)
		if m.sel.text != s.want {
			t.Errorf("step %d, to %d,%d: selected %q, want %q", i+1, s.x, s.y, m.sel.text, s.want)
		}
	}
}

func TestADragFromADoubleClickSelectsWholeWords(t *testing.T) {
	const text = "alpha beta (gamma) delta, epsilon"
	for name, steps := range map[string][]step{
		"forward, and back":  {{21, 0, "gamma) delta"}, {26, 0, "gamma) delta"}, {27, 0, "gamma) delta, epsilon"}, {39, 0, "gamma) delta, epsilon"}, {20, 0, "gamma) delta"}, {19, 0, "gamma"}, {15, 0, "gamma"}},
		"backward, and back": {{12, 0, "gamma"}, {11, 0, "gamma"}, {10, 0, "beta (gamma"}, {6, 0, "beta (gamma"}, {5, 0, "alpha beta (gamma"}, {6, 0, "beta (gamma"}, {11, 0, "gamma"}},
		"to the other side":  {{28, 0, "gamma) delta, epsilon"}, {8, 0, "beta (gamma"}, {21, 0, "gamma) delta"}},
		"below everything":   {{0, 9, "gamma) delta, epsilon"}},
	} {
		t.Run(name, func(t *testing.T) {
			m, copied := selecting(t, 40, nil)
			m.events(appended(1, text))
			holdClick(t, m, 15, 0, 2)
			checkSteps(t, m, steps)
			letGo(m)
			got := highlighted(m)
			copySelected(t, m)
			if want := []string{steps[len(steps)-1].want}; !slices.Equal(got, want) || !slices.Equal(*copied, want) {
				t.Errorf("highlighted %q and copied %q, want %q", got, *copied, want)
			}
		})
	}
}

func TestADragFromATripleOrQuadrupleClickAddsWholeWords(t *testing.T) {
	const prose = "Zero it. One two. Three four.\n\nFive six."
	const code = "```\nif x {\n  call(name)\n}\n```\n\nafter it"
	for _, c := range []struct {
		name, text, at string
		n              int
		steps          []step
	}{
		{"a sentence", prose, "two", 3, []step{
			{20, 0, "One two. Three"}, {26, 0, "One two. Three four."}, {23, 0, "One two. Three"}, {17, 0, "One two."}, {10, 0, "One two."},
			{6, 0, "it. One two."}, {1, 0, "Zero it. One two."}, {8, 0, "One two."},
		}},
		{"a paragraph", prose, "two", 4, []step{
			{2, 2, "Zero it. One two. Three four.\n\nFive"}, {6, 2, "Zero it. One two. Three four.\n\nFive six."}, {9, 1, "Zero it. One two. Three four."}, {1, 0, "Zero it. One two. Three four."},
		}},
		{"a line of code", code, "call", 3, []step{
			{1, 0, "if x {\n  call(name)"}, {3, 0, "x {\n  call(name)"}, {9, 1, "  call(name)"}, {0, 2, "  call(name)"}, {2, 4, "  call(name)\n}\n\nafter"},
		}},
		{"a code block", code, "call", 4, []step{
			{7, 4, "if x {\n  call(name)\n}\n\nafter it"}, {5, 4, "if x {\n  call(name)\n}\n\nafter"}, {0, 0, "if x {\n  call(name)\n}"},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := selecting(t, 40, nil)
			m.events(appended(1, c.text))
			x, y := find(t, m, c.at)
			shift := 0
			if c.text == code {
				at, _ := find(t, m, "if x")
				shift = at
			}
			holdClick(t, m, x, y, c.n)
			for i := range c.steps {
				if c.steps[i].y < 3 {
					c.steps[i].x += shift
				}
			}
			checkSteps(t, m, c.steps)
		})
	}
}

// A drag starts with a double-click on the word at "from" and ends "past" columns after the start of "to".
func TestADragByWordsTakesThePunctuationThatEndsASentence(t *testing.T) {
	for _, c := range []struct {
		text, from, to string
		past           int
		want           string
	}{
		{"blah, more words.", "blah", "words", 0, "blah, more words."},
		{"is it really so?!", "it", "so", 0, "it really so?!"},
		{"wait and see... then", "and", "see", 0, "and see..."},
		{"wait and see… then", "and", "see", 0, "and see…"},
		{"One two. Three four.", "One", "two", 0, "One two."},
		{"One two. Three four.", "four", "Three", 0, "Three four."},
		{"one two, three", "one", "two", 0, "one two"},
		{"one two: three", "one", "two", 0, "one two"},
		{"one two; three", "one", "two", 0, "one two"},
		{"one two - three", "one", "two", 0, "one two"},
		{"one two— three", "one", "two", 0, "one two"},
		{"see foo.go.", "foo", "foo", 6, "foo.go."},
		{"so blah--more words", "so", "blah", 0, "so blah"},
		{"so blah—more words", "so", "blah", 0, "so blah"},
	} {
		m, copied := selecting(t, 40, nil)
		m.events(appended(1, c.text))
		x, y := find(t, m, c.from)
		holdClick(t, m, x, y, 2)
		x, y = find(t, m, c.to)
		moveTo(m, x+c.past, y)
		letGo(m)
		got := highlighted(m)
		copySelected(t, m)
		if want := []string{c.want}; !slices.Equal(got, want) || !slices.Equal(*copied, want) {
			t.Errorf("%q from %q to %q: highlighted %q and copied %q, want %q", c.text, c.from, c.to, got, *copied, want)
		}
	}
}

func TestADragOntoPunctuationFromOneWordTakesItUntilItGoesBack(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	m.events(appended(1, "say yes?! now"))
	x, y := find(t, m, "yes")
	holdClick(t, m, x+1, y, 2)
	checkSelected(t, m, "double-clicked", "yes")
	checkSteps(t, m, []step{{x + 3, y, "yes?!"}, {x + 2, y, "yes"}, {x + 4, y, "yes?!"}, {x, y, "yes"}, {x + 6, y, "yes?! now"}, {x + 1, y, "yes"}})
}

func TestADragByWordsTakesPunctuationThatWrappedFromItsWord(t *testing.T) {
	const width = 20
	for length := width; length < 3*width; length++ {
		m, copied := selecting(t, width, nil)
		word := strings.Repeat("a", length)
		m.events(appended(1, "go "+word+". on"))
		rows := strings.Split(ansi.Strip(m.view.View()), "\n")
		if !slices.ContainsFunc(rows, func(row string) bool { return strings.HasPrefix(strings.TrimSpace(row), ".") }) {
			continue
		}
		x, y := find(t, m, "go")
		holdClick(t, m, x, y, 2)
		x, y = find(t, m, "aaa")
		moveTo(m, x, y)
		letGo(m)
		got := highlighted(m)
		copySelected(t, m)
		if want := []string{"go " + word + "."}; !slices.Equal(*copied, want) || got[len(got)-1] != "." {
			t.Errorf("highlighted %q and copied %q, want %q", got, *copied, want)
		}
		return
	}
	t.Fatal("set up: no full stop wraps away from its word")
}

func TestADragByWordsInATableCellTakesOnlyItsOwnFullStop(t *testing.T) {
	const word = "supercalifragilisticexpialidocious"
	wrapped := false
	for width := 24; width <= 60; width++ {
		m, copied := selecting(t, width, nil)
		m.events(appended(1, "| Name | Notes |\n|---|---|\n| "+strings.Repeat("one two ", 12)+" | go "+word+". |"))
		rows := strings.Split(ansi.Strip(m.view.View()), "\n")
		x, y := find(t, m, "supe")
		// The full stop is the last thing in its column, the right one.
		dot := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, ". ") || strings.Contains(row, ".│") })
		if dot < 0 {
			t.Fatalf("width %d: no full stop in\n%s", width, strings.Join(rows, "\n"))
		}
		at := ansi.StringWidth(rows[dot][:strings.LastIndex(rows[dot], ".")])
		wrapped = wrapped || strings.Contains(rows[dot], "│ .") && strings.ContainsAny(rows[dot], "etw")
		holdClick(t, m, x, y, 2)
		moveTo(m, at, dot)
		letGo(m)
		got := strings.Join(highlighted(m), "")
		copySelected(t, m)
		if want := []string{word + "."}; got != want[0] || !slices.Equal(*copied, want) {
			t.Errorf("width %d: highlighted %q and copied %q, want %q\n%s", width, got, *copied, want, strings.Join(rows, "\n"))
		}
	}
	if !wrapped {
		t.Error("set up: the full stop never wrapped from its word, next to other text")
	}
}

func TestADragFromAMultiClickQuotesWhatItHighlights(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	m.events(appended(1, "one two three four"))
	holdClick(t, m, 5, 0, 2)
	moveTo(m, 9, 0)
	if m.menu != nil {
		t.Error("the menu shows during the drag")
	}
	letGo(m)
	checkMenu(t, m, "released", true)
	if got, want := highlighted(m), []string{"two three"}; !slices.Equal(got, want) {
		t.Errorf("highlighted %q, want %q", got, want)
	}
	m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if got := m.input.Value(); !strings.Contains(got, "> two three\n") {
		t.Errorf("quoted %q", got)
	}
}

func TestASingleClicksDragStaysByCharacter(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	m.events(appended(1, "one two three"))
	holdClick(t, m, 6, 0, 1)
	checkSteps(t, m, []step{{10, 0, "wo th"}, {7, 0, "wo"}, {6, 0, ""}, {3, 0, "e tw"}})
}

func TestADragByWordsTakesAWrappedWordWhole(t *testing.T) {
	const url = "https://example.com/a/very/long/path"
	m, _ := selecting(t, 20, nil)
	m.events(appended(1, "see "+url+" now, then"))
	_, first := find(t, m, "https")
	x, last := find(t, m, "now")
	if last == first {
		t.Fatal("set up: it doesn't wrap")
	}
	holdClick(t, m, x, last, 2)
	checkSteps(t, m, []step{{1, last - 1, url + " now"}})
	letGo(m)
	m.clicks = clicks{}
	x, y := find(t, m, "see")
	holdClick(t, m, x, y, 2)
	checkSteps(t, m, []step{{8, first, "see " + url}})
}

func TestADragByWordsCrossesMessagesAndBlankRows(t *testing.T) {
	m, copied := selecting(t, 40, nil)
	m.events(fromSession(1, "m1", "its first words"), appended(2, "- reply here\n- 移動 する"))
	x, y := find(t, m, "first")
	holdClick(t, m, x+1, y, 2)
	rx, ry := find(t, m, "reply")
	wx, wy := find(t, m, "移動")
	checkSteps(t, m, []step{
		{rx + 1, ry, "first words\n\n· reply"}, {rx, ry - 1, "first words"}, {0, ry, "first words"},
		{wx + 1, wy, "first words\n\n· reply here\n· 移動"}, {wx + 6, wy, "first words\n\n· reply here\n· 移動 する"},
	})
	letGo(m)
	copySelected(t, m)
	if want := []string{"first words\n\n· reply here\n· 移動 する"}; !slices.Equal(*copied, want) {
		t.Errorf("copied %q, want %q", *copied, want)
	}
}

func TestADragByWordsFromNoWordBeginsAtTheNearest(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	m.events(appended(1, "one two three"))
	holdClick(t, m, 8, 0, 2)
	checkSelected(t, m, "a double-click on a space", "")
	checkSteps(t, m, []step{{10, 0, "three"}, {6, 0, "two"}, {2, 0, "one two"}, {8, 0, ""}})
}

func TestADragByWordsInATable(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	m.events(appended(1, "| a | b |\n|---|---|\n| one two | three four |\n| five | six |"))
	x, y := find(t, m, "two")
	holdClick(t, m, x, y, 2)
	three, _ := find(t, m, "three")
	moveTo(m, three-2, y)
	checkSelected(t, m, "between the cells", "two")
	moveTo(m, three+1, y)
	if text := m.sel.text; !strings.HasPrefix(text, "two") || !strings.HasSuffix(text, "three") {
		t.Errorf("in the next cell: selected %q", text)
	}
}

func TestADragByWordsHeldAtAnEdgeKeepsWholeWords(t *testing.T) {
	m, _ := selecting(t, 40, nil)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 14})
	m.events(appended(1, strings.TrimSpace(strings.Repeat("alpha beta gamma\n", 60))))
	m.view.SetYOffset(30)
	m.atEnd = false
	m.View()
	height := m.view.Height()
	for name, c := range map[string]struct {
		y           int
		first, last string
	}{"top": {0, "beta gamma\n", "\nalpha beta"}, "bottom": {height, "beta gamma\n", "\nalpha beta"}} {
		m.clicks = clicks{}
		holdClick(t, m, 7, 5, 2)
		if cmd := moveTo(m, 8, c.y); cmd == nil {
			t.Fatalf("%s: it doesn't scroll", name)
		}
		for range 5 {
			rows := strings.Count(m.sel.text, "\n")
			m.Update(dragTick(m.dragTicks))
			if strings.Count(m.sel.text, "\n") != rows+1 || !strings.HasPrefix(m.sel.text, c.first) || !strings.HasSuffix(m.sel.text, c.last) {
				t.Errorf("%s: selected %q", name, m.sel.text)
			}
		}
		moveTo(m, 8, 5)
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
		if !strings.HasPrefix(m.sel.text, "beta") || !strings.HasSuffix(m.sel.text, "beta") {
			t.Errorf("%s, then the wheel: selected %q", name, m.sel.text)
		}
		letGo(m)
	}
}

func TestADragByWordsGoesOnFromItsTextWhenTextArrives(t *testing.T) {
	m, _, f := talking(t, 0, 30, nil)
	f.text("a1", "one two three four")
	x, y := find(t, m, "three")
	holdClick(t, m, x, y, 2)
	moveTo(m, x-3, y)
	checkSelected(t, m, "dragged back", "two three")
	f.add("message-received.v1", `{"messageId":"m9","from":"user","text":"more"}`)
	f.text("a1", " five\\n\\nsix")
	checkSelected(t, m, "text arrived", "two three")
	x, y = find(t, m, "three")
	checkSteps(t, m, []step{{x + 7, y, "three four"}, {x, y, "three"}, {x - 6, y, "one two three"}})
}

func TestADragByWordsFollowsItsWordToTheNextRow(t *testing.T) {
	m, _, f := talking(t, 0, 30, nil)
	f.text("a1", "some words that nearly fill a row alp")
	x, y := find(t, m, "alp")
	holdClick(t, m, x, y, 2)
	moveTo(m, x-3, y)
	f.text("a1", "habetical")
	checkSelected(t, m, "wrapped", "row alp")
	x, y = find(t, m, "alp")
	checkSteps(t, m, []step{{x + 1, y, "alp"}, {x + 6, y, "alphabetical"}})
	x, y = find(t, m, "row")
	checkSteps(t, m, []step{{x + 1, y, "row alp"}})
}

func TestADragByWordsStaysOnItsTextWhenTheTextAboveShrinks(t *testing.T) {
	m, _, f := talking(t, 0, 40, nil)
	for i := range 9 {
		f.call(fmt.Sprintf("c%d", i), fmt.Sprintf("Command %d", i), 0)
	}
	x, y := find(t, m, "words")
	holdClick(t, m, x, y, 2)
	moveTo(m, x+7, y)
	f.text("a1", "Done.")
	if m.above == 0 {
		t.Fatal("set up: nothing was padded above")
	}
	checkSelected(t, m, "the commands folded", "words here")
	x, y = find(t, m, "words")
	checkSteps(t, m, []step{{x, y, "words"}, {x - 3, y, "queued words"}, {x + 7, y, "words here"}})
}

func TestADragStaysByWordsWhenWhatWasClickedChanges(t *testing.T) {
	m, _, f := talking(t, 0, 30, nil)
	f.text("a1", "one two **three four")
	x, y := find(t, m, "two")
	holdClick(t, m, x+1, y, 3)
	moveTo(m, x+25, y)
	f.text("a1", "** five")
	checkSelected(t, m, "the text changed", "")
	x, y = find(t, m, "three")
	checkSteps(t, m, []step{{x + 1, y, "two three"}, {x + 8, y, "two three four"}})
}

// Wherever the mouse goes, both ends are on whole words, what was clicked stays, and so does the word under the mouse.
func TestADragByWordsNeverCutsAWord(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 6))
	words := []string{"a", "word", "longer-word", "https://example.com/a/b-c/d", "移動する", "🚀", "(so)", "\"it", "end.", "supercalifragilistic", "-", "\n", "\n\n", "\n\n- ", "`code`"}
	extended := 0
	for range 300 {
		m, _ := selecting(t, 8+random.IntN(40), nil)
		texts := make([]string, 2)
		for i := range texts {
			texts[i] = "start"
			for range random.IntN(20) {
				texts[i] += " " + words[random.IntN(len(words))]
			}
		}
		m.events(fromSession(1, "m1", texts[0]), appended(2, texts[1]))
		m.View()
		y := random.IntN(min(len(m.lines), m.view.Height()))
		holdClick(t, m, random.IntN(m.width), y, 2+random.IntN(3))
		if !m.sel.shown() {
			continue
		}
		base := m.sel.base
		from, to := ends(base.pieces)
		for range 10 {
			moveTo(m, random.IntN(m.width), 1+random.IntN(m.view.Height()-2))
			if !m.sel.moved {
				continue
			}
			first, last := ends(m.sel.pieces)
			if from.before(first) || last.before(to) {
				t.Fatalf("%q lost %q", m.sel.text, base.text)
			}
			if first != from {
				extended++
				if start, _ := ends(m.clicked(first, 2)); start != first {
					t.Fatalf("%q begins within a word", m.sel.text)
				}
			}
			if last != to {
				extended++
				word := m.clicked(last, 2)
				if word == nil {
					if !strings.HasSuffix(m.sel.text, ".") {
						t.Fatalf("%q ends on no word", m.sel.text)
					}
				} else if _, end := ends(word); end != last {
					t.Fatalf("%q ends within a word", m.sel.text)
				}
			}
			head := m.point(m.sel.x, m.sel.y)
			if word := m.clicked(head, 2); word != nil {
				if start, end := ends(word); start.before(first) || last.before(end) {
					t.Fatalf("%q lacks %q, under the mouse", m.sel.text, textOf(word))
				}
			}
			for _, p := range m.sel.pieces {
				if shown := ansi.Strip(ansi.Cut(m.lines[p.line], p.left, p.right)); !strings.HasSuffix(p.text, shown) {
					t.Fatalf("it highlights %q for %q", shown, p.text)
				}
			}
		}
	}
	if extended < 500 {
		t.Errorf("only %d drags added words", extended)
	}
}
