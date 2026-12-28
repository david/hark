package events

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
)

// ImageDimensions are an image's width and height in pixels, or "unknown" when they can't be read from its bytes.
type ImageDimensions struct {
	unknown       bool
	width, height int
}

func UnknownImageDimensions() ImageDimensions {
	return ImageDimensions{unknown: true}
}

func NewImageDimensions(width, height int) (ImageDimensions, error) {
	if width < 1 || height < 1 {
		return ImageDimensions{}, fmt.Errorf("image dimensions %dx%d are not positive", width, height)
	}
	return ImageDimensions{width: width, height: height}, nil
}

// ReadImageDimensions reads them from the header of a PNG, JPEG or GIF. Those of any other image, such as a WebP, or
// of a broken one are unknown.
func ReadImageDimensions(data []byte) ImageDimensions {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return UnknownImageDimensions()
	}
	dimensions, err := NewImageDimensions(config.Width, config.Height)
	if err != nil {
		return UnknownImageDimensions()
	}
	return dimensions
}

type imageDimensionsJSON struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (d ImageDimensions) MarshalJSONTo(enc *jsontext.Encoder) error {
	if d.unknown {
		return enc.WriteToken(jsontext.String("unknown"))
	}
	return json.MarshalEncode(enc, imageDimensionsJSON{d.width, d.height})
}

func (d *ImageDimensions) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == '"' {
		token, err := dec.ReadToken()
		if err != nil {
			return err
		}
		if token.String() != "unknown" {
			return errors.New(`image dimensions are {"width","height"} or "unknown"`)
		}
		*d = UnknownImageDimensions()
		return nil
	}
	var raw imageDimensionsJSON
	if err := json.UnmarshalDecode(dec, &raw, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	dimensions, err := NewImageDimensions(raw.Width, raw.Height)
	*d = dimensions
	return err
}
