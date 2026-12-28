package api

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

// The tests write what was read again, to compare it with what was sent.
func (o Or[T]) MarshalJSONTo(enc *jsontext.Encoder) error {
	if !o.Known {
		return enc.WriteToken(jsontext.Null)
	}
	return json.MarshalEncode(enc, o.Value)
}
