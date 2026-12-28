package main

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	api "github.com/david/hark/hark-api"
	client "github.com/david/hark/hark-client"
)

func picture(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var (
	ctrlV     = kitty("\x1b[118;5u")
	backspace = kitty("\x7f")
	deleteKey = kitty("\x1b[3~")
	left      = kitty("\x1b[D")
)

// kitty decodes the bytes kitty sends for a key, as Bubble Tea does. Bubble Tea asks kitty to disambiguate keys, so
// Backspace and Delete keep their legacy bytes, and Ctrl or Alt with a key comes as CSI u.
func kitty(seq string) tea.KeyPressMsg {
	var d uv.EventDecoder
	n, e := d.Decode([]byte(seq))
	k, ok := e.(uv.KeyPressEvent)
	if !ok || n != len(seq) {
		panic(fmt.Sprintf("%q decodes to %T after %d bytes", seq, e, n))
	}
	return tea.KeyPressMsg(k)
}

// pasteImage presses Ctrl-V with data in the clipboard, and hands the model what reading it gave.
func (m *model) pasteImage(t *testing.T, data []byte) tea.Cmd {
	t.Helper()
	m.paster = func() ([]byte, error) { return data, nil }
	_, cmd := m.Update(ctrlV)
	if cmd == nil {
		t.Fatal("Ctrl-V read nothing")
	}
	_, cmd = m.Update(cmd())
	return cmd
}

func (m *model) typed(text string) {
	for _, r := range text {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func (m *model) repeat(key tea.KeyPressMsg, times int) {
	for range times {
		m.Update(key)
	}
}

func (m *model) draftNumbers() []int {
	var numbers []int
	for _, d := range m.draft {
		numbers = append(numbers, d.number)
	}
	return numbers
}

func (m *model) shownKeys() []string {
	var keys []string
	for _, im := range m.View().Images {
		keys = append(keys, im.Key)
	}
	return keys
}

func TestAPastedImageIsTaggedAtTheCursorAndShownBelowTheText(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	red := picture(t, 40, 30, color.RGBA{255, 0, 0, 255})
	m.typed("what is  here")
	m.repeat(left, 5)

	if cmd := m.pasteImage(t, red); cmd != nil {
		t.Errorf("an image paste also ran %T", cmd())
	}

	if got := m.input.Value(); got != "what is [image 1] here" {
		t.Errorf("got %q", got)
	}
	images := m.View().Images
	if len(images) != 1 || images[0].Key != imageID(red) || images[0].Image == nil {
		t.Fatalf("got images %+v", images)
	}
	assertBelowText(t, m, images[0], "what is [image 1] here", "▀")
	if view := strings.Split(m.View().Content, "\n"); !strings.Contains(view[images[0].Y-1], "48;2;60;56;54m") {
		t.Errorf("the empty row isn't the box's grey: %q", view[images[0].Y-1])
	}
	if y := images[0].Y; y+images[0].Height != m.height-2 {
		t.Errorf("the thumbnail's last row %d isn't the box's last, above its edge and the status bar", y+images[0].Height-1)
	}
}

// assertBelowText checks that a thumbnail is one empty row below the row holding text, with below right under it.
func assertBelowText(t *testing.T, m *model, im tea.Image, text string, below ...string) {
	t.Helper()
	view := strings.Split(ansi.Strip(m.View().Content), "\n")
	if im.Y < 2 || im.Y+im.Height+len(below) > len(view) {
		t.Fatalf("the thumbnail at row %d is off the screen:\n%s", im.Y, strings.Join(view, "\n"))
	}
	empty := strings.Trim(view[im.Y-1], " █") == ""
	after := slices.EqualFunc(view[im.Y+im.Height:im.Y+im.Height+len(below)], below, strings.HasPrefix)
	if !strings.Contains(view[im.Y-2], text) || !empty || !after {
		t.Errorf("the thumbnail at row %d isn't one empty row below %q and above %q:\n%s", im.Y, text, below, strings.Join(view, "\n"))
	}
}

func TestTextInTheClipboardPastesAsBefore(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.typed("hi")

	cmd := m.pasteImage(t, nil)

	if cmd == nil || m.input.Value() != "hi" || len(m.draft) != 0 || len(m.View().Images) != 0 {
		t.Errorf("got %q, draft %v, cmd %v", m.input.Value(), m.draftNumbers(), cmd)
	}
	m.Update(tea.PasteMsg{Content: " there"})
	if got := m.input.Value(); got != "hi there" {
		t.Errorf("got %q", got)
	}
}

func TestAnotherImageGetsTheNextNumberAndBothShow(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	red, blue := picture(t, 8, 8, color.RGBA{255, 0, 0, 255}), picture(t, 8, 8, color.RGBA{0, 0, 255, 255})
	m.pasteImage(t, red)
	m.typed(" and ")
	m.pasteImage(t, blue)

	if got := m.input.Value(); got != "[image 1] and [image 2]" {
		t.Errorf("got %q", got)
	}
	if got := m.shownKeys(); !slices.Equal(got, []string{imageID(red), imageID(blue)}) {
		t.Errorf("got %v", got)
	}
}

func TestBackspaceAndDeleteTakeAWholeTagAndItsImage(t *testing.T) {
	for _, c := range []struct {
		name  string
		lefts int
		key   tea.KeyPressMsg
	}{
		{"backspace right after it", 4, backspace},
		{"backspace inside it", 6, backspace},
		{"delete right before it", 13, deleteKey},
		{"delete inside it", 9, deleteKey},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := testModel(t, &fakeAPI{})
			m.typed("see ")
			m.pasteImage(t, picture(t, 8, 8, color.White))
			m.typed(" now")
			m.repeat(left, c.lefts)

			m.Update(c.key)

			if got := m.input.Value(); got != "see  now" || len(m.draft) != 0 || len(m.View().Images) != 0 {
				t.Errorf("got %q, draft %v, %d images", got, m.draftNumbers(), len(m.View().Images))
			}
			if m.input.Column() != 4 {
				t.Errorf("the cursor is at %d, want 4", m.input.Column())
			}
		})
	}
}

func TestBackspaceAwayFromATagDeletesOneCharacter(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.pasteImage(t, picture(t, 8, 8, color.White))
	m.typed(" ab")
	m.Update(backspace)
	m.repeat(left, 2)
	m.Update(deleteKey)
	if got := m.input.Value(); got != "[image 1]a" || len(m.draft) != 1 {
		t.Errorf("got %q, draft %v", got, m.draftNumbers())
	}
}

func TestATagDeletedAnyOtherWayDropsItsImage(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.pasteImage(t, picture(t, 8, 8, color.White))
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if m.input.Value() != "" || len(m.draft) != 0 {
		t.Errorf("got %q, draft %v", m.input.Value(), m.draftNumbers())
	}
}

func TestNumbersAreNeverReusedInADraft(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.pasteImage(t, picture(t, 8, 8, color.White))
	m.typed(" ")
	m.pasteImage(t, picture(t, 8, 8, color.Black))
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	m.repeat(tea.KeyPressMsg{Code: tea.KeyRight}, 9)
	m.Update(backspace)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	m.typed(" ")
	m.pasteImage(t, picture(t, 8, 8, color.Gray{128}))

	if got := m.input.Value(); got != " [image 2] [image 3]" || !slices.Equal(m.draftNumbers(), []int{2, 3}) {
		t.Errorf("got %q, draft %v", got, m.draftNumbers())
	}
}

func TestEnterSendsTheTextAndOnlyTheImagesStillTagged(t *testing.T) {
	a := &fakeAPI{id: "m1"}
	m := testModel(t, a)
	first, second := picture(t, 8, 8, color.White), picture(t, 8, 8, color.Black)
	m.pasteImage(t, first)
	m.typed(" ")
	m.pasteImage(t, second)
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	m.repeat(tea.KeyPressMsg{Code: tea.KeyRight}, 9)
	m.Update(backspace)
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	m.typed("compare")

	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(result(cmd))

	want := []api.Image{{Number: 2, Data: second}}
	if len(a.sent) != 1 || a.sent[0] != "compare [image 2]" || len(a.images[0]) != 1 || a.images[0][0].Number != 2 || !bytes.Equal(a.images[0][0].Data, want[0].Data) {
		t.Errorf("sent %q with %v", a.sent, a.images)
	}
	if m.input.Value() != "" || len(m.draft) != 0 || len(m.View().Images) != 0 {
		t.Errorf("the draft wasn't cleared: %q, %v", m.input.Value(), m.draftNumbers())
	}
	m.pasteImage(t, first)
	if got := m.input.Value(); got != "[image 3]" {
		t.Errorf("a new draft starts at %q, want the number after the last one the session used", got)
	}
}

func TestImagesOverFiveMegabytesAreRefusedAndTheDraftKept(t *testing.T) {
	a := &fakeAPI{id: "m1"}
	m := testModel(t, a)
	big := append(bytes.Clone(picture(t, 8, 8, color.White)), make([]byte, 3<<20)...)
	bigger := append(bytes.Clone(picture(t, 8, 8, color.Black)), make([]byte, 3<<20)...)
	m.pasteImage(t, big)
	m.pasteImage(t, bigger)

	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

	if cmd != nil {
		cmd()
	}
	if len(a.sent) != 0 || m.input.Value() != "[image 1][image 2]" || len(m.draft) != 2 || !strings.Contains(m.notice, "not sent: the images are 6.0 MB; a message may carry at most 5 MB") {
		t.Errorf("sent %q, input %q, draft %v, notice %q", a.sent, m.input.Value(), m.draftNumbers(), m.notice)
	}
}

func TestARetryResendsTheImages(t *testing.T) {
	a := &fakeAPI{err: fmt.Errorf("offline")}
	m := testModel(t, a)
	m.pasteImage(t, picture(t, 8, 8, color.White))
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(result(cmd))
	m.live = true
	a.err = nil

	_, cmd = m.Update(headMsg{})
	m.Update(result(cmd))

	if len(a.images) != 2 || len(a.images[1]) != 1 || a.images[1][0].Number != 1 {
		t.Errorf("got %v", a.images)
	}
}

func receivedWithImages(position int64, id, text string, images ...string) client.Event {
	var refs []string
	for i, image := range images {
		refs = append(refs, fmt.Sprintf(`{"number":%d,"id":"%s","mediaType":"image/png","size":10}`, i+1, image))
	}
	return client.Event{Event: api.Event{Position: position, Type: "message-received.v1", Data: jsontext.Value(`{"messageId":"` + id + `","from":"user","text":"` + text + `","images":[` + strings.Join(refs, ",") + `]}`)}}
}

func TestASentMessagesThumbnailsShowBelowItsTextFetchedOnce(t *testing.T) {
	data := picture(t, 20, 10, color.White)
	id := imageID(data)
	a := &fakeAPI{stored: map[string][]byte{id: data}}
	m := testModel(t, a)

	_, cmd := m.Update(streamMsg{events: []client.Event{receivedWithImages(1, "m1", "look at [image 1]", id)}})
	if cmd == nil {
		t.Fatal("the thumbnail wasn't fetched")
	}
	m.Update(result(cmd))

	images := m.View().Images
	if len(images) != 1 || images[0].Key != id {
		t.Fatalf("got %+v", images)
	}
	assertBelowText(t, m, images[0], "█look at [image 1]", "█  ", "█"+bandIcon, "▀")
	if images[0].X != 1 {
		t.Errorf("the thumbnail is in column %d, not the second", images[0].X+1)
	}
	m.Update(streamMsg{events: []client.Event{received(2, "m2", "more")}})
	if len(a.fetches) != 1 {
		t.Errorf("fetched %v", a.fetches)
	}
}

func TestAnImageYouPastedIsntFetchedOnceSent(t *testing.T) {
	data := picture(t, 20, 10, color.White)
	a := &fakeAPI{id: "m1"}
	m := testModel(t, a)
	m.pasteImage(t, data)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(result(cmd))

	m.Update(streamMsg{events: []client.Event{receivedWithImages(1, "m1", "[image 1]", imageID(data))}})

	if len(a.fetches) != 0 || len(m.View().Images) != 1 {
		t.Errorf("fetched %v, showing %d", a.fetches, len(m.View().Images))
	}
}

func TestAThumbnailScrolledOutOfTheConversationIsntShown(t *testing.T) {
	data := picture(t, 20, 10, color.White)
	id := imageID(data)
	m := testModel(t, &fakeAPI{stored: map[string][]byte{id: data}})
	_, cmd := m.Update(streamMsg{events: []client.Event{receivedWithImages(1, "m1", "look", id)}})
	m.Update(result(cmd))
	var more []client.Event
	for i := range 30 {
		more = append(more, received(int64(i+2), fmt.Sprintf("n%d", i), fmt.Sprintf("message %d", i)))
	}
	m.Update(streamMsg{events: more})

	if got := m.View().Images; len(got) != 0 {
		var clipped []string
		for _, im := range got {
			clipped = append(clipped, fmt.Sprintf("y=%d clip=%v", im.Y, im.Clip))
		}
		t.Errorf("got %v", clipped)
	}
	m.view.GotoTop()
	m.atEnd = false
	if got := m.View().Images; len(got) != 1 {
		t.Errorf("scrolled back up, got %d images", len(got))
	}
}

func TestTheClipboardsImageIsReadWithWlPasteOrXclip(t *testing.T) {
	dir := t.TempDir()
	tool := func(name, script string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tool("wl-paste", `case "$*" in
"--list-types") cat "$0.types" ;;
"--no-newline --type image/jpeg") printf jpeg ;;
esac
`)
	tool("xclip", `case "$*" in
"-selection clipboard -t TARGETS -o") printf 'TARGETS\nimage/png\n' ;;
"-selection clipboard -t image/png -o") printf png ;;
esac
`)
	lookPath := func(name string) (string, error) { return filepath.Join(dir, name), nil }
	env := func(name, value string) func(string) string {
		return func(n string) string {
			if n == name {
				return value
			}
			return ""
		}
	}
	for _, c := range []struct {
		name, types, display, want string
	}{
		{"an image on Wayland", "text/plain\nimage/jpeg\n", "WAYLAND_DISPLAY", "jpeg"},
		{"text on Wayland", "text/plain\nUTF8_STRING\n", "WAYLAND_DISPLAY", ""},
		{"an image under X", "", "DISPLAY", "png"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, "wl-paste.types"), []byte(c.types), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := imagePaster(env(c.display, ":0"), lookPath)()
			if err != nil || string(got) != c.want {
				t.Errorf("got %q, %v; want %q", got, err, c.want)
			}
		})
	}
	if imagePaster(env("TERM", "xterm"), lookPath) != nil {
		t.Error("without a display there's a paster")
	}
}

