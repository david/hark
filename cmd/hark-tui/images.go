package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"

	"hark/client"
	"hark/client/conversation"
)

const (
	// The most rows and columns a thumbnail takes.
	thumbRows = 4
	thumbCols = 30
	// What one of unknown dimensions takes in columns, and how wide a picture may be enlarged to.
	thumbSmallCols = 10
	// One empty row parts the text from its pictures, and each row of them from the next. One empty column parts a
	// picture from the one beside it.
	thumbGap = 1
	// The pixels a kept thumbnail needs to fill thumbCols by thumbRows sharply, in cells of up to 20x50 pixels.
	thumbWidth  = thumbCols * 20
	thumbHeight = thumbRows * 50
)

// cellSize is a cell of the terminal in pixels. Its zero value is the size Bubble Tea assumes until the terminal tells.
type cellSize struct{ width, height int }

// box is how many columns and rows a picture takes, at most room columns. It comes from the dimensions its message
// holds, never from the loaded picture, so loading one can't move the text. A small picture is enlarged only as far as
// thumbSmallCols by thumbRows allows, so an icon doesn't become a banner.
func (c cellSize) box(d conversation.Dimensions, room int) (cols, rows int) {
	room = max(room, 1)
	if d.Width <= 0 || d.Height <= 0 {
		return min(thumbSmallCols, room), thumbRows
	}
	if c.width <= 0 || c.height <= 0 {
		c = cellSize{10, 20}
	}
	// The scales at which the picture is a cell wide, and a cell tall.
	perCol, perRow := float64(c.width)/float64(d.Width), float64(c.height)/float64(d.Height)
	largest := max(1, min(thumbSmallCols*perCol, thumbRows*perRow))
	room = min(room, thumbCols)
	scale := min(float64(room)*perCol, thumbRows*perRow, largest)
	// A rounding error mustn't cost a whole cell.
	cells := func(n float64, most int) int { return int(min(max(math.Ceil(n-1e-6), 1), float64(most))) }
	return cells(scale/perCol, room), cells(scale/perRow, thumbRows)
}

// boxes are where pictures go in a block width columns wide, and how many rows the block keeps for them below its text:
// an empty one, then the pictures' own. Without pictures that is 0. They fill a row from the left, an empty column
// apart, and one that doesn't fit beside the others starts the next row, an empty one below the tallest of the row before.
// Rows are counted from the first picture's top.
func (c cellSize) boxes(pictures []conversation.Dimensions, width int) (boxes []image.Rectangle, band int) {
	inner := bandInner(width)
	x, y, bottom := bandEdge, 0, 0
	for _, d := range pictures {
		cols, rows := c.box(d, inner)
		if x+cols > bandEdge+inner {
			x, y = bandEdge, bottom+thumbGap
		}
		boxes = append(boxes, image.Rect(x, y, x+cols, y+rows))
		x += cols + 1
		bottom = max(bottom, y+rows)
	}
	if len(boxes) == 0 {
		return nil, 0
	}
	return boxes, thumbGap + bottom
}

func shapes(images []conversation.Image) []conversation.Dimensions {
	var all []conversation.Dimensions
	for _, image := range images {
		all = append(all, image.Dimensions)
	}
	return all
}

func dimensions(data []byte) conversation.Dimensions {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return conversation.Dimensions{}
	}
	return conversation.Dimensions{Width: config.Width, Height: config.Height}
}

var imageTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

var tagPattern = regexp.MustCompile(`\[image (\d+)\]`)

func tag(n int) string { return fmt.Sprintf("[image %d]", n) }

// The server names an image by the sha256 of its bytes, so a picture pasted here is already cached under the name
// its message will give it.
func imageID(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)
}

// imagePaster reads the clipboard's image with wl-paste, or xclip under X. It returns nil bytes when the clipboard
// holds no image, and is nil itself when neither tool is there.
func imagePaster(getenv func(string) string, lookPath func(string) (string, error)) func() ([]byte, error) {
	var list []string
	var get func(string) []string
	switch {
	case getenv("WAYLAND_DISPLAY") != "":
		path, err := lookPath("wl-paste")
		if err != nil {
			return nil
		}
		list = []string{path, "--list-types"}
		get = func(t string) []string { return []string{path, "--no-newline", "--type", t} }
	case getenv("DISPLAY") != "":
		path, err := lookPath("xclip")
		if err != nil {
			return nil
		}
		list = []string{path, "-selection", "clipboard", "-t", "TARGETS", "-o"}
		get = func(t string) []string { return []string{path, "-selection", "clipboard", "-t", t, "-o"} }
	default:
		return nil
	}
	return func() ([]byte, error) {
		offered, err := output(list)
		if err != nil {
			return nil, err
		}
		types := strings.Fields(string(offered))
		for _, t := range imageTypes {
			if slices.Contains(types, t) {
				return output(get(t))
			}
		}
		return nil, nil
	}
}

