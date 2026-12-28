package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	"github.com/david/hark/hark-server/internal/core"
)

// FileContent is whether a changed file is UTF-8 text, which the session reloads, or not, which it can't.
type FileContent struct {
	value string
}

const (
	textContent    = "text"
	notTextContent = "not-text"
)

func TextContent() FileContent {
	return FileContent{textContent}
}

func NotTextContent() FileContent {
	return FileContent{notTextContent}
}

func ParseFileContent(raw string) (FileContent, error) {
	if raw != textContent && raw != notTextContent {
		return FileContent{}, fmt.Errorf(`content must be "text" or "not-text", not %q`, raw)
	}
	return FileContent{raw}, nil
}

func (c FileContent) IsText() bool {
	return c.value == textContent
}

func (c FileContent) String() string {
	return c.value
}

func (c FileContent) MarshalText() ([]byte, error) {
	return []byte(c.value), nil
}

func (c *FileContent) UnmarshalText(raw []byte) (err error) {
	*c, err = ParseFileContent(string(raw))
	return err
}

// SkillNames is a list of skills that may be empty; the set flag keeps its Go zero value invalid.
type SkillNames struct {
	set   bool
	names []SkillName
}

func NewSkillNames(names []SkillName) (SkillNames, error) {
	for i, name := range names {
		if name.value == "" {
			return SkillNames{}, errors.New("a skill name is blank")
		}
		if slices.Contains(names[:i], name) {
			return SkillNames{}, fmt.Errorf("skill %q is listed twice", name)
		}
	}
	return SkillNames{set: true, names: slices.Clone(names)}, nil
}

func (n SkillNames) Names() []SkillName {
	return slices.Clone(n.names)
}

func (n SkillNames) MarshalJSONTo(enc *jsontext.Encoder) error {
	if !n.set {
		return errors.New("the skill names are not set")
	}
	return json.MarshalEncode(enc, append([]SkillName{}, n.names...))
}

func (n *SkillNames) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '[' {
		return errors.New("skill names must be a list")
	}
	var names []SkillName
	if err := json.UnmarshalDecode(dec, &names); err != nil {
		return err
	}
	list, err := NewSkillNames(names)
	*n = list
	return err
}

// FileChangeSent ties a message to the watched file whose change it told the session of, so a client knows the
// message without reading its text.
type FileChangeSent struct {
	SessionID SessionID   `json:"sessionId"`
	MessageID MessageID   `json:"messageId"`
	Path      FilePath    `json:"path"`
	Content   FileContent `json:"content"`
}

func (FileChangeSent) Type() string {
	return "file-change-sent.v1"
}

func (e FileChangeSent) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.MessageID.Tag()}
}

// CatalogChangeSent ties a message to the skill catalog changes it told the session of: what it was told, which
// leaves out skills it watches, not the catalog's whole difference, which context-loaded holds.
type CatalogChangeSent struct {
	SessionID SessionID  `json:"sessionId"`
	MessageID MessageID  `json:"messageId"`
	Added     SkillNames `json:"added"`
	Changed   SkillNames `json:"changed"`
	Removed   SkillNames `json:"removed"`
}

func (CatalogChangeSent) Type() string {
	return "catalog-change-sent.v1"
}

func (e CatalogChangeSent) Tags() []core.Tag {
	return []core.Tag{e.SessionID.Tag(), e.MessageID.Tag()}
}
