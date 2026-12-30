package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const trailing = ".,:;!?…"

var (
	urls  = regexp.MustCompile("[A-Za-z][A-Za-z0-9+.-]*://[^\\s\"'`<>“”‘’«»│|]+")
	paths = regexp.MustCompile("[\\p{L}\\p{N}_.@~+%=:$-]*/[^\\s\"'`<>“”‘’«»│|,;]*")
)

// wordAt is the word around a byte of the text: a whole URL or path, else what is between spaces, quotes, brackets and
// commas. It is empty on anything else.
func wordAt(text string, at int) (int, int) {
	from, to := expand(text, at, func(i int, r rune) bool { return !unicode.IsSpace(r) })
	if from == to {
		return at, at
	}
	for _, pattern := range []*regexp.Regexp{urls, paths} {
		for _, found := range pattern.FindAllStringIndex(text[from:to], -1) {
			if a, b := trimWord(text, from+found[0], from+found[1]); a <= at && at < b {
				return a, b
			}
		}
	}
	from, to = expand(text, at, func(i int, r rune) bool { return inWord(text, i, r) })
	if from, to = trimWord(text, from, to); at < from || at >= to {
		return at, at
	}
	return from, to
}

func expand(text string, at int, in func(int, rune) bool) (int, int) {
	from, to := at, at
	for to < len(text) {
		r, n := utf8.DecodeRuneInString(text[to:])
		if !in(to, r) {
			break
		}
		to += n
	}
	if from == to {
		return at, at
	}
	for from > 0 {
		r, n := utf8.DecodeLastRuneInString(text[:from])
		if !in(from-n, r) {
			break
		}
		from -= n
	}
	return from, to
}

func inWord(text string, i int, r rune) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:i])
	_, n := utf8.DecodeRuneInString(text[i:])
	after, _ := utf8.DecodeRuneInString(text[i+n:])
	switch {
	case unicode.IsSpace(r):
		return false
	case r == '\'' || r == '’':
		return unicode.IsLetter(before) && unicode.IsLetter(after)
	case r == ',':
		return unicode.IsDigit(before) && unicode.IsDigit(after)
	case r == '-':
		return !typedDash(text, i)
	}
	return !strings.ContainsRune("\"`“”‘«»()[]{}<>;|│—、。，！？「」『』（）", r)
}

// typedDash is whether the hyphen here is one of two that stand for a dash. Between letters only, as flags have them
// too.
func typedDash(text string, i int) bool {
	for j := max(0, i-1); j <= i; j++ {
		if strings.HasPrefix(text[j:], "--") {
			before, _ := utf8.DecodeLastRuneInString(text[:j])
			after, _ := utf8.DecodeRuneInString(text[j+2:])
			return unicode.IsLetter(before) && unicode.IsLetter(after)
		}
	}
	return false
}

var closers = map[rune]rune{')': '(', ']': '[', '}': '{'}

func trimWord(text string, from, to int) (int, int) {
	for from < to {
		word := text[from:to]
		first, n := utf8.DecodeRuneInString(word)
		last, m := utf8.DecodeLastRuneInString(word)
		opener := closers[last]
		switch {
		case strings.ContainsRune(trailing, last):
			to -= m
		case opener != 0 && strings.Count(word, string(last)) > strings.Count(word, string(opener)):
			to -= m
		case strings.ContainsRune(",:;!?", first):
			from += n
		case len(word) > 2 && first == '*' && last == '*':
			from, to = from+n, to-m
		default:
			return from, to
		}
	}
	return from, to
}

// Abbreviations whose full stop doesn't end a sentence, and those whose doesn't when a small letter follows.
var (
	abbreviations = regexp.MustCompile(`(?i)(^|[^\pL])(e\.g|i\.e|vs|cf|approx|mrs?|ms|dr|prof|fig|incl|resp)\.$`)
	maybeEnds     = regexp.MustCompile(`(?i)(^|[^\pL])(etc|al|ca|st)\.$|(\.\.\.|…)$`)
)

// sentenceAt is the sentence around a byte of the text, guessed from its punctuation. The spaces after a sentence
// count as its own.
func sentenceAt(text string, at int) (int, int) {
	from := 0
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		i += n
		wide := strings.ContainsRune("。！？", r)
		if !wide && !strings.ContainsRune(".!?…", r) {
			continue
		}
		end := i + len(text[i:]) - len(strings.TrimLeft(text[i:], ".!?…。！？"))
		stop := end
		end += len(text[end:]) - len(strings.TrimLeft(text[end:], "\"'”’)]»*_`」』）"))
		next := strings.TrimLeftFunc(text[end:], unicode.IsSpace)
		start := len(text) - len(next)
		i = end
		if next != "" && !wide {
			follows, _ := utf8.DecodeRuneInString(next)
			small := unicode.IsLower(follows)
			if start == end || abbreviations.MatchString(text[from:stop]) || small && (end > stop || maybeEnds.MatchString(text[from:stop])) {
				continue
			}
		}
		if at < start || next == "" {
			return trimSpaces(text, from, end)
		}
		from, i = start, start
	}
	return trimSpaces(text, from, len(text))
}

// stopsAt is the punctuation at a byte of the text that a selection of words takes with the word before it.
func stopsAt(text string, from int) (int, int) {
	return from, len(text) - len(strings.TrimLeft(text[from:], ".!?…"))
}

func lineAt(text string, at int) (int, int) {
	from := strings.LastIndexByte(text[:at], '\n') + 1
	if n := strings.IndexByte(text[at:], '\n'); n >= 0 {
		return from, at + n
	}
	return from, len(text)
}

func trimSpaces(text string, from, to int) (int, int) {
	to = from + len(strings.TrimRightFunc(text[from:to], unicode.IsSpace))
	return to - len(strings.TrimLeftFunc(text[from:to], unicode.IsSpace)), to
}

// A block keeps its first line's indent.
func trimLines(text string) (int, int) {
	to := len(strings.TrimRightFunc(text, unicode.IsSpace))
	return min(to, len(text)-len(strings.TrimLeft(text, "\n"))), to
}
