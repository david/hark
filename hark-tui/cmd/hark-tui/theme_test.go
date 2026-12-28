package main

import (
	"image/color"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/david/hark/hark-client/conversation"
)

func TestAReplyIsColouredByRole(t *testing.T) {
	const (
		dim       = "\x1b[2m"
		yellow    = "\x1b[33m"
		italicYel = "\x1b[3;33m"
		cyanLink  = "\x1b[4;36m"
		blueLink  = "\x1b[4;34m"
		blue      = "\x1b[34m"
		cyan      = "\x1b[36m"
		reset     = "\x1b[m"
	)
	for _, test := range []struct {
		name, text, want string
	}{
		{"emphasis is yellow and italic", "an *emphasis*", "an " + italicYel + "emphasis" + reset},
		{"a quote's text is yellow and its bar dim", "> quoted", dim + "│ " + reset + yellow + "quoted" + reset},
		{"a link's text is cyan and its URL blue, both underlined", "[docs](https://e.com)",
			cyanLink + "docs" + reset + blueLink + " (https://e.com)" + reset},
		{"a bare URL is blue and underlined", "see https://e.com", "see " + blueLink + "https://e.com" + reset},
		{"an autolink is blue and underlined", "<https://e.com>", blueLink + "https://e.com" + reset},
		{"bullets are blue and item text normal", "- one\n  - two",
			blue + "·" + reset + " one\n  " + blue + "◦" + reset + " two"},
		{"numbers are cyan and item text normal", "1. first\n2. second",
			cyan + "1." + reset + " first\n" + cyan + "2." + reset + " second"},
		{"bold stays bold", "**bold**", "\x1b[1mbold" + reset},
		{"headings stay bold, the first underlined", "# One\n\n## Two", "\x1b[1;4mOne" + reset + "\n\n\x1b[1mTwo" + reset},
		{"inline code stays green", "`code`", "\x1b[32mcode" + reset},
		{"a code block stays green", "```\nfn\n```", "  \x1b[32mfn" + reset},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := colored.render(&conversation.Item{Kind: conversation.AssistantText, Text: test.text}, 0); got != margined(test.want) {
				t.Errorf("got\n%q\nwant\n%q", got, test.want)
			}
		})
	}
}

func TestTheDefaultThemesNonBandRolesUseOnlyTheTerminals16Colours(t *testing.T) {
	roles := reflect.ValueOf(&defaultTheme).Elem()
	for i := range roles.NumField() {
		f := roles.Field(i)
		if f.Type() != reflect.TypeFor[look]() {
			continue
		}
		l := reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Interface().(look)
		for _, c := range []color.Color{l.fg, l.bg} {
			if c == nil {
				continue
			}
			if b, ok := c.(ansi.BasicColor); !ok || b > 15 {
				t.Errorf("%s uses %#v, not one of the 16 colours", roles.Type().Field(i).Name, c)
			}
		}
	}
}

func TestAPlainReplyHasNoColour(t *testing.T) {
	got := reply("*a* > [b](https://e.com) https://e.com\n\n> q\n\n- c\n1. d", 0)
	if strings.Contains(got, "\x1b") {
		t.Errorf("got %q", got)
	}
}

func TestARoleCanHoldAHexColour(t *testing.T) {
	l := look{bold: true, fg: lipgloss.Color("#e5c07b")}
	if got, want := l.sgr(), "\x1b[1;38;2;229;192;123m"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := l.style().Render("x"), "\x1b[1;38;2;229;192;123mx\x1b[m"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
