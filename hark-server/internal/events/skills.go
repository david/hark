package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/david/hark/hark-server/internal/core"
)

type SkillName struct {
	value string
}

func ParseSkillName(raw string) (SkillName, error) {
	if strings.TrimSpace(raw) == "" {
		return SkillName{}, errors.New("the skill name is blank")
	}
	if strings.ContainsFunc(raw, unicode.IsControl) {
		return SkillName{}, fmt.Errorf("skill name %q contains a control character", raw)
	}
	return SkillName{raw}, nil
}

func (n SkillName) String() string {
	return n.value
}

func (n SkillName) MarshalText() ([]byte, error) {
	return []byte(n.value), nil
}

func (n *SkillName) UnmarshalText(raw []byte) (err error) {
	*n, err = ParseSkillName(string(raw))
	return err
}

// SkillDescription is "unknown" for a skill cataloged before descriptions were recorded, when it can't be read back
// from the session's prompt.
type SkillDescription struct {
	value string
}

const unknownDescription = "unknown"

func ParseSkillDescription(raw string) (SkillDescription, error) {
	if strings.TrimSpace(raw) == "" {
		return SkillDescription{}, errors.New("the skill description is blank")
	}
	if strings.ContainsFunc(raw, unicode.IsControl) {
		return SkillDescription{}, fmt.Errorf("skill description %q contains a control character", raw)
	}
	return SkillDescription{raw}, nil
}

func UnknownSkillDescription() SkillDescription {
	return SkillDescription{unknownDescription}
}

func (d SkillDescription) Known() bool {
	return d.value != unknownDescription
}

func (d SkillDescription) String() string {
	return d.value
}

func (d SkillDescription) MarshalText() ([]byte, error) {
	return []byte(d.value), nil
}

func (d *SkillDescription) UnmarshalText(raw []byte) (err error) {
	*d, err = ParseSkillDescription(string(raw))
	return err
}

type CatalogedSkill struct {
	Name        SkillName        `json:"name"`
	Description SkillDescription `json:"description"`
	Path        FilePath         `json:"path"`
	SHA256      FileHash         `json:"sha256"`
}

type catalogKind int

const (
	catalogListed catalogKind = iota + 1
	catalogUnknown
	catalogNone
)

// SkillCatalog is the skills a load recorded: a list, possibly empty; "unknown" for a past session whose list can't
// be worked out; or "none" for a load that isn't a catalog, such as hark context add, so the catalog stays the one
// before it.
type SkillCatalog struct {
	kind   catalogKind
	skills []CatalogedSkill
}

func NewSkillCatalog(skills []CatalogedSkill) (SkillCatalog, error) {
	var names []string
	for _, skill := range skills {
		if skill.Name.value == "" || skill.Description.value == "" || skill.Path.value == "" || skill.SHA256.value == "" {
			return SkillCatalog{}, errors.New("a cataloged skill needs a name, a description, a path and a sha256")
		}
		if slices.Contains(names, skill.Name.value) {
			return SkillCatalog{}, fmt.Errorf("skill %q is cataloged twice", skill.Name)
		}
		names = append(names, skill.Name.value)
	}
	return SkillCatalog{catalogListed, slices.Clone(skills)}, nil
}

func UnknownSkills() SkillCatalog {
	return SkillCatalog{kind: catalogUnknown}
}

func NoSkillCatalog() SkillCatalog {
	return SkillCatalog{kind: catalogNone}
}

func (c SkillCatalog) IsCatalog() bool {
	return c.kind == catalogListed || c.kind == catalogUnknown
}

// Skills reports false when the skills are unknown or the load is not a catalog.
func (c SkillCatalog) Skills() ([]CatalogedSkill, bool) {
	return slices.Clone(c.skills), c.kind == catalogListed
}

func (c SkillCatalog) Lookup(name string) (CatalogedSkill, bool) {
	for _, skill := range c.skills {
		if skill.Name.value == name {
			return skill, true
		}
	}
	return CatalogedSkill{}, false
}

func (c SkillCatalog) MarshalJSONTo(enc *jsontext.Encoder) error {
	switch c.kind {
	case catalogUnknown:
		return enc.WriteToken(jsontext.String("unknown"))
	case catalogNone:
		return enc.WriteToken(jsontext.String("none"))
	case catalogListed:
		return json.MarshalEncode(enc, append([]CatalogedSkill{}, c.skills...))
	}
	return errors.New("the skill catalog is not set")
}

func (c *SkillCatalog) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	switch dec.PeekKind() {
	case '"':
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		switch token.String() {
		case "unknown":
			*c = UnknownSkills()
		case "none":
			*c = NoSkillCatalog()
		default:
			return fmt.Errorf(`skills must be a list, "unknown" or "none", not %q`, token.String())
		}
		return nil
	case '[':
		var skills []CatalogedSkill
		if err := json.UnmarshalDecode(dec, &skills, json.RejectUnknownMembers(true)); err != nil {
			return err
		}
		catalog, err := NewSkillCatalog(skills)
		*c = catalog
		return err
	}
	return errors.New(`skills must be a list, "unknown" or "none"`)
}

type SkillAdded struct {
	SessionID  SessionID  `json:"sessionId"`
	TurnID     TurnID     `json:"turnId"`
	ToolCallID ToolCallID `json:"toolCallId"`
	Skill      SkillName  `json:"skill"`
	Path       FilePath   `json:"path"`
}

func (SkillAdded) Type() string {
	return "skill-added.v1"
}

func (e SkillAdded) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.TurnID.Tag(), e.ToolCallID.Tag()}
}