func TestBackspaceOrDeleteWithASelectionDeletesOnlyTheSelection(t *testing.T) {
	shiftLeft := tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}
	for _, c := range []struct {
		name           string
		lefts, select_ int
		key            tea.KeyPressMsg
		want           string
		images         []int
	}{
		{"backspace, the selection right after a tag", 0, 4, backspace, "see [image 1]", []int{1}},
		{"delete, the selection right after a tag", 0, 4, deleteKey, "see [image 1]", []int{1}},
		{"backspace, the selection inside a tag", 4, 3, backspace, "see [image now", nil},
		{"delete, the selection over a whole tag", 4, 9, deleteKey, "see  now", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := testModel(t, &fakeAPI{})
			m.typed("see ")
			m.pasteImage(t, picture(t, 8, 8, color.White))
			m.typed(" now")
			m.repeat(left, c.lefts)
			m.repeat(shiftLeft, c.select_)
			if !m.input.HasSelection() {
				t.Fatal("nothing is selected")
			}

			m.Update(c.key)

			if got := m.input.Value(); got != c.want || !slices.Equal(m.draftNumbers(), c.images) {
				t.Errorf("got %q, draft %v; want %q, %v", got, m.draftNumbers(), c.want, c.images)
			}
		})
	}
}

func TestAPastedScreenshotIsScaledDownToWhatClaudeSees(t *testing.T) {
	m := testModel(t, &fakeAPI{})
	m.pasteImage(t, picture(t, 3136, 400, color.White))
	if len(m.draft) != 1 {
		t.Fatalf("draft %v", m.draftNumbers())
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(m.draft[0].data))
	if err != nil || config.Width != client.MaxImageSide || config.Height != 200 {
		t.Errorf("got %dx%d, %v", config.Width, config.Height, err)
	}
}

