package events

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// ImageID is the sha256 of an image's bytes, in lowercase hex, so the same picture is stored once.
type ImageID struct {
	value string
}

func ImageIDOf(data []byte) ImageID {
	sum := sha256.Sum256(data)
	return ImageID{hex.EncodeToString(sum[:])}
}

func ParseImageID(raw string) (ImageID, error) {
	if len(raw) != sha256.Size*2 || strings.ToLower(raw) != raw {
		return ImageID{}, fmt.Errorf("invalid image id %q: want a sha256 in lowercase hex", raw)
	}
	if _, err := hex.DecodeString(raw); err != nil {
		return ImageID{}, fmt.Errorf("invalid image id %q: want a sha256 in lowercase hex", raw)
	}
	return ImageID{raw}, nil
}

func (id ImageID) String() string {
	return id.value
}

func (id ImageID) MarshalText() ([]byte, error) {
	return []byte(id.value), nil
}

func (id *ImageID) UnmarshalText(raw []byte) (err error) {
	*id, err = ParseImageID(string(raw))
	return err
}

// ImageMediaType is one of the image formats Claude reads.
type ImageMediaType struct {
	value string
}

var imageMediaTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

func ParseImageMediaType(raw string) (ImageMediaType, error) {
	if !slices.Contains(imageMediaTypes, raw) {
		return ImageMediaType{}, fmt.Errorf("invalid image media type %q: want %s", raw, strings.Join(imageMediaTypes, ", "))
	}
	return ImageMediaType{raw}, nil
}

// SniffImageMediaType tells an image's format from its bytes, never from what a client claims.
func SniffImageMediaType(data []byte) (ImageMediaType, error) {
	sniffed := http.DetectContentType(data)
	if !slices.Contains(imageMediaTypes, sniffed) {
		return ImageMediaType{}, fmt.Errorf("not a PNG, JPEG, GIF or WebP image (%s)", sniffed)
	}
	return ImageMediaType{sniffed}, nil
}

func (t ImageMediaType) String() string {
	return t.value
}

func (t ImageMediaType) MarshalText() ([]byte, error) {
	return []byte(t.value), nil
}

func (t *ImageMediaType) UnmarshalText(raw []byte) (err error) {
	*t, err = ParseImageMediaType(string(raw))
	return err
}

// ImageNumber is n in a message's [image n] tag.
type ImageNumber struct {
	value int
}

func NewImageNumber(n int) (ImageNumber, error) {
	if n < 1 {
		return ImageNumber{}, fmt.Errorf("image number %d is not positive", n)
	}
	return ImageNumber{n}, nil
}

func (n ImageNumber) Int() int {
	return n.value
}

func (n ImageNumber) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Int(int64(n.value)))
}

func (n *ImageNumber) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	value, err := decodeNumber[int](dec)
	if err != nil {
		return err
	}
	*n, err = NewImageNumber(value)
	return err
}

// ImageSize is an image's size in bytes.
type ImageSize struct {
	value int64
}

func NewImageSize(bytes int64) (ImageSize, error) {
	if bytes < 1 {
		return ImageSize{}, fmt.Errorf("image size %d is not positive", bytes)
	}
	return ImageSize{bytes}, nil
}

func (s ImageSize) Int() int64 {
	return s.value
}

func (s ImageSize) MarshalJSONTo(enc *jsontext.Encoder) error {
	return enc.WriteToken(jsontext.Int(s.value))
}

func (s *ImageSize) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	value, err := decodeNumber[int64](dec)
	if err != nil {
		return err
	}
	*s, err = NewImageSize(value)
	return err
}

// Image is a reference to an image a message carries; its bytes are stored apart from the events, by ID.
type Image struct {
	Number     ImageNumber     `json:"number"`
	ID         ImageID         `json:"id"`
	MediaType  ImageMediaType  `json:"mediaType"`
	Size       ImageSize       `json:"size"`
	Dimensions ImageDimensions `json:"dimensions"`
}

// ImageList may be empty; the set flag keeps its Go zero value invalid.
type ImageList struct {
	set    bool
	images []Image
}

func NoImages() ImageList {
	return ImageList{set: true}
}

func NewImageList(images []Image) (ImageList, error) {
	var numbers []int
	for _, image := range images {
		if image.Number == (ImageNumber{}) || image.ID == (ImageID{}) || image.MediaType == (ImageMediaType{}) || image.Size == (ImageSize{}) || image.Dimensions == (ImageDimensions{}) {
			return ImageList{}, errors.New("an image reference is incomplete")
		}
		if slices.Contains(numbers, image.Number.Int()) {
			return ImageList{}, fmt.Errorf("two images are numbered %d", image.Number.Int())
		}
		numbers = append(numbers, image.Number.Int())
	}
	if len(images) == 0 {
		return NoImages(), nil
	}
	return ImageList{true, slices.Clone(images)}, nil
}

func (l ImageList) Images() []Image {
	return slices.Clone(l.images)
}

func (l ImageList) MarshalJSONTo(enc *jsontext.Encoder) error {
	return json.MarshalEncode(enc, append([]Image{}, l.images...))
}

func (l *ImageList) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() != '[' {
		return errors.New("images must be an array")
	}
	var images []Image
	if err := json.UnmarshalDecode(dec, &images, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	list, err := NewImageList(images)
	*l = list
	return err
}