func output(argv []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
}

// A draft's images are numbered in the order they're pasted, and a number is never given twice in one draft, so a
// tag never names a different picture than it did.
type draftImage struct {
	number     int
	id         string
	data       []byte
	dimensions conversation.Dimensions
}

type clipboardMsg struct {
	attachment *attachment
	key        tea.KeyPressMsg
	data       []byte
	thumb      image.Image
	err        error
}

// A clipboard with no image, or none that can be read, pastes its text as the textarea always did.
func (m *model) paste(key tea.KeyPressMsg) tea.Cmd {
	if m.paster == nil {
		return m.pasteText(key)
	}
	m.pasting++
	paster, a := m.paster, m.attachment
	return func() tea.Msg {
		data, err := paster()
		if err != nil || len(data) == 0 {
			return clipboardMsg{attachment: a, key: key}
		}
		if data, err = client.PrepareImage(data); err != nil {
			return clipboardMsg{attachment: a, key: key, err: err}
		}
		return clipboardMsg{attachment: a, key: key, data: data, thumb: thumbnail(data)}
	}
}

func (m *model) pasted(msg clipboardMsg) tea.Cmd {
	if msg.err != nil {
		return m.say("the image wasn't pasted: " + msg.err.Error())
	}
	if len(msg.data) == 0 {
		return m.pasteText(msg.key)
	}
	d := draftImage{number: m.allocate(), id: imageID(msg.data), data: msg.data, dimensions: dimensions(msg.data)}
	m.draft = append(m.draft, d)
	m.thumbs[d.id] = &thumb{img: msg.thumb, done: true}
	m.input.InsertString(tag(d.number))
	return nil
}

// allocate gives the next image number. Tags are numbered per session, as the server requires, so a draft continues
// from the highest number the session's messages took, and one never takes a number twice, even once deleted.
func (m *model) allocate() int {
	n := max(m.nextImage, m.recordedImages()+1)
	for _, p := range m.pending {
		for _, image := range p.images {
			n = max(n, image.Number+1)
		}
	}
	m.nextImage = n + 1
	return n
}

// recordedImages is the highest image number of the session's recorded messages.
func (m *model) recordedImages() int {
	highest := 0
	for _, it := range slices.Concat(m.conv.Items(), m.conv.Queued()) {
		for _, image := range it.Images {
			highest = max(highest, image.Number)
		}
	}
	return highest
}

// numbersTaken tells the server's refusal of image numbers the session already used.
func numbersTaken(err error) bool {
	return err != nil && strings.Contains(err.Error(), "already used in this session")
}

// renumber gives a message about to be sent again new image numbers if the session took any of its own meanwhile, and
// rewrites its tags to match. It says what changed, or nothing.
func (m *model) renumber(p *pendingSend) string {
	taken := false
	for _, image := range p.images {
		taken = taken || image.Number <= m.recordedImages()
	}
	if !taken {
		return ""
	}
	numbers := map[int]int{}
	var changes []string
	for i, image := range p.images {
		n := m.allocate()
		numbers[image.Number] = n
		changes = append(changes, tag(image.Number)+" is now "+tag(n))
		p.images[i].Number = n
	}
	p.text = tagPattern.ReplaceAllStringFunc(p.text, func(t string) string {
		old, _ := strconv.Atoi(tagPattern.FindStringSubmatch(t)[1])
		if n, ok := numbers[old]; ok {
			return tag(n)
		}
		return t
	})
	return "the session had used its image numbers: " + strings.Join(changes, ", ")
}