func TestAnImageOverTheAPIsLimitIsRefusedAndTheDraftKept(t *testing.T) {
	a := &fakeAPI{id: "m1"}
	m := testModel(t, a)
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), make([]byte, 4<<20)...)
	m.pasteImage(t, webp)

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

	if len(a.sent) != 0 || len(m.draft) != 1 || !strings.Contains(m.notice, "not sent: [image 1] is 4.0 MB; an image may be at most 3.75 MB") {
		t.Errorf("sent %q, draft %v, notice %q", a.sent, m.draftNumbers(), m.notice)
	}
}

func TestDeletingAWordTakesATagWholeAndNothingElse(t *testing.T) {
	var (
		ctrlBackspace = kitty("\x1b[127;5u")
		altBackspace  = kitty("\x1b[127;3u")
		ctrlW         = kitty("\x1b[119;5u")
		ctrlDelete    = kitty("\x1b[3;5~")
		altD          = kitty("\x1b[100;3u")
	)
	for _, c := range []struct {
		name, before, after string
		lefts               int
		keys                []tea.KeyPressMsg
		want                string
		images              []int
	}{
		{"backward, right after the tag", "see ", "", 0, []tea.KeyPressMsg{ctrlBackspace, altBackspace, ctrlW}, "see ", nil},
		{"backward, inside the tag", "see ", " now", 7, []tea.KeyPressMsg{ctrlBackspace, altBackspace, ctrlW}, "see  now", nil},
		{"backward, across a space after the tag", "see ", " ", 0, []tea.KeyPressMsg{ctrlBackspace, altBackspace, ctrlW}, "see ", nil},
		{"backward, a word after the tag", "", " word", 0, []tea.KeyPressMsg{ctrlBackspace, altBackspace, ctrlW}, "[image 1] ", []int{1}},
		{"forward, right before the tag", "", " now", 13, []tea.KeyPressMsg{ctrlDelete, altD}, " now", nil},
		{"forward, inside the tag", "see ", " now", 8, []tea.KeyPressMsg{ctrlDelete, altD}, "see  now", nil},
		{"forward, across a space before the tag", "see", " now", 14, []tea.KeyPressMsg{ctrlDelete, altD}, "see now", nil},
	} {
		for _, k := range c.keys {
			t.Run(c.name+", "+k.String(), func(t *testing.T) {
				m := testModel(t, &fakeAPI{})
				m.typed(c.before)
				if c.name == "forward, across a space before the tag" {
					m.typed(" ")
				}
				m.pasteImage(t, picture(t, 8, 8, color.White))
				m.typed(c.after)
				m.repeat(left, c.lefts)

				m.Update(k)

				if got := m.input.Value(); got != c.want || !slices.Equal(m.draftNumbers(), c.images) {
					t.Errorf("got %q, draft %v; want %q, %v", got, m.draftNumbers(), c.want, c.images)
				}
			})
		}
	}
}

