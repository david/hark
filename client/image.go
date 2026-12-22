package client

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
)

const (
	// MaxImageBytes is the most one image may hold: Anthropic's API refuses an image over 5 MB in base64.
	MaxImageBytes = 5 << 20 / 4 * 3
	// MaxMessageImageBytes is the most a message's images may hold in all.
	MaxMessageImageBytes = 5 << 20
	// MaxImageSide is the longest side Claude looks at; it scales a longer one down itself.
	MaxImageSide = 1568
	jpegQuality  = 85
)

// PrepareImage makes an image what Claude will see before it's sent: a PNG, JPEG or GIF whose long side is over
// MaxImageSide is scaled down to it, and one still over MaxImageBytes becomes a JPEG. PNG and JPEG keep their format; a
// GIF that must change becomes a PNG of its first frame. Anything else, or what can't be decoded, is left as it is for
// the server to judge.
func PrepareImage(data []byte) ([]byte, error) {
	format := http.DetectContentType(data)
	if format != "image/png" && format != "image/jpeg" && format != "image/gif" {
		return data, nil
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return data, nil
	}
	long := max(config.Width, config.Height)
	if long <= MaxImageSide && len(data) <= MaxImageBytes {
		return data, nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data, nil
	}
	img := src
	if long > MaxImageSide {
		w, h := config.Width*MaxImageSide/long, config.Height*MaxImageSide/long
		img = shrink(src, max(1, w), max(1, h))
	}
	var out bytes.Buffer
	if format == "image/jpeg" {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: jpegQuality})
	} else {
		err = png.Encode(&out, img)
	}
	if err != nil {
		return nil, err
	}
	if out.Len() <= MaxImageBytes || format == "image/jpeg" {
		return out.Bytes(), nil
	}
	// A JPEG has no transparency, so what was see-through is shown on white.
	flat := image.NewRGBA(img.Bounds())
	draw.Draw(flat, flat.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(flat, flat.Rect, img, img.Bounds().Min, draw.Over)
	out.Reset()
	if err := jpeg.Encode(&out, flat, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// shrink scales src down to w×h, each pixel the average of the area it covers, so text in a screenshot stays legible.
func shrink(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Rect, src, b.Min, draw.Src)
	sw, sh := b.Dx(), b.Dy()
	pix := make([]float32, sw*sh*4)
	for i, v := range rgba.Pix {
		pix[i] = float32(v)
	}
	// Each pass averages one direction: first the rows, then the columns.
	wide := resample(pix, sw, sh, w, 4, sw*4)
	tall := transposeResample(wide, w, sh, h)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, v := range tall {
		dst.Pix[i] = uint8(min(255, max(0, v+0.5)))
	}
	return dst
}

// resample scales each of rows rows of n pixels to m pixels, a pixel being step floats apart and a row stride floats.
func resample(src []float32, n, rows, m, step, stride int) []float32 {
	dst := make([]float32, m*rows*4)
	scale := float32(n) / float32(m)
	for y := range rows {
		for x := range m {
			a, b := float32(x)*scale, float32(x+1)*scale
			var sum [4]float32
			for i := int(a); i < n && float32(i) < b; i++ {
				weight := min(b, float32(i+1)) - max(a, float32(i))
				for c := range 4 {
					sum[c] += src[y*stride+i*step+c] * weight
				}
			}
			for c := range 4 {
				dst[(y*m+x)*4+c] = sum[c] / scale
			}
		}
	}
	return dst
}

// transposeResample scales the columns of a w×n image to m pixels, giving a w×m image.
func transposeResample(src []float32, w, n, m int) []float32 {
	cols := resample(src, n, w, m, w*4, 4)
	dst := make([]float32, w*m*4)
	for x := range w {
		for y := range m {
			copy(dst[(y*w+x)*4:(y*w+x)*4+4], cols[(x*m+y)*4:(x*m+y)*4+4])
		}
	}
	return dst
}
