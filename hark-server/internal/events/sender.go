package events

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/david/hark/hark-server/internal/core"
)

type Sender struct {
	value string
}

// "system" sends what hark itself tells a session, such as a changed file it loaded.
func ParseSender(raw string) (Sender, error) {
	if raw == "user" || raw == "system" {
		return Sender{raw}, nil
	}
	if schedule, ok := strings.CutPrefix(raw, schedulePrefix); ok {
		return ParseSchedule(schedule)
	}
	id, ok := strings.CutPrefix(raw, "session:")
	if !ok {
		return Sender{}, fmt.Errorf("invalid sender %q: want \"user\", \"system\", \"session:<id>\" or \"schedule:<name>:<why>\"", raw)
	}
	if _, err := ParseSessionID(id); err != nil {
		return Sender{}, fmt.Errorf("invalid sender %q: %w", raw, err)
	}
	return Sender{raw}, nil
}

const schedulePrefix = "schedule:"

var scheduleName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ParseSchedule reads NAME:WHY, a hark schedule's name and why it fired, as the sender of its message.
func ParseSchedule(raw string) (Sender, error) {
	name, why, _ := strings.Cut(raw, ":")
	at, timed := strings.CutPrefix(why, "set-for:")
	switch {
	case !scheduleName.MatchString(name):
	case why == "check-passed", why == "gave-up", timed && oneLine(at):
		return Sender{schedulePrefix + raw}, nil
	}
	return Sender{}, fmt.Errorf("invalid schedule %q: want NAME:check-passed, NAME:gave-up or NAME:set-for:TIME", raw)
}

func oneLine(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

func (s Sender) IsSchedule() bool {
	return strings.HasPrefix(s.value, schedulePrefix)
}

func SenderOf(actor core.Actor) (Sender, error) {
	return ParseSender(actor.String())
}

func (s Sender) String() string {
	return s.value
}

func (s Sender) MarshalText() ([]byte, error) {
	return []byte(s.value), nil
}

func (s *Sender) UnmarshalText(raw []byte) (err error) {
	*s, err = ParseSender(string(raw))
	return err
}