func TestADraftContinuesFromTheSessionsHighestImageNumber(t *testing.T) {
	m := testModel(t, &fakeAPI{stored: map[string][]byte{}})
	m.events(receivedWithImages(1, "m1", "[image 1] [image 2]", "a", "b"))

	m.pasteImage(t, picture(t, 8, 8, color.White))

	if got := m.input.Value(); got != "[image 3]" {
		t.Errorf("got %q", got)
	}
}

func TestARefusedImageNumberIsRenumberedWhenSentAgain(t *testing.T) {
	a := &fakeAPI{err: errors.New("[image 1] already used in this session; the next free image number is 2")}
	m := testModel(t, a)
	m.typed("see ")
	m.pasteImage(t, picture(t, 8, 8, color.White))
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(result(cmd))
	if !strings.Contains(m.notice, "Ctrl-R sends it again with new image numbers") {
		t.Errorf("notice %q", m.notice)
	}
	m.events(receivedWithImages(1, "other", "theirs [image 1]", "x"))
	m.live, a.err, a.id = true, nil, "m2"

	_, cmd = m.Update(headMsg{head: 1})
	m.Update(result(cmd))

	if len(a.sent) != 2 || a.sent[1] != "see [image 2]" || a.images[1][0].Number != 2 {
		t.Errorf("sent %q with %v", a.sent, a.images)
	}
	if !strings.Contains(m.notice, "[image 1] is now [image 2]") {
		t.Errorf("notice %q", m.notice)
	}
}

