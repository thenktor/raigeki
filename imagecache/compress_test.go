package imagecache

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/kolesa-team/go-webp/v2/webp"
)

// hugePNGHeader describes an image of the given size without containing any
// pixel data. DecodeConfig only reads the header, which is exactly what the
// guard has to inspect before anything is allocated.
func hugePNGHeader(width, height uint32) []byte {
	b := []byte("\x89PNG\r\n\x1a\n")
	ihdr := []byte("\x00\x00\x00\x0dIHDR")
	dim := make([]byte, 4)
	binary.BigEndian.PutUint32(dim, width)
	ihdr = append(ihdr, dim...)
	binary.BigEndian.PutUint32(dim, height)
	ihdr = append(ihdr, dim...)
	ihdr = append(ihdr, 8, 2, 0, 0, 0) // 8 bit, truecolour, no interlace
	b = append(b, ihdr...)
	crc := make([]byte, 4)
	binary.BigEndian.PutUint32(crc, crc32.ChecksumIEEE(ihdr[4:]))
	return append(b, crc...)
}

// An 8 MB upload can describe hundreds of megapixels. Those must be rejected
// from the header, before the decoder allocates the pixel buffer.
func TestDecodeRejectsOversizedImages(t *testing.T) {
	_, err := decodeImage(hugePNGHeader(20000, 20000))
	if err == nil {
		t.Fatal("decodeImage accepted a 20000x20000 image")
	}

	// the boundary itself is fine
	if _, err := decodeImage(hugePNGHeader(8000, 5000)); err == nil {
		t.Fatal("decodeImage rejected a 40 megapixel image")
	} else if bytes.Contains([]byte(err.Error()), []byte("too large")) {
		t.Fatalf("40 megapixels should be allowed, got: %v", err)
	}
}

func encodeTestJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := 0; x < width; x++ {
		for y := 0; y < height; y++ {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

// The source copy is a square of the short edge, capped at 1200px - the same
// shape vips produced with Crop: true.
func TestSourceSizeIsCappedToTheShortEdge(t *testing.T) {
	tempConfigDir(t)

	id := uuid.New()
	if err := SaveImage(id, bytes.NewReader(encodeTestJPEG(t, 300, 180))); err != nil {
		t.Fatalf("SaveImage: %v", err)
	}

	data, err := os.ReadFile(BuildImagePath(id, ImageSizeSource))
	if err != nil {
		t.Fatalf("read source image: %v", err)
	}
	cfg, err := webp.DecodeConfig(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatalf("cached image is not decodable webp: %v", err)
	}
	if cfg.Width != 180 || cfg.Height != 180 {
		t.Fatalf("source image is %dx%d, want 180x180", cfg.Width, cfg.Height)
	}
}

// WebP input (already in the cache) has to survive a re-encode, since every
// cold thumbnail is derived from a cached .webp source.
func TestDecodeAcceptsWebP(t *testing.T) {
	tempConfigDir(t)

	id := uuid.New()
	if err := SaveImage(id, bytes.NewReader(encodeTestJPEG(t, 200, 200))); err != nil {
		t.Fatalf("SaveImage: %v", err)
	}
	source, err := os.ReadFile(BuildImagePath(id, ImageSizeSource))
	if err != nil {
		t.Fatalf("read source image: %v", err)
	}

	if !isWebP(source) {
		t.Fatal("cached source is not webp")
	}
	out, err := compressImage(ImageSizeSmall, bytes.NewReader(source))
	if err != nil {
		t.Fatalf("compressImage from webp source: %v", err)
	}
	buf := new(bytes.Buffer)
	buf.ReadFrom(out)
	cfg, err := webp.DecodeConfig(bytes.NewReader(buf.Bytes()), nil)
	if err != nil {
		t.Fatalf("re-encoded image is not webp: %v", err)
	}
	if cfg.Width != ImageSizeSmall.Width() || cfg.Height != ImageSizeSmall.Width() {
		t.Fatalf("resized image is %dx%d, want %d", cfg.Width, cfg.Height, ImageSizeSmall.Width())
	}
}
