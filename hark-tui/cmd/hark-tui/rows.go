package main

import (
	"slices"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type rowKind int

const (
	blankRow rowKind = iota
	hiddenRow
	proseRow
	lineRow
)

// A row is one drawn row and what a copy needs to know about it, so that the highlight and the copy come from the same
// facts. The zero row is an empty line of its own.
type row struct {
	text string
	kind rowKind
	// first starts a block: a paragraph, a list item, a code block.
	first bool
	// soft continues the row before, where wrapping took gap out of the text.
	soft bool
	gap  string
	// left is where a drag starts copying; start is where the block's own text starts, after its marker and indents.
	left, start int
	// margin is how many columns at the end aren't its text: a band's padding and edge, and the … of a cut row.
	margin int
	// code is a line of a code block.
	code bool
	// spins is whether the last spinner frame in the row turns: a running call's.
	spins bool
	// A table's row has its columns, as each cell wraps on its own.
	columns []column
}

// A column is one row of a table's cell: where it is, past the row's start, which of the cell's rows it is, counted
// from 1, or 0 below the last, and the gap wrapping left before it.
type column struct {
	from, to, nth int
	gap           string
}

type cell struct {
	text             string
	line, col, width int
}

func (c cell) within(left, right int) bool { return c.col < right && c.col+max(1, c.width) > left }

func texts(rows []row) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.text
	}
	return out
}

func joined(rows []row) string { return strings.Join(texts(rows), "\n") }

func (r row) separator() string {
	if r.soft {
		return r.gap
	}
	return "\n"
}

func (r row) indented(prefix string) row {
	n := ansi.StringWidth(prefix)
	r.text = prefix + r.text
	r.start += n
	r.left = 0
	if r.soft {
		r.left = r.start
	}
	return r
}

func (r row) shifted(n int) row {
	r.left += n
	r.start += n
	return r
}

func (r row) cells(line, from int) []cell {
	if r.kind == hiddenRow {
		return nil
	}
	text := ansi.Strip(r.text)
	text = ansi.Truncate(text, max(0, ansi.StringWidth(text)-r.margin), "")
	text = strings.TrimRight(text, " \t\r")
	var out []cell
	for col := 0; text != ""; {
		cluster, width := ansi.FirstGraphemeCluster(text, ansi.GraphemeWidth)
		if cluster == "" {
			break
		}
		if cluster == "\t" {
			width = tabWidth
		}
		if col >= from {
			out = append(out, cell{text: cluster, line: line, col: col, width: width})
		}
		col += width
		text = text[len(cluster):]
	}
	return out
}

// A part is a row of wrapped text, with where it is in the text, less its trailing spaces.
type part struct {
	text     string
	soft     bool
	from, to int
}

// wrapParts wraps each line of the text on its own, so that the line breaks in it and those wrapping adds can't be
// taken for each other. breakLine breaks one line, and drops at most spaces where it does.
func wrapParts(text string, breakLine func(string) string) []part {
	var out []part
	at := 0
	for line := range strings.SplitSeq(text, "\n") {
		plain := unstyled(line)
		first, pos := len(out), 0
		for broken := range strings.SplitSeq(breakLine(line), "\n") {
			shown := unstyled(broken)
			for pos < len(plain) && !strings.HasPrefix(plain[pos:], shown) {
				_, n := utf8.DecodeRuneInString(plain[pos:])
				pos += n
			}
			end := min(len(plain), pos+len(shown))
			trimmed := pos + len(strings.TrimRight(plain[pos:end], " "))
			out = append(out, part{broken, len(out) > first, at + pos, at + trimmed})
			pos = end
		}
		at += len(plain) + 1
	}
	return out
}

// unstyled strips each line on its own, as wrapParts does: a code left unfinished on one would take the line break and
// what follows with it, and offsets in the two would differ.
func unstyled(text string) string {
	if strings.IndexByte(text, '\x1b') < 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	for i := range lines {
		lines[i] = ansi.Strip(lines[i])
	}
	return strings.Join(lines, "\n")
}

func wrapped(text string, width int, kind rowKind) []row {
	return rowsOf(text, wrapParts(text, func(line string) string { return wrap(line, width) }), kind)
}

func rowsOf(text string, parts []part, kind rowKind) []row {
	rows := make([]row, len(parts))
	plain := ""
	for i, p := range parts {
		rows[i] = row{text: p.text, kind: kind, first: i == 0}
		if p.soft {
			if plain == "" {
				plain = unstyled(text)
			}
			rows[i].soft, rows[i].gap = true, plain[parts[i-1].to:p.from]
		}
	}
	return rows
}

// literalRows is a text as a band's rows, drawn as it is.
func literalRows(text string, width int, kind rowKind) []row {
	return wrapped(strings.ReplaceAll(text, "\t", "    "), bandInner(width), kind)
}

// broken wraps a row that is too wide, as nesting alone can be in a narrow window.
func (r row) broken(width int) []row {
	parts := wrapParts(r.text, func(line string) string { return lipgloss.Wrap(line, width, "") })
	out := rowsOf(r.text, parts, r.kind)
	r.text = out[0].text
	out[0] = r
	for i := range out {
		out[i].code = r.code
	}
	return out
}

// cutRows keeps errors to three rows, the third ending in …, because they matter less than the replies they'd push off
// the screen.
func cutRows(rows []row, width int) []row {
	if len(rows) <= errorLines {
		return rows
	}
	out := slices.Clone(rows[:errorLines])
	last := &out[errorLines-1]
	shown := ansi.Truncate(last.text, bandInner(width)-1, "")
	last.text = shown + "…"
	if strings.Contains(shown, "\x1b") {
		last.text = shown + ansi.ResetStyle + "…"
	}
	last.margin = 1
	return out
}