// sentPictures is a message with data's pictures, as the server records it.
func sentPictures(position int64, id, text string, data ...[]byte) client.Event {
	var refs []string
	for i, d := range data {
		shape := `"unknown"`
		if config, err := png.DecodeConfig(bytes.NewReader(d)); err == nil {
			shape = fmt.Sprintf(`{"width":%d,"height":%d}`, config.Width, config.Height)
		}
		refs = append(refs, fmt.Sprintf(`{"number":%d,"id":"%s","mediaType":"image/png","size":%d,"dimensions":%s}`, i+1, imageID(d), len(d), shape))
	}
	return client.Event{Event: api.Event{Position: position, Type: "message-received.v1", Data: jsontext.Value(`{"messageId":"` + id + `","from":"user","text":"` + text + `","images":[` + strings.Join(refs, ",") + `]}`)}}
}

func stored(data ...[]byte) *fakeAPI {
	a := &fakeAPI{stored: map[string][]byte{}}
	for _, d := range data {
		a.stored[imageID(d)] = d
	}
	return a
}

// load hands the model every picture it has asked for and doesn't have yet.
func (m *model) load() {
	for id, asked := range maps.Clone(m.thumbs) {
		if !asked.done {
			m.Update(thumbMsg{id: id, img: thumbnail(m.api.(*fakeAPI).stored[id])})
		}
	}
}

func TestAPictureTakesOnlyTheCellsItNeeds(t *testing.T) {
	for _, c := range []struct {
		name                string
		cell                cellSize
		width, height, room int
		cols, rows          int
	}{
		{"a thin strip", cellSize{}, 1568, 30, 78, 30, 1},
		{"a hairline", cellSize{}, 1000, 1, 78, 30, 1},
		{"wide", cellSize{}, 1200, 240, 78, 30, 3},
		{"wide, limited by its rows", cellSize{}, 1200, 400, 78, 24, 4},
		{"a square", cellSize{}, 1000, 1000, 78, 8, 4},
		{"4:3", cellSize{}, 40, 30, 78, 10, 4},
		{"tall", cellSize{}, 30, 3000, 78, 1, 4},
		{"a small square, enlarged as ever", cellSize{}, 8, 8, 78, 8, 4},
		{"a small 2:1, enlarged only to ten columns", cellSize{}, 20, 10, 78, 10, 3},
		{"wider than ten columns, not enlarged", cellSize{}, 200, 10, 78, 20, 1},
		{"one pixel over a row", cellSize{}, 100, 21, 78, 10, 2},
		{"unknown", cellSize{}, 0, 0, 78, 10, 4},
		{"unknown, narrow", cellSize{}, 0, 0, 6, 6, 4},
		{"wide, narrow", cellSize{}, 1200, 240, 18, 18, 2},
		{"wide, no room", cellSize{}, 1200, 240, 0, 1, 1},
		{"other cells", cellSize{14, 30}, 1200, 240, 78, 30, 3},
		{"absurdly tall", cellSize{}, 1, 1 << 62, 78, 1, 4},
		{"absurdly wide", cellSize{}, 1 << 62, 1, 78, 30, 1},
	} {
		if cols, rows := c.cell.box(api.Dimensions{Width: c.width, Height: c.height}, c.room); cols != c.cols || rows != c.rows {
			t.Errorf("%s: got %dx%d, want %dx%d", c.name, cols, rows, c.cols, c.rows)
		}
	}
}

// drafted and sent are a model of the given width with pictures in its input, or in a message.
func drafted(t *testing.T, width int, pictures ...[]byte) *model {
	m := testModel(t, stored(pictures...))
	m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	m.typed("look")
	for _, p := range pictures {
		m.pasteImage(t, p)
	}
	return m
}