// deleteTag keeps a draft image's tag whole when a key deletes text, and reports whether it did the deleting. Deleting
// a character or a word next to a tag, or from inside it, deletes the tag and nothing else: Backspace and the
// backward word deletes take the tag the cursor is after or in, Delete and the forward ones the one it's before or in.
// A word deletion that reaches into a tag from further away takes the whole tag with it. With text selected it leaves
// the key alone; the textarea deletes the selection, and prune drops the images whose tags went with it.
func (m *model) deleteTag(k tea.KeyPressMsg) bool {
	keys := m.input.KeyMap
	var backward, word bool
	switch {
	case key.Matches(k, keys.DeleteCharacterBackward):
		backward = true
	case key.Matches(k, keys.DeleteWordBackward):
		backward, word = true, true
	case key.Matches(k, keys.DeleteCharacterForward):
	case key.Matches(k, keys.DeleteWordForward):
		word = true
	default:
		return false
	}
	if m.input.HasSelection() {
		return false
	}
	lines := strings.Split(m.input.Value(), "\n")
	row, col := m.input.Line(), m.input.Column()
	if row >= len(lines) {
		return false
	}
	tags := m.tagSpans(lines[row])
	for _, t := range tags {
		if backward && t.start < col && col <= t.end || !backward && t.start <= col && col < t.end {
			m.deleteRunes(t.start, t.end)
			return true
		}
	}
	if !word {
		return false
	}
	// What the textarea would delete, widened to every tag it would cut into. A copy of the input would share its
	// text, so the deletion is tried on a textarea of its own holding the line.
	trial := textarea.New()
	trial.CharLimit, trial.MaxHeight, trial.KeyMap = 0, 0, m.input.KeyMap
	trial.SetValue(lines[row])
	trial.SetCursorColumn(col)
	trial.Focus()
	trial, _ = trial.Update(k)
	gone := utf8.RuneCountInString(lines[row]) - utf8.RuneCountInString(trial.Value())
	from, to := col, col+gone
	if backward {
		from, to = col-gone, col
	}
	widened := false
	for _, t := range tags {
		if t.start < to && from < t.end && (t.start < from || to < t.end) {
			from, to, widened = min(from, t.start), max(to, t.end), true
		}
	}
	if !widened {
		return false
	}
	m.deleteRunes(from, to)
	return true
}

type span struct{ start, end int }

// tagSpans are where the draft's tags are in line, in runes.
func (m *model) tagSpans(line string) []span {
	var spans []span
	for _, loc := range tagPattern.FindAllStringSubmatchIndex(line, -1) {
		n, _ := strconv.Atoi(line[loc[2]:loc[3]])
		if !slices.ContainsFunc(m.draft, func(d draftImage) bool { return d.number == n }) {
			continue
		}
		start := utf8.RuneCountInString(line[:loc[0]])
		spans = append(spans, span{start, start + utf8.RuneCountInString(line[loc[0]:loc[1]])})
	}
	return spans
}

// deleteRunes deletes the cursor's line's runes from to to, through the textarea, which leaves the cursor at from.
func (m *model) deleteRunes(from, to int) {
	m.input.SetCursorColumn(to)
	for range to - from {
		m.input, _ = m.input.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
}

// An image whose tag is gone from the text, however it went, is dropped and never sent.
func (m *model) prune() {
	if len(m.draft) == 0 {
		return
	}
	value := m.input.Value()
	m.draft = slices.DeleteFunc(m.draft, func(d draftImage) bool { return !strings.Contains(value, tag(d.number)) })
}

// uploads are the draft's images, or why the server would refuse them.
func (m *model) uploads() ([]client.Image, string) {
	var images []client.Image
	total := 0
	for _, d := range m.draft {
		if len(d.data) > client.MaxImageBytes {
			return nil, fmt.Sprintf("not sent: %s is %.1f MB; an image may be at most 3.75 MB", tag(d.number), megabytes(len(d.data)))
		}
		images = append(images, client.Image{Number: d.number, Data: d.data})
		total += len(d.data)
	}
	if total > client.MaxMessageImageBytes {
		return nil, fmt.Sprintf("not sent: the images are %.1f MB; a message may carry at most 5 MB", megabytes(total))
	}
	return images, ""
}

func megabytes(n int) float64 { return float64(n) / (1 << 20) }

// draftBoxes are where the draft's thumbnails go in the input's box, and the rows they take there: at most a third of
// the window, or one row of pictures when that is more, so the input and the conversation keep the rest. Rows of
// pictures that don't fit are left out whole, the last ones first, so there may be fewer boxes than images. A short
// terminal shows none.
func (m *model) draftBoxes() ([]image.Rectangle, int) {
	if m.height < 16 {
		return nil, 0
	}
	var pictures []conversation.Dimensions
	for _, d := range m.draft {
		pictures = append(pictures, d.dimensions)
	}
	boxes, band := m.styles.cell.boxes(pictures, m.width)
	most := max(thumbGap+thumbRows, m.height/3)
	over := slices.IndexFunc(boxes, func(b image.Rectangle) bool { return thumbGap+b.Max.Y > most })
	if over < 0 {
		return boxes, band
	}
	row := boxes[over].Min.Y
	shown := slices.IndexFunc(boxes, func(b image.Rectangle) bool { return b.Min.Y == row })
	// The empty row above the first one left out goes with it.
	return boxes[:shown], row
}

func (m *model) draftBand() int {
	_, band := m.draftBoxes()
	return band
}

// thumb is a picture's thumbnail, once fetched; img stays nil for a picture that can't be decoded, which shows only
// its tag.
type thumb struct {
	img          image.Image
	done, failed bool
}

type thumbMsg struct {
	id  string
	img image.Image
	err error
}

// placement is where a thumbnail of the conversation goes: its row in the content, its column and its size.
// above is how many empty rows part it from the row of pictures before.
type placement struct {
	line, x, cols, rows, above, number int
	id                                 string
}

// fetch asks for the thumbnails of the conversation that show, or nearly, and aren't cached.
func (m *model) fetch() tea.Cmd {
	var cmds []tea.Cmd
	top, bottom := m.view.YOffset()-thumbGap-thumbRows, m.view.YOffset()+m.view.Height()+thumbGap+thumbRows
	for _, p := range m.placed {
		if p.line < top || p.line > bottom || m.thumbs[p.id] != nil {
			continue
		}
		m.thumbs[p.id] = &thumb{}
		id := p.id
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
			defer cancel()
			data, err := m.api.Image(ctx, id)
			if err != nil {
				return thumbMsg{id: id, err: err}
			}
			return thumbMsg{id: id, img: thumbnail(data)}
		})
	}
	return tea.Batch(cmds...)
}

