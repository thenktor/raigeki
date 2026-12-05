package imagecache

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/disintegration/imaging"
	"github.com/google/uuid"
	"github.com/kolesa-team/go-webp/v2/encoder"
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

// psnr compares two images, in decibels. Higher is closer; 40 dB is visually
// indistinguishable, 30 dB is a slightly soft but acceptable copy.
func psnr(a, b image.Image) float64 {
	bounds := a.Bounds()
	var mse float64
	var n int
	for y := 0; y < bounds.Dy(); y++ {
		for x := 0; x < bounds.Dx(); x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			for _, d := range []int{int(r1>>8) - int(r2>>8), int(g1>>8) - int(g2>>8), int(b1>>8) - int(b2>>8)} {
				mse += float64(d * d)
			}
			n += 3
		}
	}
	mse /= float64(n)
	if mse == 0 {
		return 99
	}
	return 10 * math.Log10(255*255/mse)
}

func encodeLossless(img image.Image) ([]byte, error) {
	opts, err := encoder.NewLosslessEncoderOptions(encoder.PresetDefault, 0)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, opts); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Encoding is the one part of this package whose behaviour comes from a third
// party, and it is the part that decides how the artwork looks and how much it
// costs. Pinning the version in go.mod is not enough: a reviewer bumping it
// should be forced to look at the numbers, so this test fails when the encoder
// degrades or when the pipeline stops producing lossy WebP.
//
// Baselines measured with kolesa-team/go-webp v2.0.3 on test_assets/yuu.jpg:
// 10,370 bytes at 38.9 dB (lossless would be 86,658 bytes).
func TestEncodeQualityRegression(t *testing.T) {
	const (
		minPSNR   = 36.0
		minSize   = 7_000
		maxSize   = 14_000
		reference = 85
	)

	data, err := os.ReadFile(filepath.Join("..", "test_assets", "yuu.jpg"))
	if err != nil {
		t.Fatalf("read test asset: %v", err)
	}
	src, err := imaging.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode test asset: %v", err)
	}

	// The image the encoder is supposed to reproduce: already scaled, so only
	// the lossy step is measured.
	ref := imaging.Fill(src, ImageSizeMedium.Width(), ImageSizeMedium.Width(), imaging.Center, imaging.Lanczos)

	out, err := encodeWebP(ref, reference)
	if err != nil {
		t.Fatalf("encodeWebP: %v", err)
	}
	decoded, err := webp.Decode(bytes.NewReader(out), nil)
	if err != nil {
		t.Fatalf("encoded image is not decodable: %v", err)
	}
	if got := psnr(ref, decoded); got < minPSNR {
		t.Errorf("quality dropped to %.1f dB, want at least %.1f dB", got, minPSNR)
	}
	if len(out) < minSize || len(out) > maxSize {
		t.Errorf("encoded %d bytes, want between %d and %d - did the quality or the codec change?", len(out), minSize, maxSize)
	}

	// Lossless output would triple the cache and download size.
	lossless, err := encodeLossless(ref)
	if err != nil {
		t.Fatalf("encodeLossless: %v", err)
	}
	if len(out)*3 > len(lossless) {
		t.Errorf("lossy output (%d bytes) is not meaningfully smaller than lossless (%d bytes), is it still lossy?", len(out), len(lossless))
	}

	// The pipeline as a whole, so a changed quality, an extra resampling step or
	// a different size handling shows up here as well.
	whole, err := compressImage(ImageSizeMedium, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("compressImage: %v", err)
	}
	pipe := new(bytes.Buffer)
	pipe.ReadFrom(whole)
	if pipe.Len() < minSize || pipe.Len() > maxSize {
		t.Errorf("compressImage produced %d bytes, want between %d and %d", pipe.Len(), minSize, maxSize)
	}
}
