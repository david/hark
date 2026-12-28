package events

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
)

type MessageIDList struct {
	ids []MessageID
}

func NewMessageIDList(ids []MessageID) (MessageIDList, error) {
	if len(ids) == 0 {
		return MessageIDList{}, errors.New("a turn consumes at least one message")
	}
	return MessageIDList{slices.Clone(ids)}, nil
}

func (l MessageIDList) IDs() []MessageID {
	return slices.Clone(l.ids)
}

func (l MessageIDList) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, l.ids)
}

func (l *MessageIDList) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '[' {
		return errors.New("message IDs must be an array")
	}
	var ids []MessageID
	if err := json.UnmarshalDecode(dec, &ids); err != nil {
		return err
	}
	list, err := NewMessageIDList(ids)
	*l = list
	return err
}
