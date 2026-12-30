// Package picture makes a picture somebody sends us safe to publish.
package picture

// cspell:words exif

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"sync"
)

const (
	// Side is the most pixels a picture may have across and down. The portal's page makes
	// a photo that small before it is sent, so nothing large is ever opened here.
	Side = 1280
	// Weight is the most bytes of a published picture. It is the website starter's limit.
	Weight = 200_000
	// PhotoSide is the most pixels across and down of a photo sent for a website. It is enough
	// for a picture that fills the front page.
	PhotoSide = 2400
	// PhotoWeight is the most bytes of a photo that is kept for a website.
	PhotoWeight = 1024 * 1024
	// LogoWeight is the most bytes of a published logo.
	LogoWeight = 512 * 1024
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
	return publish(file, Side, Weight)
}

// PublishPhoto is Publish for a photo that a website is built from: up to PhotoSide pixels
// and PhotoWeight bytes.
func PublishPhoto(file []byte) ([]byte, error) {
	return publish(file, PhotoSide, PhotoWeight)
}

// opening lets one picture be opened at a time. An open photo takes up to 70 MB, and the
// website serves every visitor from a container with 256 MB.
var opening sync.Mutex

func publish(file []byte, side, weight int) ([]byte, error) {
	opening.Lock()
	defer opening.Unlock()
	opened, err := decode(file, side)
	if err != nil {
		return nil, err
	}
	turned := upright(onWhite(opened), orientation(file))
	for _, quality := range []int{85, 70, 55, 40} {
		var published bytes.Buffer
		if err := jpeg.Encode(&published, turned, &jpeg.Options{Quality: quality}); err != nil {
			return nil, err
		}
		if published.Len() <= weight {
			return published.Bytes(), nil
		}
	}
	return nil, ErrLarge
}

// onWhite puts white behind a see-through picture, because a JPEG can't be see-through and
// black behind a logo is not what anybody drew. An ordinary photo needs no second copy.
func onWhite(opened image.Image) image.Image {
	if photo, solid := opened.(*image.YCbCr); solid {
		return photo
	}
	page := image.NewRGBA(image.Rect(0, 0, opened.Bounds().Dx(), opened.Bounds().Dy()))
	draw.Draw(page, page.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(page, page.Bounds(), opened, opened.Bounds().Min, draw.Over)
	return page
}

// PublishLogo returns a fresh PNG with at most LogoWeight bytes, preserving transparency.
func PublishLogo(file []byte) ([]byte, error) {
	opening.Lock()
	defer opening.Unlock()
	opened, err := decode(file, Side)
	if err != nil {
		return nil, err
	}
	var published logoBuffer
	if err := png.Encode(&published, upright(opened, orientation(file))); err != nil {
		if errors.Is(err, ErrLarge) {
			return nil, ErrLarge
		}
		return nil, ErrUnknown
	}
	return published.buffer.Bytes(), nil
}

type logoBuffer struct {
	buffer bytes.Buffer
}

func (b *logoBuffer) Write(chunk []byte) (int, error) {
	if len(chunk) > LogoWeight-b.buffer.Len() {
		return 0, ErrLarge
	}
	return b.buffer.Write(chunk)
}

func decode(file []byte, side int) (image.Image, error) {
	size, format, err := image.DecodeConfig(bytes.NewReader(file))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, ErrUnknown
	}
	if size.Width > side || size.Height > side {
		return nil, ErrLarge
	}
	opened, _, err := image.Decode(bytes.NewReader(file))
	if err != nil {
		return nil, ErrUnknown
	}
	return opened, nil
}

// orientation reads how a camera was held from a JPEG, as the number from 1 to 8 that Exif
// gives it. It is 1 when the file doesn't say.
func orientation(file []byte) int {
	if !bytes.HasPrefix(file, []byte{0xff, 0xd8}) {
		return 1
	}
	for rest := file[2:]; len(rest) >= 4 && rest[0] == 0xff && rest[1] != 0xda; {
		end := 2 + int(binary.BigEndian.Uint16(rest[2:]))
		if end < 4 || end > len(rest) {
			return 1
		}
		if exif, found := bytes.CutPrefix(rest[4:end], []byte("Exif\x00\x00")); found && rest[1] == 0xe1 {
			return exifOrientation(exif)
		}
		rest = rest[end:]
	}
	return 1
}

func exifOrientation(exif []byte) int {
	if len(exif) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if bytes.HasPrefix(exif, []byte("II")) {
		order = binary.LittleEndian
	}
	start := uint64(order.Uint32(exif[4:]))
	if start+2 > uint64(len(exif)) {
		return 1
	}
	entries := exif[start+2:]
	for range order.Uint16(exif[start:]) {
		if len(entries) < 12 {
			return 1
		}
		if turn := order.Uint16(entries[8:]); order.Uint16(entries) == 0x0112 && turn >= 1 && turn <= 8 {
			return int(turn)
		}
		entries = entries[12:]
	}
	return 1
}

// upright turns and mirrors a picture to the way the camera was held.
func upright(lying image.Image, orientation int) image.Image {
	if orientation == 1 {
		return lying
	}
	width, height := lying.Bounds().Dx(), lying.Bounds().Dy()
	onItsSide := orientation >= 5
	fromRight := orientation == 2 || orientation == 3 || orientation == 7 || orientation == 8
	fromBottom := orientation == 3 || orientation == 4 || orientation == 6 || orientation == 7
	size := image.Rect(0, 0, width, height)
	if onItsSide {
		size = image.Rect(0, 0, height, width)
	}
	turned := image.NewRGBA(size)
	for y := range size.Dy() {
		for x := range size.Dx() {
			fromX, fromY := x, y
			if onItsSide {
				fromX, fromY = y, x
			}
			if fromRight {
				fromX = width - 1 - fromX
			}
			if fromBottom {
				fromY = height - 1 - fromY
			}
			turned.Set(x, y, lying.At(fromX, fromY))
		}
	}
	return turned
}