func sent(t *testing.T, width int, pictures ...[]byte) *model {
	m := testModel(t, stored(pictures...))
	m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	m.events(sentPictures(1, "m1", "look", pictures...))
	m.load()
	return m
}

func TestPicturesOfDifferentWidthsSitSideBySide(t *testing.T) {
	wide, square := picture(t, 1200, 240, color.White), picture(t, 300, 300, color.Black)
	for name, m := range map[string]*model{"drafted": drafted(t, 80, wide, square, wide), "sent": sent(t, 80, wide, square, wide)} {
		var got []image.Rectangle
		for _, im := range m.View().Images {
			got = append(got, image.Rect(im.X, 0, im.X+im.Width, im.Height))
		}
		if want := []image.Rectangle{image.Rect(1, 0, 31, 3), image.Rect(32, 0, 40, 4), image.Rect(41, 0, 71, 3)}; !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

func TestAWidePictureFitsEveryWindowAndItsBlockMatches(t *testing.T) {
	wide := picture(t, 1200, 240, color.White)
	check := func(m *model, width int, below ...string) {
		t.Helper()
		images := m.View().Images
		if len(images) != 1 {
			t.Fatalf("%d columns: got %d images", width, len(images))
		}
		im := images[0]
		if im.Width != min(30, width-2) || im.X != 1 {
			t.Errorf("%d columns: the picture takes %d from column %d", width, im.Width, im.X)
		}
		// 1200x240 in cells twice as tall as wide is a tenth as many rows as columns.
		if want := (im.Width + 9) / 10; im.Height != want {
			t.Errorf("%d columns: %d rows, want %d", width, im.Height, want)
		}
		assertBelowText(t, m, im, "", below...)
	}
	input, message := drafted(t, 80, wide), sent(t, 80, wide)
	for _, width := range []int{80, 33, 32, 31, 22, 21, 16, 12, 11, 8, 12, 25, 60} {
		for _, m := range []*model{input, message} {
			m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		}
		check(input, width, "▀")
		check(message, width, "█ ", "█"+bandIcon, "▀")
	}
}

func TestAKeptThumbnailIsSharpButNotFullSize(t *testing.T) {
	for _, c := range []struct{ width, height, wantWidth, wantHeight int }{
		{1568, 200, 784, 100},
		{1199, 100, 1199, 100},
		{1500, 1500, 214, 214},
		{300, 1500, 42, 214},
		{40, 30, 40, 30},
	} {
		if got := thumbnail(picture(t, c.width, c.height, color.White)).Bounds(); got.Dx() != c.wantWidth || got.Dy() != c.wantHeight {
			t.Errorf("%dx%d: kept %v, want %dx%d", c.width, c.height, got, c.wantWidth, c.wantHeight)
		}
	}
}

func TestPicturesTakeTheRowsOfTheTallestAndStartAtTheTop(t *testing.T) {
	thin, square := picture(t, 300, 8, color.White), picture(t, 30, 30, color.Black)
	broken := []byte("\x89PNG\r\n\x1a\nabc")
	for name, c := range map[string]struct {
		pictures [][]byte
		heights  []int
		band     int
	}{
		"thin":              {[][]byte{thin}, []int{1}, 1},
		"square":            {[][]byte{square}, []int{4}, 4},
		"thin and square":   {[][]byte{thin, square}, []int{1, 4}, 4},
		"unreadable":        {[][]byte{broken}, nil, 4},
		"thin and unread":   {[][]byte{thin, broken}, []int{1}, 4},
		"thin and thin too": {[][]byte{thin, picture(t, 200, 5, color.Black)}, []int{1, 1}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			check := func(where string, m *model, above, below string) {
				t.Helper()
				view := strings.Split(ansi.Strip(m.View().Content), "\n")
				from := slices.IndexFunc(view, func(row string) bool { return strings.Contains(row, above) })
				to := from + 1 + slices.IndexFunc(view[from+1:], func(row string) bool { return strings.Contains(row, below) })
				if got := to - from - 1; got != c.band {
					t.Errorf("%s: %d rows, want %d:\n%s", where, got, c.band, strings.Join(view, "\n"))
				}
				var heights []int
				for _, im := range m.View().Images {
					heights = append(heights, im.Height)
					if im.Y != from+1+thumbGap {
						t.Errorf("%s: a picture starts at row %d, not at the top of the box, %d", where, im.Y, from+1+thumbGap)
					}
				}
				if !slices.Equal(heights, c.heights) {
					t.Errorf("%s: heights %v, want %v", where, heights, c.heights)
				}
			}
			c.band += thumbGap
			m := testModel(t, stored(c.pictures...))
			m.typed("look")
			for _, p := range c.pictures {
				m.pasteImage(t, p)
			}
			check("the input", m, "look", "▀")

			m = testModel(t, stored(c.pictures...))
			m.events(sentPictures(1, "m1", "look", c.pictures...))
			m.load()
			c.band++ // The empty row above the footer.
			check("the sent message", m, "look", bandIcon)
		})
	}
}

func TestLoadingPicturesDoesntMoveTheText(t *testing.T) {
	var pictures [][]byte
	var history []client.Event
	for i := range 12 {
		p := picture(t, 40*(i+1), 60, color.Gray{uint8(i)})
		pictures = append(pictures, p)
		history = append(history, sentPictures(int64(2*i+1), fmt.Sprintf("p%d", i), fmt.Sprintf("picture %d", i), p), received(int64(2*i+2), fmt.Sprintf("t%d", i), fmt.Sprintf("text %d", i)))
	}
	m := testModel(t, stored(pictures...))
	m.events(history...)
	lines, shown := len(m.lines), 0
	for {
		offset, before := m.view.YOffset(), m.View().Content
		m.load()
		if m.view.YOffset() != offset || len(m.lines) != lines || m.View().Content != before {
			t.Fatalf("at row %d of %d, loading pictures moved the text to row %d of %d", offset, lines, m.view.YOffset(), len(m.lines))
		}
		shown = max(shown, len(m.View().Images))
		if offset == 0 {
			break
		}
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	}
	if shown == 0 || len(m.thumbs) != len(pictures) {
		t.Errorf("showed at most %d pictures, loaded %d of %d", shown, len(m.thumbs), len(pictures))
	}
}

func TestTheTerminalsCellSizeSetsThePicturesRows(t *testing.T) {
	p := picture(t, 100, 25, color.White)
	m := testModel(t, stored(p))
	m.pasteImage(t, p)
	m.events(sentPictures(1, "m1", "look", p))
	m.load()
	for _, c := range []struct{ cellHeight, want int }{{20, 2}, {25, 1}, {8, 4}} {
		m.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: c.cellHeight})
		images := m.View().Images
		if len(images) != 2 || images[0].Height != c.want || images[1].Height != c.want {
			t.Fatalf("cells of 10x%d: got %+v, want %d rows", c.cellHeight, images, c.want)
		}
		assertBelowText(t, m, images[0], "█look", "█  ", "█"+bandIcon, "▀")
		assertBelowText(t, m, images[1], "[image 1]", "▀")
	}
}