func (m *model) fetched(msg thumbMsg) {
	t := m.thumbs[msg.id]
	if t == nil {
		return
	}
	if msg.err != nil {
		// Asked again when it next shows.
		delete(m.thumbs, msg.id)
		return
	}
	t.img, t.done = msg.img, true
}

// images are the thumbnails on screen: the conversation's, cut off at the viewport's edges, and the draft's in the
// input's box.
func (m *model) images() []tea.Image {
	var images []tea.Image
	height := m.view.Height()
	clip := image.Rect(0, 0, m.width, height)
	for _, p := range m.placed {
		y := p.line - m.view.YOffset()
		t := m.thumbs[p.id]
		if y+p.rows <= 0 || y >= height || t == nil || t.img == nil {
			continue
		}
		images = append(images, tea.Image{Image: t.img, Key: p.id, X: p.x, Y: y, Width: p.cols, Height: p.rows, Clip: &clip})
	}
	if boxes, band := m.draftBoxes(); band > 0 {
		y := height + len(m.alertRows()) + min(1, m.edges()) + m.input.Height() + thumbGap
		box := image.Rect(0, y, m.width, y+band-thumbGap)
		for i, at := range boxes {
			d := m.draft[i]
			t := m.thumbs[d.id]
			if t == nil || t.img == nil {
				continue
			}
			images = append(images, tea.Image{Image: t.img, Key: d.id, X: at.Min.X, Y: y + at.Min.Y, Width: at.Dx(), Height: at.Dy(), Clip: &box})
		}
	}
	return images
}

// thumbnail decodes a picture and shrinks it, so a screenshot isn't kept in memory at full size, by the most that still
// leaves enough pixels for the biggest box. A format Go can't decode, such as WebP, gives nil.
func thumbnail(data []byte) image.Image {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return nil
	}
	scale := max(1, w/thumbWidth, h/thumbHeight)
	if scale == 1 {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, max(1, w/scale), max(1, h/scale)))
	for y := range dst.Rect.Dy() {
		for x := range dst.Rect.Dx() {
			var r, g, bl, a, n uint32
			for sy := y * scale; sy < min(h, (y+1)*scale); sy++ {
				for sx := x * scale; sx < min(w, (x+1)*scale); sx++ {
					cr, cg, cb, ca := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					r, g, bl, a, n = r+cr, g+cg, bl+cb, a+ca, n+1
				}
			}
			dst.Set(x, y, color.RGBA64{uint16(r / n), uint16(g / n), uint16(bl / n), uint16(a / n)})
		}
	}
	return dst
}
