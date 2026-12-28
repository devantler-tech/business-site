package picture

// cspell:words exif gosec nolint

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"testing"
)

func pngOf(t *testing.T, picture image.Image) []byte {
	t.Helper()
	var file bytes.Buffer
	if err := png.Encode(&file, picture); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

// photo is a picture with the detail that makes a photo heavy.
func photo(width, height int) image.Image {
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // The same picture in every run.
	for y := range height {
		for x := range width {
			shade := uint8((x+y)/16%200 + random.IntN(24)) //nolint:gosec // At most 222.
			picture.Set(x, y, color.RGBA{shade, shade / 2, 255 - shade, 255})
		}
	}
	return picture
}

func TestAPublishedPictureIsLightAndHasOnlyItsPixels(t *testing.T) {
	var file bytes.Buffer
	if err := jpeg.Encode(&file, photo(Side, 960), &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	// A camera writes the place in a block of its own right after the start of the file.
	place := []byte("Exif\x00\x00a fictional place: 55.4 N, 10.4 E")
	block := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(place)+2)) //nolint:gosec // A short fixture.
	raw := file.Bytes()
	taken := append(append(append(append([]byte{}, raw[:2]...), block...), place...), raw[2:]...)
	if _, err := jpeg.Decode(bytes.NewReader(taken)); err != nil {
		t.Fatal("the fixture is not a photo", err)
	}

	published, err := Publish(taken)
	if err != nil {
		t.Fatal(err)
	}
	if len(taken) <= Weight || len(published) > Weight {
		t.Errorf("a photo of %d bytes became %d", len(taken), len(published))
	}
	if bytes.Contains(published, []byte("fictional place")) || bytes.Contains(published, []byte("Exif")) {
		t.Error("the place is still in the picture")
	}
	size, format, err := image.DecodeConfig(bytes.NewReader(published))
	if err != nil || format != "jpeg" || size.Width != Side || size.Height != 960 {
		t.Errorf("the website got a %s of %dx%d: %v", format, size.Width, size.Height, err)
	}
}

func TestASeeThroughPictureGetsAWhiteBackground(t *testing.T) {
	published, err := Publish(pngOf(t, image.NewNRGBA(image.Rect(0, 0, 32, 32))))
	if err != nil {
		t.Fatal(err)
	}
	opened, err := jpeg.Decode(bytes.NewReader(published))
	if err != nil {
		t.Fatal(err)
	}
	if red, green, blue, _ := opened.At(16, 16).RGBA(); red < 0xf000 || green < 0xf000 || blue < 0xf000 {
		t.Errorf("the background is %x %x %x", red, green, blue)
	}
}

func TestAFileThatIsNoUsablePictureIsRefused(t *testing.T) {
	whole := pngOf(t, photo(64, 64))
	// The header promises 60,000 pixels each way, which would take 14 GB to open.
	vast := bytes.Clone(whole)
	binary.BigEndian.PutUint32(vast[16:], 60_000)
	binary.BigEndian.PutUint32(vast[20:], 60_000)
	binary.BigEndian.PutUint32(vast[29:], crc32.ChecksumIEEE(vast[12:29]))
	for name, refused := range map[string]struct {
		file []byte
		want error
	}{
		"nothing":            {nil, ErrUnknown},
		"a web page":         {[]byte("<!doctype html><script>alert(1)</script>"), ErrUnknown},
		"a drawing in SVG":   {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), ErrUnknown},
		"a picture cut off":  {whole[:len(whole)/2], ErrUnknown},
		"a vast picture":     {vast, ErrLarge},
		"one pixel too wide": {pngOf(t, image.NewGray(image.Rect(0, 0, Side+1, 1))), ErrLarge},
	} {
		if published, err := Publish(refused.file); !errors.Is(err, refused.want) || published != nil {
			t.Errorf("%s: got %d bytes and %v, want %v", name, len(published), err, refused.want)
		}
	}
}
