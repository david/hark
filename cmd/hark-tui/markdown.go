package main

import (
	"bytes"
	"math"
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
	code    []int
	marks   marks
	renders int
}

type cachedBlock struct {
	source string
	lines  []string
}

func (s styles) markdown(text string, width int, cache *blockCache) []string {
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
	cache.code = cache.code[:0]
	lines := r.join(doc, func(n ast.Node, at int) []string {
		block := r.cached(n, text, width, cache, &used)
		switch n.(type) {
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			for i := range block {
				cache.code = append(cache.code, at+i)
			}
		}
		return block
	})
	cache.blocks = used
	return lines
}

func (r markdown) cached(n ast.Node, text string, width int, cache *blockCache, used *[]cachedBlock) []string {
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

func (r markdown) blocks(parent ast.Node, width, depth int) []string {
	return r.join(parent, func(n ast.Node, _ int) []string { return r.block(n, width, depth) })
}

func (r markdown) join(parent ast.Node, draw func(n ast.Node, at int) []string) []string {
	var lines []string
	blank := false
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		blank = blank || r.blankBefore(n)
		at := len(lines)
		if lines != nil && blank {
			at++
		}
		block := draw(n, at)
		if block == nil {
			continue
		}
		if lines != nil && blank {
			lines = append(lines, "")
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

func (r markdown) block(n ast.Node, width, depth int) []string {
	switch n := n.(type) {
	case *ast.Paragraph, *ast.TextBlock:
		var lead string
		if r.message {
			r.column, lead = r.margin(n)
		}
		return r.wrap(lead+r.inlines(n, r.base), width)
	case *ast.Heading:
		return r.wrap(r.inlines(n, r.heading(n.Level)), width)
	case *ast.ThematicBreak:
		if width <= 0 {
			width = 3
		}
		return []string{r.paint(r.theme.dim, strings.Repeat("─", width))}
	case *ast.CodeBlock, *ast.FencedCodeBlock:
		return r.code(n, width)
	case *ast.Blockquote:
		quoted := r
		quoted.base = r.base.with(r.theme.quote)
		lines := quoted.blocks(n, narrow(width, 2), depth)
		for i, line := range lines {
			if line == "" {
				lines[i] = r.paint(r.theme.dim, "│")
			} else {
				lines[i] = r.paint(r.theme.dim, "│ ") + line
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
	return r.wrap(r.source(n), width)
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

func (r markdown) code(n ast.Node, width int) []string {
	var out []string
	lines := n.Lines()
	for i := range lines.Len() {
		line := expandTabs(strings.TrimRight(r.text(lines.At(i)), "\r\n"))
		if line == "" {
			out = append(out, "")
			continue
		}
		if width > codeShift {
			line = ansi.Hardwrap(line, width-codeShift, true)
		}
		for part := range strings.SplitSeq(line, "\n") {
			out = append(out, strings.Repeat(" ", codeShift)+r.paint(r.theme.code, part))
		}
	}
	for len(out) > 0 && out[len(out)-1] == "" {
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

func (r markdown) list(l *ast.List, width, depth int) []string {
	var out []string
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
			lines = []string{""}
		}
		if out != nil && !l.IsTight {
			out = append(out, "")
		}
		for i, line := range lines {
			switch {
			case i == 0:
				out = append(out, strings.TrimRight(r.paint(role, marker)+" "+line, " "))
			case line != "":
				out = append(out, indent+line)
			default:
				out = append(out, "")
			}
		}
	}
	return out
}

func (r markdown) table(t *east.Table, width int) []string {
	var header []string
	var rows [][]string
	columns := 0
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		_, isHeader := row.(*east.TableHeader)
		var cells []string
		for cell := row.FirstChild(); cell != nil; cell = cell.NextSibling() {
			cells = append(cells, strings.ReplaceAll(r.inlines(cell, r.cell(isHeader)), "\n", " "))
		}
		columns = max(columns, len(cells))
		if isHeader {
			header = cells
		} else {
			rows = append(rows, cells)
		}
	}
	if width > 0 && width < columns*minColumn+1 {
		var text []string
		for _, cells := range append([][]string{header}, rows...) {
			text = append(text, strings.Join(cells, " | "))
		}
		return r.wrap(strings.Join(text, "\n"), width)
	}
	tb := table.New().Headers(header...).Rows(rows...).StyleFunc(func(_, col int) lipgloss.Style {
		style := lipgloss.NewStyle().Padding(0, 1)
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
	if width > 0 {
		tb.Width(width).FitContent()
	}
	return strings.Split(tb.String(), "\n")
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

// lipgloss.Wrap closes and reopens a style at each line break, so every line stands alone in the viewport.
func (r markdown) wrap(text string, width int) []string {
	switch {
	case r.ansi:
		if width <= 0 {
			width = math.MaxInt
		}
		text = lipgloss.Wrap(text, width, "")
	case width > 0:
		text = ansi.Wrap(text, width, "")
	}
	return strings.Split(text, "\n")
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
