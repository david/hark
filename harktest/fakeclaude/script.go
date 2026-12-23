package fakeclaude

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// A script is turns of recorded lines, each ending with its result. Lines starting with # are directives:
//
//	# sleep 5ms                 pause this long after each later line of the turn
//	# exit 3 after 2 lines      exit with status 3 after writing the next 2 lines
//	# deltas 2000 "text"        that many text_delta stream events for the current content block
//	# stderr 2000 "text"        write that text that many times to stderr
//	# ignore-interrupt          acknowledge interrupts but go on, as a stuck claude would
//	# wait-for FILE             write nothing more until FILE exists, relative to the session's cwd
//	# wait-interrupt            write nothing more until an interrupt comes
//	# on-interrupt              after a turn's result: the lines an interrupted turn writes instead, up to their result
//
// Any other # line is a comment.
type block struct {
	lines           []entry
	tail            []entry
	ignoreInterrupt bool
}

type entry struct {
	raw       []byte
	directive string
	duration  time.Duration
	file      string
	count     int
	code      int
}

func parse(script []byte) ([]block, error) {
	var blocks []block
	var current block
	var message string
	index := 0
	inTail := false
	for number, raw := range bytes.Split(script, []byte("\n")) {
		text := strings.TrimSpace(string(raw))
		fail := func(format string, args ...any) error {
			return fmt.Errorf("line %d: %s", number+1, fmt.Sprintf(format, args...))
		}
		if text == "" {
			continue
		}
		if strings.HasPrefix(text, "#") {
			fields := strings.Fields(strings.TrimPrefix(text, "#"))
			if len(fields) == 0 {
				continue
			}
			switch fields[0] {
			case "sleep":
				if len(fields) != 2 {
					return nil, fail("want # sleep DURATION")
				}
				d, err := time.ParseDuration(fields[1])
				if err != nil {
					return nil, fail("%v", err)
				}
				current.lines = append(current.lines, entry{directive: "sleep", duration: d})
			case "exit":
				if len(fields) != 5 || fields[2] != "after" {
					return nil, fail("want # exit CODE after N lines")
				}
				code, err1 := strconv.Atoi(fields[1])
				count, err2 := strconv.Atoi(fields[3])
				if err1 != nil || err2 != nil || count < 1 {
					return nil, fail("want # exit CODE after N lines")
				}
				current.lines = append(current.lines, entry{directive: "exit", code: code, count: count})
			case "deltas":
				_, rest, _ := strings.Cut(strings.TrimPrefix(text, "#"), "deltas")
				countText, quoted, _ := strings.Cut(strings.TrimSpace(rest), " ")
				count, err := strconv.Atoi(countText)
				var piece string
				if err == nil {
					err = json.Unmarshal([]byte(strings.TrimSpace(quoted)), &piece)
				}
				if err != nil || message == "" {
					return nil, fail(`want # deltas N "text" after a message_start`)
				}
				pieceJSON, _ := json.Marshal(piece)
				for range count {
					current.lines = append(current.lines, entry{raw: fmt.Appendf(nil,
						`{"type":"stream_event","event":{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":%s}},"session_id":"","parent_tool_use_id":null,"api_message_id":%q}`,
						index, pieceJSON, message)})
				}
			case "stderr":
				_, rest, _ := strings.Cut(text, "stderr")
				countText, quoted, _ := strings.Cut(strings.TrimSpace(rest), " ")
				count, err := strconv.Atoi(countText)
				var piece string
				if err == nil {
					err = json.Unmarshal([]byte(strings.TrimSpace(quoted)), &piece)
				}
				if err != nil {
					return nil, fail(`want # stderr N "text"`)
				}
				current.lines = append(current.lines, entry{directive: "stderr", raw: []byte(strings.Repeat(piece, count))})
			case "ignore-interrupt":
				current.ignoreInterrupt = true
			case "wait-for":
				if len(fields) != 2 {
					return nil, fail("want # wait-for FILE")
				}
				current.lines = append(current.lines, entry{directive: "wait-for", file: fields[1]})
			case "wait-interrupt":
				current.lines = append(current.lines, entry{directive: "wait-interrupt"})
			case "on-interrupt":
				if len(blocks) == 0 || len(current.lines) > 0 || inTail {
					return nil, fail("# on-interrupt must follow a turn's result")
				}
				current = blocks[len(blocks)-1]
				blocks = blocks[:len(blocks)-1]
				inTail = true
			}
			continue
		}
		var e struct {
			Type  string `json:"type"`
			Event struct {
				Type    string `json:"type"`
				Index   int    `json:"index"`
				Message struct {
					ID string `json:"id"`
				} `json:"message"`
			} `json:"event"`
		}
		if !jsontext.Value(text).IsValid() {
			return nil, fail("not JSON")
		}
		var envelope struct {
			Type string `json:"type"`
		}
		json.Unmarshal([]byte(text), &envelope)
		e.Type = envelope.Type
		if e.Type == "stream_event" {
			json.Unmarshal([]byte(text), &e)
		}
		switch e.Event.Type {
		case "message_start":
			message = e.Event.Message.ID
		case "content_block_start":
			index = e.Event.Index
		}
		if inTail {
			current.tail = append(current.tail, entry{raw: []byte(text)})
		} else {
			current.lines = append(current.lines, entry{raw: []byte(text)})
		}
		if e.Type == "result" {
			blocks = append(blocks, current)
			current, inTail = block{}, false
		}
	}
	if len(current.lines) > 0 || inTail {
		return nil, fmt.Errorf("the last turn has no result line")
	}
	return blocks, nil
}
