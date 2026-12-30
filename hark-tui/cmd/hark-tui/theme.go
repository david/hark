package main

import (
	"image/color"

	"charm.land/bubbles/v2/textarea"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// A look is how one role is drawn. Its colours are image/color values, so a role can hold an ANSI index or a hex
// colour; the terminal's colour profile downsamples a hex one.
type look struct {
	fg, bg                                          color.Color
	bold, faint, italic, underline, strike, reverse bool
}

// Every colour and attribute hark tui draws comes from a role here. The default maps each to the terminal's own 16
// colours, so a light or a dark theme maps them. The bands, with the Markdown in them, the input's box and the status
// bar are the exception: their roles hold fixed colours chosen for a dark terminal, until light and dark themes land.
type theme struct {
	dim, failure, warning, selected                 look
	cursor                                          look
	strong, emphasis, strike, heading, title, quote look
	linkText, linkURL, bullet, number, code         look

	you, youQueued, unsent bandLook
	other, otherQueued     bandLook
	call                   bandLook
	box                    boxLook
	status, menuKey        fixedLook
}

// The fixed colours are mostly Gruvbox dark. The input's box: its fill, its text, the dimmed placeholder and the selected text's background.
// Your own messages and the input box are the same dark grey and text colour; the bands' icons are dimmer. Other
// sessions' messages are a dark purple with light text, so they aren't taken for yours, their sender on a darker one.
const (
	greyFill = "#3c3836"
	greyText = "#bdae93"
	greyIcon = "#7c6f64"

	dimGreyFill = "#32302f"
	dimGreyText = "#928374"
	dimGreyIcon = "#665c54"

	errorRed = "#fb4934"
)

// The colours of the Markdown in messages' bands, as the terminal's 16 may not be readable on their fills: bright ones,
// and muted ones for the queued bands. The colour of rules and table borders differs with the fill.
func brightMarks(dim string) marks {
	return marks{yellow: hex("#fabd2f"), cyan: hex("#8ec07c"), blue: hex("#93bccc"), green: hex("#b8bb26"), dim: hex(dim)}
}

func mutedMarks(dim string) marks {
	return marks{yellow: hex("#d79921"), cyan: hex("#7aa874"), blue: hex("#76a0ac"), green: hex("#a5a31c"), dim: hex(dim)}
}

type boxLook struct{ fill, text, placeholder, selected color.Color }

// A fixed look is a foreground chosen for a dark terminal, like the bands' colours.
type fixedLook look

var defaultTheme = theme{
	dim:      look{faint: true},
	failure:  look{fg: ansi.Red},
	warning:  look{fg: ansi.Yellow},
	selected: look{reverse: true},
	cursor:   look{fg: ansi.White},
	strong:   look{bold: true},
	emphasis: look{italic: true, fg: ansi.Yellow},
	strike:   look{strike: true},
	heading:  look{bold: true},
	title:    look{bold: true, underline: true},
	quote:    look{fg: ansi.Yellow},
	linkText: look{underline: true, fg: ansi.Cyan},
	linkURL:  look{underline: true, fg: ansi.Blue},
	bullet:   look{fg: ansi.Blue},
	number:   look{fg: ansi.Cyan},
	code:     look{fg: ansi.Green},

	you:       bandLook{fill: hex(greyFill), text: hex(greyText), icon: hex(greyIcon), marks: brightMarks("#928374")},
	youQueued: bandLook{fill: hex(dimGreyFill), text: hex(dimGreyText), icon: hex(dimGreyIcon), marks: mutedMarks(greyIcon)},
	// errorRed is under 4.5:1 on the purple, so it is a little lighter there.
	other:       bandLook{fill: hex("#43303f"), title: hex("#372733"), text: hex("#d5c4a1"), icon: hex("#b08a9b"), problem: hex("#fc7565"), marks: brightMarks("#b08a9b")},
	otherQueued: bandLook{fill: hex("#342a32"), title: hex("#2c232a"), text: hex("#a89984"), icon: hex("#7d6170"), problem: hex(errorRed), marks: mutedMarks("#7d6170")},
	// Gruvbox's darkest background and one a little lighter, both darker than the messages' greys and purples.
	call: bandLook{fill: hex("#232425"), title: hex("#1d2021"), text: hex("#d5c4a1"), icon: hex("#928374")},
	// Gruvbox's fg4, between the text and faint, which some terminals draw too dark for text read at a glance.
	status: fixedLook{fg: hex("#a89984")},
	// Gruvbox's bright orange, as the gauge's amber and red mean that little context is left.
	menuKey: fixedLook{fg: hex("#fe8019"), bold: true},
	box:     boxLook{hex(greyFill), hex(greyText), hex("#928374"), hex("#504945")},
	unsent:  bandLook{fill: hex("#5d2725"), text: hex("#ebdbb2"), icon: hex(errorRed), problem: hex(errorRed), marks: brightMarks("#a89984")},
}

// with draws o over l: o's attributes are added, and its colours replace l's.
func (l look) with(o look) look {
	l.bold, l.faint, l.italic = l.bold || o.bold, l.faint || o.faint, l.italic || o.italic
	l.underline, l.strike, l.reverse = l.underline || o.underline, l.strike || o.strike, l.reverse || o.reverse
	if o.fg != nil {
		l.fg = o.fg
	}
	if o.bg != nil {
		l.bg = o.bg
	}
	return l
}

func (l look) sgr() string {
	var s ansi.Style
	for _, a := range []struct {
		on    bool
		apply func(ansi.Style) ansi.Style
	}{
		{l.bold, ansi.Style.Bold},
		{l.faint, ansi.Style.Faint},
		{l.italic, func(s ansi.Style) ansi.Style { return s.Italic(true) }},
		{l.underline, func(s ansi.Style) ansi.Style { return s.Underline(true) }},
		{l.strike, func(s ansi.Style) ansi.Style { return s.Strikethrough(true) }},
		{l.reverse, func(s ansi.Style) ansi.Style { return s.Reverse(true) }},
	} {
		if a.on {
			s = a.apply(s)
		}
	}
	if l.fg != nil {
		s = s.ForegroundColor(l.fg)
	}
	if l.bg != nil {
		s = s.BackgroundColor(l.bg)
	}
	return s.String()
}

func (l look) style() lipgloss.Style {
	s := lipgloss.NewStyle()
	if l.bold {
		s = s.Bold(true)
	}
	if l.faint {
		s = s.Faint(true)
	}
	if l.italic {
		s = s.Italic(true)
	}
	if l.underline {
		s = s.Underline(true)
	}
	if l.strike {
		s = s.Strikethrough(true)
	}
	if l.reverse {
		s = s.Reverse(true)
	}
	if l.fg != nil {
		s = s.Foreground(l.fg)
	}
	if l.bg != nil {
		s = s.Background(l.bg)
	}
	return s
}

func (t *theme) input(s textarea.Styles) textarea.Styles {
	box := lipgloss.NewStyle().Background(t.box.fill)
	text := box.Foreground(t.box.text)
	state := textarea.StyleState{
		Base:        box,
		Text:        text,
		CursorLine:  text,
		EndOfBuffer: text,
		Placeholder: box.Foreground(t.box.placeholder),
		Prompt:      text,
		Selection:   lipgloss.NewStyle().Background(t.box.selected).Foreground(t.box.text),
	}
	s.Focused, s.Blurred = state, state
	s.Cursor.Color = t.cursor.fg
	return s
}

// A band's fill is drawn as a foreground by the █, ▅, ▄ and ▀ cells and as the background of its text and icon. title
// is the darker fill of the sender's name, which only another session's band has, and of a run of calls' line.
type bandLook struct {
	fill, title, text, icon, problem color.Color
	marks                            marks
}

// marks are the colours that Markdown's roles take in a band.
type marks struct{ yellow, cyan, blue, green, dim color.Color }

func (t theme) marked(k marks) *theme {
	t.dim = look{fg: k.dim}
	t.emphasis.fg, t.quote.fg = k.yellow, k.yellow
	t.linkText.fg, t.number.fg = k.cyan, k.cyan
	t.linkURL.fg, t.bullet.fg = k.blue, k.blue
	t.code.fg = k.green
	return &t
}

func hex(c string) color.Color { return lipgloss.Color(c) }
