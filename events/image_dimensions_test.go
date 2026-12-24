package events

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"testing"
)

func TestImageDimensionsAreReadFromTheHeader(t *testing.T) {
	want, err := NewImageDimensions(300, 7)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewPaletted(image.Rect(0, 0, 300, 7), color.Palette{color.Black, color.White})
	for name, encode := range map[string]func(io.Writer) error{
		"png":  func(w io.Writer) error { return png.Encode(w, img) },
		"jpeg": func(w io.Writer) error { return jpeg.Encode(w, img, nil) },
		"gif":  func(w io.Writer) error { return gif.Encode(w, img, nil) },
	} {
		var b bytes.Buffer
		if err := encode(&b); err != nil {
			t.Fatal(err)
		}
		if got := ReadImageDimensions(b.Bytes()); got != want {
			t.Errorf("%s: got %+v", name, got)
		}
		if got := ReadImageDimensions(b.Bytes()[:8]); got != UnknownImageDimensions() {
			t.Errorf("%s cut off in its header: got %+v", name, got)
		}
	}
	for name, data := range map[string]string{"webp": "RIFF\x00\x00\x00\x00WEBPVP8 ", "nothing": "", "an empty gif": "GIF89a\x00\x00\x00\x00\x00\x00\x00"} {
		if got := ReadImageDimensions([]byte(data)); got != UnknownImageDimensions() {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}
