// Package picture makes a picture somebody sends us safe to publish.
package picture

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png" // a drawing or a screenshot is often a PNG
)

const (
	// Side is the most pixels a picture may have across and down. The portal's page makes
	// a photo that small before it is sent, so nothing large is ever opened here.
	Side = 1280
	// Weight is the most bytes of a published picture. It is the website starter's limit.
	Weight = 200_000
)

var (
	// ErrUnknown means that the file isn't a picture we can open.
	ErrUnknown = errors.New("the file is not a JPEG or PNG picture")
	// ErrLarge means that the picture has too many pixels, or can't be made light enough.
	ErrLarge = errors.New("the picture is too large")
)

// Publish returns the picture as a new JPEG of at most Weight bytes. Only the pixels are
// kept, so where and when a photo was taken is gone. The size is read before the picture
// is opened, because a small file can hold a very large one.
func Publish(file []byte) ([]byte, error) {
	size, _, err := image.DecodeConfig(bytes.NewReader(file))
	if err != nil {
		return nil, ErrUnknown
	}
	if size.Width > Side || size.Height > Side {
		return nil, ErrLarge
	}
	opened, _, err := image.Decode(bytes.NewReader(file))
	if err != nil {
		return nil, ErrUnknown
	}
	// A JPEG can't be see-through, and black behind a logo is not what anybody drew.
	page := image.NewRGBA(image.Rect(0, 0, opened.Bounds().Dx(), opened.Bounds().Dy()))
	draw.Draw(page, page.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(page, page.Bounds(), opened, opened.Bounds().Min, draw.Over)
	for _, quality := range []int{85, 70, 55, 40} {
		var published bytes.Buffer
		if err := jpeg.Encode(&published, page, &jpeg.Options{Quality: quality}); err != nil {
			return nil, err
		}
		if published.Len() <= Weight {
			return published.Bytes(), nil
		}
	}
	return nil, ErrLarge
}
