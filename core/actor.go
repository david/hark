package core

import (
	"encoding/json/v2"
	"fmt"
	"regexp"
	"strings"
	"uuid"
)

type Actor struct {
	value string
}

func SystemActor() Actor {
	return Actor{"system"}
}

func UserActor() Actor {
	return Actor{"user"}
}

func SessionActor(id uuid.UUID) Actor {
	return Actor{"session:" + id.String()}
}

func (a Actor) IsSession() bool {
	return strings.HasPrefix(a.value, "session:")
}

func (a Actor) String() string {
	return a.value
}

func (a Actor) MarshalText() ([]byte, error) {
	return []byte(a.value), nil
}

var clientLabelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

type ClientLabel struct {
	value string
}

func NoClient() ClientLabel {
	return ClientLabel{"none"}
}

func ParseClientLabel(raw string) (ClientLabel, error) {
	if !clientLabelPattern.MatchString(raw) || raw == "none" {
		return ClientLabel{}, fmt.Errorf("invalid client label %q: want 1-64 of a-z, 0-9, '.', '_' or '-', starting with a letter or digit, and not \"none\"", raw)
	}
	return ClientLabel{raw}, nil
}

func (c ClientLabel) MarshalText() ([]byte, error) {
	return []byte(c.value), nil
}

func ParseActor(raw string) (Actor, error) {
	if raw == "user" || raw == "system" {
		return Actor{raw}, nil
	}
	if id, ok := strings.CutPrefix(raw, "session:"); ok {
		if parsed, err := uuid.Parse(id); err == nil && parsed.String() == id {
			return Actor{raw}, nil
		}
	}
	return Actor{}, fmt.Errorf("invalid actor %q", raw)
}

// Metadata is what ParseMetadata reads.
func Metadata(actor Actor, client ClientLabel) (string, error) {
	data, err := Encode(metadata{Actor: actor, Client: client})
	return string(data), err
}

func ParseMetadata(raw []byte) (Actor, ClientLabel, error) {
	var meta struct {
		Actor  string `json:"actor"`
		Client string `json:"client"`
	}
	if err := json.Unmarshal(raw, &meta, json.RejectUnknownMembers(true)); err != nil {
		return Actor{}, ClientLabel{}, err
	}
	actor, err := ParseActor(meta.Actor)
	if err != nil {
		return Actor{}, ClientLabel{}, err
	}
	if meta.Client == "none" {
		return actor, NoClient(), nil
	}
	client, err := ParseClientLabel(meta.Client)
	return actor, client, err
}
