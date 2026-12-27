package clienttest

import (
	"bytes"
	"image"
	"image/png"
	"math/rand/v2"
)

// PNG is a picture in one colour, or noise, which compresses so badly that it stays big.
func PNG(w, h int, noise bool) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		switch {
		case i%4 == 3:
			img.Pix[i] = 255
		case noise:
			img.Pix[i] = uint8(r.Uint32())
		default:
			img.Pix[i] = 128
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}
