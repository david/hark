package client

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"net/http"
	"testing"
)

func encoded(t *testing.T, img image.Image, format string) []byte {
	t.Helper()
	var b bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&b, img)
	case "jpeg":
		err = jpeg.Encode(&b, img, nil)
	case "gif":
		err = gif.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func filled(w, h int, c color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	return img
}

func noise(w, h int, alpha bool) *image.NRGBA {
	r := rand.New(rand.NewPCG(1, 2))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.Uint32())
		if i%4 == 3 && !alpha {
			img.Pix[i] = 255
		}
	}
	return img
}

func prepared(t *testing.T, data []byte) (image.Config, string, []byte) {
	t.Helper()
	out, err := PrepareImage(data)
	if err != nil {
		t.Fatal(err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("the prepared image doesn't decode: %v", err)
	}
	return config, http.DetectContentType(out), out
}

func TestALongImageIsScaledDownKeepingItsFormatAndShape(t *testing.T) {
	for _, c := range []struct {
		format, mediaType  string
		w, h, wantW, wantH int
	}{
		{"png", "image/png", 3200, 1600, 1568, 784},
		{"jpeg", "image/jpeg", 1000, 4000, 392, 1568},
		{"gif", "image/png", 2000, 500, 1568, 392},
	} {
		t.Run(c.format, func(t *testing.T) {
			config, mediaType, _ := prepared(t, encoded(t, filled(c.w, c.h, color.RGBA{10, 200, 30, 255}), c.format))
			if config.Width != c.wantW || config.Height != c.wantH || mediaType != c.mediaType {
				t.Errorf("got %dx%d %s, want %dx%d %s", config.Width, config.Height, mediaType, c.wantW, c.wantH, c.mediaType)
			}
		})
	}
}

func TestAnImageWithinTheLimitsIsSentAsItIs(t *testing.T) {
	for _, data := range [][]byte{
		encoded(t, filled(MaxImageSide, 10, color.White), "png"),
		encoded(t, filled(30, 20, color.Black), "gif"),
		[]byte("RIFF\x10\x00\x00\x00WEBPVP8 not decodable here"),
		[]byte("not an image"),
	} {
		got, err := PrepareImage(data)
		if err != nil || !bytes.Equal(got, data) {
			t.Errorf("%.12q changed (%v)", data, err)
		}
	}
}

func TestAnImageStillTooBigBecomesAJPEGWithItsTransparencyOnWhite(t *testing.T) {
	img := noise(1200, 1200, false)
	copy(img.Pix, []uint8{0, 0, 0, 0})
	data := encoded(t, img, "png")
	if len(data) <= MaxImageBytes {
		t.Fatalf("the noise is only %d bytes", len(data))
	}

	config, mediaType, out := prepared(t, data)

	if mediaType != "image/jpeg" || len(out) > MaxImageBytes || config.Width != 1200 {
		t.Fatalf("got %s of %d bytes, %dx%d", mediaType, len(out), config.Width, config.Height)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := decoded.At(0, 0).RGBA(); r>>8 < 200 || g>>8 < 200 || b>>8 < 200 {
		t.Errorf("the transparent corner is %d,%d,%d, want white", r>>8, g>>8, b>>8)
	}
}

func TestShrinkingAveragesWhatEachPixelCovers(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	copy(src.Pix, []uint8{255, 255, 255, 255, 0, 0, 0, 255, 255, 255, 255, 255})
	got := shrink(src, 2, 1)
	// The first pixel covers 1.5 source pixels: white, and half the black one.
	if want := []uint8{170, 170, 170, 255, 170, 170, 170, 255}; !bytes.Equal(got.Pix, want) {
		t.Errorf("got %v, want %v", got.Pix, want)
	}
}
