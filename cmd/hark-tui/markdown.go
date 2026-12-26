package main

import (
	"bytes"
	"io"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"
	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	gtext "github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const (
	tabWidth  = 4
	codeShift = 2
	minColumn = 6
)

var markdownParser = goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()

// Every line of a message shows: a line of "---" or "===" under text is no heading, and one such as
// "[image 1]: broken" is no link reference definition, either of which would hide it.
var messageParser = goldmark.New(goldmark.WithParser(parser.NewParser(
	parser.WithBlockParsers(
		util.Prioritized(parser.NewThematicBreakParser(), 200),
		util.Prioritized(parser.NewListParser(), 300),
		util.Prioritized(parser.NewListItemParser(), 400),
		util.Prioritized(parser.NewCodeBlockParser(), 500),
		util.Prioritized(parser.NewATXHeadingParser(), 600),
		util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
		util.Prioritized(parser.NewBlockquoteParser(), 800),
		util.Prioritized(parser.NewHTMLBlockParser(), 900),
		util.Prioritized(parser.NewParagraphParser(), 1000),
	),
	parser.WithInlineParsers(parser.DefaultInlineParsers()...),
)), goldmark.WithExtensions(extension.GFM)).Parser()

type markdown struct {
	ansi  bool
	src   []byte
	theme *theme
	base  look
	// message is set for a message's Markdown, and column is where the drawn paragraph starts in its source lines.
	message bool
	column  int
}

// A streaming reply only grows, so each delta re-parses it but draws again only the top-level blocks whose source
// changed, which is the last one or two. A reference defined later can change any block, so the references are in the key.
type blockCache struct {
	width   int
	refs    string
	blocks  []cachedBlock
	marks   marks
	renders int
}

type cachedBlock struct {
	source string
	lines  []row
}

func (s styles) markdown(text string, width int, cache *blockCache) []row {
	r := markdown{ansi: s.ansi, src: []byte(text), theme: s.theme, message: s.message}
	pc := parser.NewContext()
	parse := markdownParser
	if s.message {
		parse = messageParser
	}
	doc := parse.Parse(gtext.NewReader(r.src), parser.WithContext(pc))
	if cache == nil {
		return r.blocks(doc, width, 0)
	}
	var refs []string
	for _, ref := range pc.References() {
		refs = append(refs, ref.String())
	}
	slices.Sort(refs)
	if key := strings.Join(refs, "\n"); cache.width != width || cache.refs != key {
		cache.width, cache.refs, cache.blocks = width, key, nil
	}
	var used []cachedBlock
	lines := r.join(doc, func(n ast.Node) []row { return r.cached(n, text, width, cache, &used) })
	cache.blocks = used
	return lines
}

func (r markdown) cached(n ast.Node, text string, width int, cache *blockCache, used *[]cachedBlock) []row {
	end := len(text)
	if next := n.NextSibling(); next != nil {
		end = next.Pos()
	}
	var source string
	if start := n.Pos(); start >= 0 && start <= end {
		source = text[start:end]
	}
	i := len(*used)
	if source != "" && i < len(cache.blocks) && cache.blocks[i].source == source {
		*used = append(*used, cache.blocks[i])
		return cache.blocks[i].lines
	}
	cache.renders++
	block := r.block(n, width, 0)
	*used = append(*used, cachedBlock{strings.Clone(source), block})
	return block
}

func (r markdown) blocks(parent ast.Node, width, depth int) []row {
	return r.join(parent, func(n ast.Node) []row { return r.block(n, width, depth) })
}

func (r markdown) join(parent ast.Node, draw func(n ast.Node) []row) []row {
	var lines []row
	blank := false
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		blank = blank || r.blankBefore(n)
		block := draw(n)
		if block == nil {
			continue
		}
		if lines != nil && blank {
			lines = append(lines, row{})
		}
		lines, blank = append(lines, block...), false
	}
	return lines
}

// The table extension drops a paragraph's blank-line flag, so the source tells whether a blank line came before.
func (r markdown) blankBefore(n ast.Node) bool {
	pos := n.Pos()
	if pos <= 0 {
		return n.HasBlankPreviousLines()
	}
	end := bytes.LastIndexByte(r.src[:pos], '\n')
	if end < 0 {
		return false
	}
	start := bytes.LastIndexByte(r.src[:end], '\n') + 1
	return len(bytes.Trim(r.src[start:end], " \t\r>")) == 0
}

