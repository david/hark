package scripted

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/david/hark/hark-runner/protocol"
)

type step struct {
	kind string
	text string
	// calls run at the same time.
	calls []protocol.BashCall
}

type turn []step

func Check(script string) error {
	_, err := parse(script)
	return err
}

func parse(script string) ([]turn, error) {
	var turns []turn
	var current turn
	ranBash := false
	end := func(line int) error {
		ranBash = false
		if len(current) == 0 {
			return fmt.Errorf("script line %d: turn %d has no steps", line, len(turns)+1)
		}
		turns = append(turns, current)
		current = nil
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(script, "\n"), "\n")
	for i, line := range lines {
		number := i + 1
		if line == "---" {
			if err := end(number); err != nil {
				return nil, err
			}
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		s, err := parseStep(line)
		if err == nil && s.kind == "reply-stdout" && !ranBash {
			err = errors.New("reply-stdout needs an earlier bash step in its turn")
		}
		if err != nil {
			return nil, fmt.Errorf("script line %d: %w", number, err)
		}
		ranBash = ranBash || s.kind == "bash"
		current = append(current, s)
	}
	if err := end(len(lines)); err != nil {
		return nil, err
	}
	return turns, nil
}

func parseStep(line string) (step, error) {
	kind, arg, _ := strings.Cut(line, " ")
	switch kind {
	case "reply", "stream", "fail":
		if strings.TrimSpace(arg) == "" {
			return step{}, fmt.Errorf("%s needs text", kind)
		}
		return step{kind: kind, text: arg}, nil
	case "reply-stdout", "reply-input":
		if arg != "" {
			return step{}, fmt.Errorf("%s takes no argument", kind)
		}
		return step{kind: kind}, nil
	case "bash":
		if !strings.HasPrefix(arg, "[") {
			arg = "[" + arg + "]"
		}
		var calls []protocol.BashCall
		if err := json.Unmarshal([]byte(arg), &calls, json.RejectUnknownMembers(true)); err != nil {
			return step{}, fmt.Errorf("bash needs {\"command\",\"description\",\"env\",\"stdin\"}, or an array of them: %w", err)
		}
		if len(calls) == 0 {
			return step{}, errors.New("bash needs a command")
		}
		for _, call := range calls {
			if strings.TrimSpace(call.Command) == "" {
				return step{}, errors.New("bash needs a command")
			}
			if strings.TrimSpace(call.Description) == "" {
				return step{}, errors.New("bash needs a description")
			}
		}
		return step{kind: kind, calls: calls}, nil
	default:
		return step{}, fmt.Errorf("unknown step %q (want bash, reply, stream, reply-stdout, reply-input or fail)", kind)
	}
}