// rectangles are the pictures on screen, moved so that the first starts at row 0.
func (m *model) rectangles() []image.Rectangle {
	var all []image.Rectangle
	for _, im := range m.View().Images {
		all = append(all, image.Rect(im.X, im.Y, im.X+im.Width, im.Y+im.Height))
	}
	for i := len(all) - 1; i >= 0; i-- {
		all[i] = all[i].Sub(image.Pt(0, all[0].Min.Y))
	}
	return all
}

func TestPicturesWrapOntoFurtherRowsAtEveryWidth(t *testing.T) {
	strip, square := picture(t, 1400, 60, color.White), picture(t, 300, 300, color.Black)
	pictures := [][]byte{strip, strip, strip, square}
	input, message := drafted(t, 80, pictures...), sent(t, 80, pictures...)
	for _, c := range []struct {
		width int
		want  []image.Rectangle
	}{
		{80, []image.Rectangle{image.Rect(1, 0, 31, 1), image.Rect(32, 0, 62, 1), image.Rect(1, 2, 31, 3), image.Rect(32, 2, 40, 6)}},
		{103, []image.Rectangle{image.Rect(1, 0, 31, 1), image.Rect(32, 0, 62, 1), image.Rect(63, 0, 93, 1), image.Rect(94, 0, 102, 4)}},
		{102, []image.Rectangle{image.Rect(1, 0, 31, 1), image.Rect(32, 0, 62, 1), image.Rect(63, 0, 93, 1), image.Rect(1, 2, 9, 6)}},
		{63, []image.Rectangle{image.Rect(1, 0, 31, 1), image.Rect(32, 0, 62, 1), image.Rect(1, 2, 31, 3), image.Rect(32, 2, 40, 6)}},
		{62, []image.Rectangle{image.Rect(1, 0, 31, 1), image.Rect(1, 2, 31, 3), image.Rect(1, 4, 31, 5), image.Rect(32, 4, 40, 8)}},
		{20, []image.Rectangle{image.Rect(1, 0, 19, 1), image.Rect(1, 2, 19, 3), image.Rect(1, 4, 19, 5), image.Rect(1, 6, 9, 10)}},
		{80, []image.Rectangle{image.Rect(1, 0, 31, 1), image.Rect(32, 0, 62, 1), image.Rect(1, 2, 31, 3), image.Rect(32, 2, 40, 6)}},
	} {
		for name, m := range map[string]*model{"input": input, "message": message} {
			m.Update(tea.WindowSizeMsg{Width: c.width, Height: 36})
			m.load()
			if got := m.rectangles(); !slices.Equal(got, c.want) {
				t.Errorf("%s, %d columns: got %v, want %v", name, c.width, got, c.want)
				continue
			}
			// The tallest picture of the last row ends the pictures, so the block's own rows follow it.
			below := []string{"▀"}
			if m == message {
				below = []string{"█ ", "█" + bandIcon, "▀"}
			}
			view := strings.Split(ansi.Strip(m.View().Content), "\n")
			first := m.View().Images[0].Y
			end := first + c.want[3].Max.Y
			if !slices.EqualFunc(view[end:end+len(below)], below, strings.HasPrefix) || strings.Trim(view[first-1], " █") != "" {
				t.Errorf("%s, %d columns: rows %d to %d don't end the pictures:\n%s", name, c.width, first, end, strings.Join(view, "\n"))
			}
		}
	}
}

