// Package conversations has what a server and a runner said to each other during a turn, as versions of hark had them say
// it. Servers and runners of today must still understand each of them. A version that changes what they say adds one, and
// none is ever changed. One that begins with a start has what the runner was given on its stdin; only the secrets, the
// token and the paths in it were replaced.
package conversations

import (
	"bytes"
	"embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"reflect"
)

//go:embed *.jsonl
var files embed.FS

type Conversation struct {
	Name  string
	Lines []Line
}

// Line is a start, an order, or a record with its answer.
type Line struct {
	Start  jsontext.Value `json:"start"`
	Order  jsontext.Value `json:"order"`
	Record jsontext.Value `json:"record"`
	Answer jsontext.Value `json:"answer"`
}

func All() ([]Conversation, error) {
	entries, err := files.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var all []Conversation
	for _, entry := range entries {
		data, err := files.ReadFile(entry.Name())
		if err != nil {
			return nil, err
		}
		c := Conversation{Name: entry.Name()}
		for text := range bytes.Lines(data) {
			var line Line
			if err := json.Unmarshal(text, &line, json.RejectUnknownMembers(true)); err != nil {
				return nil, fmt.Errorf("%s, line %d: %w", c.Name, len(c.Lines)+1, err)
			}
			c.Lines = append(c.Lines, line)
		}
		all = append(all, c)
	}
	return all, nil
}

// Missing says where got lacks something that said has, or has another value there, and nothing if it only adds to it.
func Missing(said, got []byte) (string, error) {
	var a, b any
	if err := json.Unmarshal(said, &a); err != nil {
		return "", err
	}
	if err := json.Unmarshal(got, &b); err != nil {
		return "", err
	}
	return missing("", a, b), nil
}

func missing(at string, said, got any) string {
	switch said := said.(type) {
	case map[string]any:
		got, ok := got.(map[string]any)
		if !ok {
			break
		}
		for name, value := range said {
			other, ok := got[name]
			if !ok {
				return at + "/" + name + " is gone"
			}
			if m := missing(at+"/"+name, value, other); m != "" {
				return m
			}
		}
		return ""
	case []any:
		got, ok := got.([]any)
		if !ok || len(got) != len(said) {
			break
		}
		for i, value := range said {
			if m := missing(fmt.Sprintf("%s/%d", at, i), value, got[i]); m != "" {
				return m
			}
		}
		return ""
	default:
		if reflect.DeepEqual(said, got) {
			return ""
		}
	}
	return fmt.Sprintf("%s was %v and is %v", at, said, got)
}
