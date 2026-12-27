package client

import (
	"bytes"
	"regexp"
)

// HasTable says whether hark.toml has settings in table, where each program had its own before they got files of their
// own. A program that left them unread would run on its defaults unnoticed. It looks at the lines alone, so that a
// mistake elsewhere in the file, which is the server's, stops no other program.
func HasTable(harkTOML []byte, table string) bool {
	name := `["']?` + regexp.QuoteMeta(table) + `["']?\s*`
	heading, key := regexp.MustCompile(`^\[+\s*`+name+`[].]`), regexp.MustCompile(`^`+name+`[.=]`)
	top, inside := true, false
	for line := range bytes.Lines(bytes.TrimPrefix(harkTOML, []byte("\ufeff"))) {
		line = bytes.TrimSpace(line)
		switch {
		case len(line) == 0 || line[0] == '#':
		case line[0] == '[':
			top, inside = false, heading.Match(line)
		case inside || top && key.Match(line):
			return true
		}
	}
	return false
}
