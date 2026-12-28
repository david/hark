package protocol_test

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/david/hark/hark-runner/protocol"
	"github.com/david/hark/hark-runner/protocol/conversations"
)

// What was once said must keep its meaning, so today's types still have each part of it, under its name.
func TestNothingThatWasEverSaidIsLost(t *testing.T) {
	all, err := conversations.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		if c.Name == "newer-than-this.jsonl" {
			continue
		}
		for i, l := range c.Lines {
			for _, part := range []struct {
				said jsontext.Value
				v    any
			}{{l.Start, &protocol.Start{}}, {l.Order, &protocol.Order{}}, {l.Record, &protocol.Record{}}, {l.Answer, &protocol.Answer{}}} {
				if part.said == nil {
					continue
				}
				if err := protocol.Decode(part.said, part.v); err != nil {
					t.Errorf("%s, line %d: %v", c.Name, i+1, err)
					continue
				}
				now, err := protocol.Encode(part.v)
				if err != nil {
					t.Fatal(err)
				}
				if missing, err := conversations.Missing(part.said, now); err != nil || missing != "" {
					t.Errorf("%s, line %d: %s %v", c.Name, i+1, missing, err)
				}
			}
		}
	}
}

func TestOnlyAServerOfAnUnknownVersionIsRefused(t *testing.T) {
	for version, want := range map[int]string{
		protocol.Version: "",
		1:                "",
		999:              "hark-x speaks runner protocol 2 and the hark server 999: update hark-x",
		0:                "hark-x speaks runner protocol 2 and the hark server an unknown one: update the hark server",
	} {
		got := ""
		if err := protocol.Check("hark-x", version); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%d: got %q, want %q", version, got, want)
		}
	}
}
