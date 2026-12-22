package main

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type clock struct {
	format string
	zone   *time.Location
}

// stamp is "" for a time that isn't known. The format was checked when it was loaded.
func (c clock) stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	s, _ := strftime(c.format, t.In(c.zone))
	return s
}

var timeCodes = map[rune]string{
	'Y': "2006", 'y': "06", 'm': "01", 'd': "02", 'e': "_2", 'b': "Jan", 'B': "January", 'a': "Mon", 'A': "Monday",
	'H': "15", 'I': "03", 'M': "04", 'S': "05", 'p': "PM", 'Z': "MST",
}

// The codes a "-" may drop the leading zero of.
const zeroPadded = "ymdHIMS"

// strftime formats each code on its own, so the text around the codes is never read as a Go time layout.
func strftime(format string, t time.Time) (string, error) {
	var b strings.Builder
	for {
		text, rest, found := strings.Cut(format, "%")
		b.WriteString(text)
		if !found {
			return b.String(), nil
		}
		flag := ""
		if after, unpadded := strings.CutPrefix(rest, "-"); unpadded {
			flag, rest = "-", after
		}
		if rest == "" && flag == "" {
			return "", errors.New(`a "%" ends it; write "%%" for a %`)
		}
		if rest == "" {
			return "", errors.New(`unknown code %-`)
		}
		code, size := utf8.DecodeRuneInString(rest)
		switch layout, ok := timeCodes[code]; {
		case code == '%' && flag == "":
			b.WriteByte('%')
		case ok && flag == "":
			b.WriteString(t.Format(layout))
		case ok && strings.ContainsRune(zeroPadded, code):
			b.WriteString(strings.TrimPrefix(t.Format(layout), "0"))
		default:
			return "", fmt.Errorf("unknown code %%%s%c", flag, code)
		}
		format = rest[size:]
	}
}