func TestADraftOfManyPicturesLeavesRoomForTheInput(t *testing.T) {
	square := picture(t, 300, 300, color.Black)
	for _, c := range []struct{ height, shown int }{{10, 0}, {15, 0}, {16, 8}, {24, 8}, {29, 8}, {30, 16}, {44, 16}, {45, 24}, {80, 30}} {
		m := testModel(t, &fakeAPI{})
		m.Update(tea.WindowSizeMsg{Width: 80, Height: c.height})
		for range 30 {
			m.pasteImage(t, square)
		}
		m.typed(" END")
		view := strings.Split(ansi.Strip(m.View().Content), "\n")
		if len(view) != c.height || !strings.Contains(view[c.height-1], "opus") {
			t.Errorf("%d rows: the status bar isn't last of %d rows:\n%s", c.height, len(view), strings.Join(view, "\n"))
		}
		if !strings.Contains(strings.Join(view, "\n"), "END") {
			t.Errorf("%d rows: the typed text is off the screen:\n%s", c.height, strings.Join(view, "\n"))
		}
		images := m.View().Images
		for _, im := range images {
			if im.Y+im.Height > c.height-2 || !strings.HasPrefix(view[c.height-2], "▀") {
				t.Errorf("%d rows: a picture at row %d leaves the input's box", c.height, im.Y)
			}
		}
		hint := fmt.Sprintf("+ %d more not shown here", 30-c.shown)
		if len(images) != c.shown || strings.Contains(strings.Join(view, "\n"), hint) != (c.shown > 0 && c.shown < 30) {
			t.Errorf("%d rows: %d pictures show, want %d:\n%s", c.height, len(images), c.shown, strings.Join(view, "\n"))
		}
	}
}

func TestOnlyTheRowsOfPicturesNearTheScreenAreFetched(t *testing.T) {
	var pictures [][]byte
	for i := range 20 {
		pictures = append(pictures, picture(t, 300, 300, color.Gray{uint8(i)}))
	}
	m := testModel(t, stored(pictures...))
	m.Update(tea.WindowSizeMsg{Width: 12, Height: 24})
	m.events(sentPictures(1, "m1", "look", pictures...))
	if n := len(m.thumbs); n == 0 || n == len(pictures) {
		t.Errorf("asked for %d of %d pictures, want only those near the screen", n, len(pictures))
	}
	for m.view.YOffset() > 0 {
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	}
	if len(m.thumbs) != len(pictures) {
		t.Errorf("scrolled to the top, asked for %d of %d pictures", len(m.thumbs), len(pictures))
	}
}

func TestACopySkipsWrappedPicturesAsItDoesOne(t *testing.T) {
	strip, square := picture(t, 1400, 60, color.White), picture(t, 300, 300, color.Black)
	var texts []string
	for _, pictures := range [][][]byte{{strip}, {strip, strip, square, square}} {
		m, copied := copying(t, 40)
		m.events(sentPictures(1, "m1", "look", pictures...), received(2, "m2", "after"))
		dragCopy(t, m, 0, 0, 39, m.ends[1]-1)
		texts = append(texts, *copied...)
	}
	if len(texts) != 2 || texts[0] != texts[1] || !strings.HasPrefix(texts[0], "look\n") || !strings.HasSuffix(texts[0], "\nafter") {
		t.Errorf("copied %q, want the same text with one picture and with wrapped ones", texts)
	}
}

func TestAThumbnailIsCutOffAtTheViewsTop(t *testing.T) {
	data := picture(t, 300, 300, color.White)
	m := testModel(t, stored(data))
	m.events(sentPictures(1, "m1", "look", data), appendedTo(2, "a1", numbered("line", 40)))
	m.atEnd = false
	m.view.GotoTop()
	m.fetch()
	m.load()
	shown := m.View().Images
	if len(shown) != 1 {
		t.Fatalf("set up: %d pictures", len(shown))
	}
	top, rows := shown[0].Y, shown[0].Height
	for offset := range top + rows + 1 {
		m.scrollTo(offset)
		got := m.View().Images
		if offset == top+rows {
			if len(got) != 0 {
				t.Errorf("at %d, scrolled past it, %d pictures show", offset, len(got))
			}
		} else if len(got) != 1 || got[0].Y != top-offset || got[0].Height != rows || *got[0].Clip != image.Rect(0, 0, m.width, m.view.Height()) {
			t.Errorf("at %d, got %+v", offset, got)
		}
	}
}