func (r markdown) block(n ast.Node, width, depth int) []row {
	switch n := n.(type) {
	case *ast.Paragraph, *ast.TextBlock:
		var lead string
		if r.message {
			r.column, lead = r.margin(n)
		}
		return r.wrap(lead+r.inlines(n, r.base), width, proseRow)
	case *ast.Heading:
		return r.wrap(r.inlines(n, r.heading(n.Level)), width, proseRow)
	case *ast.ThematicBreak:
		if width <= 0 {
			width = 3
		}
		return []row{{text: r.paint(r.theme.dim, strings.Repeat("─", width)), kind: lineRow, first: true}}
	case *ast.CodeBlock, *ast.FencedCodeBlock:
		return r.code(n, width)
	case *ast.Blockquote:
		quoted := r
		quoted.base = r.base.with(r.theme.quote)
		lines := quoted.blocks(n, narrow(width, 2), depth)
		for i, line := range lines {
			lines[i] = line.indented(r.paint(r.theme.dim, "│ "))
			if line.text == "" {
				lines[i].text = r.paint(r.theme.dim, "│")
			}
		}
		return lines
	case *ast.List:
		return r.list(n, width, depth)
	case *east.Table:
		return r.table(n, width)
	case *ast.LinkReferenceDefinition:
		return nil
	}
	if n.Type() == ast.TypeBlock && n.Lines().Len() == 0 && n.HasChildren() {
		return r.blocks(n, width, depth)
	}
	return r.wrap(r.source(n), width, lineRow)
}

// A message keeps the indentation of its lines, as a pasted log has, which Markdown drops from a paragraph's: all of it
// at the top level, and within a list or a quote what is past the first line's.
func (r markdown) margin(n ast.Node) (column int, lead string) {
	if n.Lines().Len() == 0 {
		return 0, ""
	}
	start := n.Lines().At(0).Start
	before := r.src[bytes.LastIndexByte(r.src[:start], '\n')+1 : start]
	if n.Parent().Kind() == ast.KindDocument {
		return 0, string(before)
	}
	return len(before), ""
}

// The indentation of the line after the one that pos is in, past the paragraph's column.
func (r markdown) indentAfter(pos int) string {
	_, next, _ := bytes.Cut(r.src[pos:], []byte("\n"))
	return strings.Repeat(" ", max(0, len(next)-len(bytes.TrimLeft(next, " "))-r.column))
}

func (r markdown) source(n ast.Node) string {
	var b strings.Builder
	lines := n.Lines()
	for i := range lines.Len() {
		b.WriteString(r.text(lines.At(i)))
	}
	if h, ok := n.(*ast.HTMLBlock); ok && h.HasClosure() {
		b.WriteString(r.text(h.ClosureLine))
	}
	return strings.TrimRight(b.String(), "\n")
}

func (r markdown) code(n ast.Node, width int) []row {
	var out []row
	add := func(rows ...row) {
		for _, line := range rows {
			line.first = len(out) == 0
			out = append(out, line)
		}
	}
	lines := n.Lines()
	for i := range lines.Len() {
		line := expandTabs(strings.TrimRight(r.text(lines.At(i)), "\r\n"))
		if line == "" {
			add(row{kind: lineRow, code: true, left: codeShift, start: codeShift})
			continue
		}
		parts := rowsOf(line, wrapParts(line, func(line string) string {
			if width <= codeShift {
				return line
			}
			return ansi.Hardwrap(line, width-codeShift, true)
		}), lineRow)
		for j := range parts {
			parts[j].code = true
			parts[j].text = strings.Repeat(" ", codeShift) + r.paint(r.theme.code, parts[j].text)
			parts[j] = parts[j].shifted(codeShift)
		}
		add(parts...)
	}
	for len(out) > 0 && out[len(out)-1].text == "" {
		out = out[:len(out)-1]
	}
	return out
}

