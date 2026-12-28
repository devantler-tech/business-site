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
	"slices"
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

// heldAs says in a JPEG how the camera was held, in either byte order that cameras use.
func heldAs(file []byte, order binary.AppendByteOrder, name string, orientation uint16) []byte {
	exif := order.AppendUint16([]byte("Exif\x00\x00"+name), 42)
	exif = order.AppendUint32(exif, 8)
	exif = order.AppendUint16(exif, 2)
	for _, entry := range [][2]uint16{{0x0100, 7}, {0x0112, orientation}} {
		exif = order.AppendUint16(exif, entry[0])
		exif = order.AppendUint16(exif, 3)
		exif = order.AppendUint32(exif, 1)
		exif = order.AppendUint16(exif, entry[1])
		exif = order.AppendUint16(exif, 0)
	}
	block := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(exif)+2)) //nolint:gosec // A short fixture.
	return slices.Concat(file[:2], block, exif, file[2:])
}

func TestAPictureIsPublishedTheRightWayUp(t *testing.T) {
	// Black in the upper left corner, and white everywhere else.
	drawn := image.NewGray(image.Rect(0, 0, 96, 64))
	for y := range 64 {
		for x := range 96 {
			if x >= 32 || y >= 32 {
				drawn.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	var file bytes.Buffer
	if err := jpeg.Encode(&file, drawn, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	left, right, top, bottom := 0, 1, 0, 1
	for orientation, want := range map[uint16]struct{ width, height, across, down int }{
		1: {96, 64, left, top}, 2: {96, 64, right, top}, 3: {96, 64, right, bottom}, 4: {96, 64, left, bottom},
		5: {64, 96, left, top}, 6: {64, 96, right, top}, 7: {64, 96, right, bottom}, 8: {64, 96, left, bottom},
		0: {96, 64, left, top}, 9: {96, 64, left, top},
	} {
		for name, order := range map[string]binary.AppendByteOrder{"MM": binary.BigEndian, "II": binary.LittleEndian} {
			published, err := Publish(heldAs(file.Bytes(), order, name, orientation))
			if err != nil {
				t.Fatal(err)
			}
			opened, err := jpeg.Decode(bytes.NewReader(published))
			if err != nil {
				t.Fatal(err)
			}
			size := opened.Bounds()
			if size.Dx() != want.width || size.Dy() != want.height {
				t.Errorf("%s %d: %dx%d", name, orientation, size.Dx(), size.Dy())
				continue
			}
			for _, corner := range [][2]int{{left, top}, {right, top}, {left, bottom}, {right, bottom}} {
				shade, _, _, _ := opened.At(8+corner[0]*(want.width-16), 8+corner[1]*(want.height-16)).RGBA()
				if dark := shade < 0x8000; dark != (corner == [2]int{want.across, want.down}) {
					t.Errorf("%s %d: the corner %v is dark: %v", name, orientation, corner, dark)
				}
			}
		}
	}
	whole := heldAs(file.Bytes(), binary.BigEndian, "MM", 6)
	for size := range 60 {
		if turn := orientation(whole[:size]); turn != 1 && turn != 6 {
			t.Errorf("a file cut off after %d bytes is turned: %d", size, turn)
		}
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