func expandTabs(line string) string {
	if !strings.Contains(line, "\t") {
		return line
	}
	var b strings.Builder
	col := 0
	for _, c := range line {
		if c == '\t' {
			n := tabWidth - col%tabWidth
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(c)
		col += ansi.StringWidth(string(c))
	}
	return b.String()
}

func (r markdown) list(l *ast.List, width, depth int) []row {
	var out []row
	number := l.Start
	for item := l.FirstChild(); item != nil; item = item.NextSibling() {
		marker, role := bullet, r.theme.bullet
		switch {
		case l.IsOrdered():
			marker, role = strconv.Itoa(number)+string(l.Marker), r.theme.number
			number++
		case depth%2 == 1:
			marker = "◦"
		}
		indent := strings.Repeat(" ", ansi.StringWidth(marker)+1)
		lines := r.blocks(item, narrow(width, len(indent)), depth+1)
		if len(lines) == 0 {
			lines = []row{{}}
		}
		if out != nil && !l.IsTight {
			out = append(out, row{})
		}
		for i, line := range lines {
			switch {
			case i == 0:
				line = line.indented(r.paint(role, marker) + " ")
				line.text = strings.TrimRight(line.text, " ")
			case line.text != "":
				line = line.indented(indent)
			}
			out = append(out, line)
		}
	}
	return out
}

// Lip Gloss 2.1.1 decides whether to shrink before counting the vertical borders.
// Reserve those, the unwrapped headers and the widest character in each column.
func tableWidths(lines [][]string, width int) []int {
	columns := len(lines[0])
	if width > 0 && width < columns*minColumn+1 {
		return nil
	}
	const padding = 2
	widths, full := make([]int, columns), make([]int, columns)
	for i, line := range lines {
		for j, cell := range line {
			size := padding
			for text := unstyled(cell); text != ""; {
				cluster, w := ansi.FirstGraphemeCluster(text, ansi.GraphemeWidth)
				if cluster == "" {
					break
				}
				size += w
				widths[j] = max(widths[j], w+padding)
				text = text[len(cluster):]
			}
			if i == 0 {
				widths[j] = size
			}
			full[j] = max(full[j], size)
		}
	}
	room, natural := width-columns-1, columns+1
	for i, w := range widths {
		room -= w
		natural += full[i]
	}
	if width <= 0 || width >= natural {
		return full
	}
	if room < 0 {
		return nil
	}
	for room > 0 {
		for i, want := range full {
			if room > 0 && widths[i] < want {
				widths[i]++
				room--
			}
		}
	}
	return widths
}

func (r markdown) table(t *east.Table, width int) []row {
	var lines [][]string
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		_, isHeader := row.(*east.TableHeader)
		var line []string
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			line = append(line, expandTabs(strings.ReplaceAll(r.inlines(cell, r.cell(isHeader)), "\n", " ")))
		}
		lines = append(lines, line)
	}
	widths := tableWidths(lines, width)
	if widths == nil {
		var text []string
		for _, line := range lines {
			text = append(text, strings.Join(line, " | "))
		}
		return r.wrap(strings.Join(text, "\n"), width, lineRow)
	}
	tb := table.New().Headers(lines[0]...).Rows(lines[1:]...).StyleFunc(func(_, col int) lipgloss.Style {
		style := lipgloss.NewStyle().Padding(0, 1).Width(widths[col])
		if col < len(t.Alignments) {
			switch t.Alignments[col] {
			case east.AlignRight:
				style = style.Align(lipgloss.Right)
			case east.AlignCenter:
				style = style.Align(lipgloss.Center)
			}
		}
		return style
	})
	if r.ansi {
		tb.BorderStyle(r.theme.dim.style())
	}
	var out []row
	for i, line := range strings.Split(tb.String(), "\n") {
		out = append(out, row{text: line, kind: lineRow, first: i == 0})
	}
	setColumns(out, lines)
	return out
}

// setColumns wraps each cell as the table did, to know which rows of it belong together. The table's own rows say how
// wide its columns are. A header is cut, never wrapped.
func setColumns(drawn []row, lines [][]string) {
	var columns []column
	at := 0
	for border := range strings.SplitSeq(strings.Trim(unstyled(drawn[0].text), "┌┐"), "┬") {
		width := ansi.StringWidth(border)
		columns = append(columns, column{from: at + 2, to: at + width})
		at += width + 1
	}
	var out [][]column
	for i, written := range lines {
		height := 1
		var parts [][]part
		for j, text := range written {
			if j >= len(columns) {
				return
			}
			inner := columns[j].to - columns[j].from
			parts = append(parts, wrapParts(text, func(line string) string {
				if i == 0 {
					return ansi.Truncate(line, inner, "")
				}
				return wrap(line, inner)
			}))
			height = max(height, len(parts[j]))
		}
		for n := range height {
			line := slices.Clone(columns)
			for j := range parts {
				if n >= len(parts[j]) {
					continue
				}
				line[j].nth = n + 1
				if n > 0 {
					line[j].gap = unstyled(written[j])[parts[j][n-1].to:parts[j][n].from]
				}
			}
			out = append(out, line)
		}
		if i == 0 {
			out = append(out, nil)
		}
	}
	if len(out)+2 != len(drawn) {
		return
	}
	for i, line := range out {
		drawn[i+1].columns = line
	}
}

func (r markdown) heading(level int) look {
	if level == 1 {
		return r.base.with(r.theme.title)
	}
	return r.base.with(r.theme.heading)
}

func (r markdown) cell(header bool) look {
	if header {
		return r.base.with(r.theme.heading)
	}
	return r.base
}

func (r markdown) inlines(n ast.Node, p look) string {
	var b strings.Builder
	r.inline(&b, n, p)
	return strings.TrimRight(b.String(), "\n")
}

func (r markdown) inline(b *strings.Builder, n ast.Node, p look) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			value := c.Segment.Value(r.src)
			if !c.IsRaw() {
				value = util.UnescapePunctuations(util.ResolveNumericReferences(util.ResolveEntityNames(value)))
				// An entity such as &#27; is a control character only once resolved, and would break a message's band.
				if r.message {
					value = bytes.Map(blankControl, value)
				}
			}
			r.write(b, p, string(value))
			if c.SoftLineBreak() || c.HardLineBreak() {
				b.WriteByte('\n')
				if r.message {
					b.WriteString(r.indentAfter(c.Segment.Stop))
				}
			}
		case *ast.String:
			r.write(b, p, string(c.Value))
		case *ast.CodeSpan:
			var code strings.Builder
			for t := c.FirstChild(); t != nil; t = t.NextSibling() {
				if t, ok := t.(*ast.Text); ok {
					code.WriteString(strings.ReplaceAll(r.text(t.Segment), "\n", " "))
				}
			}
			r.write(b, p.with(r.theme.code), code.String())
		case *ast.Emphasis:
			role := r.theme.emphasis
			if c.Level >= 2 {
				role = r.theme.strong
			}
			r.inline(b, c, p.with(role))
		case *east.Strikethrough:
			r.inline(b, c, p.with(r.theme.strike))
		case *ast.Link:
			r.link(b, c, p, string(c.Destination))
		case *ast.Image:
			r.link(b, c, p, string(c.Destination))
		case *ast.AutoLink:
			r.write(b, p.with(r.theme.linkURL), string(c.Label(r.src)))
		case *ast.RawHTML:
			for i := range c.Segments.Len() {
				r.write(b, p, r.text(c.Segments.At(i)))
			}
		case *east.TaskCheckBox:
			if c.IsChecked {
				r.write(b, p, "[x] ")
			} else {
				r.write(b, p, "[ ] ")
			}
		default:
			r.inline(b, c, p)
		}
	}
}

func (r markdown) link(b *strings.Builder, n ast.Node, p look, destination string) {
	start := b.Len()
	r.inline(b, n, p.with(r.theme.linkText))
	label := ansi.Strip(b.String()[start:])
	if destination != "" && destination != label && destination != "mailto:"+label {
		r.write(b, p.with(r.theme.linkURL), " ("+destination+")")
	}
}

func (r markdown) write(b *strings.Builder, p look, text string) {
	if text == "" {
		return
	}
	if !r.ansi || p == (look{}) {
		b.WriteString(text)
		return
	}
	b.WriteString(p.sgr())
	b.WriteString(text)
	b.WriteString("\x1b[m")
}

func (r markdown) paint(p look, text string) string {
	var b strings.Builder
	r.write(&b, p, text)
	return b.String()
}

func (r markdown) wrap(text string, width int, kind rowKind) []row {
	rows := wrapped(text, width, kind)
	if !r.ansi {
		return rows
	}
	// The writer closes and reopens a style at each line break, so every line stands alone in the viewport.
	var b strings.Builder
	w := lipgloss.NewWrapWriter(&b)
	io.WriteString(w, joined(rows))
	w.Close()
	if lines := strings.Split(b.String(), "\n"); len(lines) == len(rows) {
		for i, line := range lines {
			rows[i].text = line
		}
	}
	return rows
}

func (r markdown) text(s gtext.Segment) string {
	return string(s.Value(r.src))
}

func narrow(width, by int) int {
	if width <= 0 {
		return 0
	}
	return max(1, width-by)
}
