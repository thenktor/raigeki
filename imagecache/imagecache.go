// Package imagecache handles the downloading and cacheing of images.
package imagecache

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/disintegration/imaging"
	"github.com/google/uuid"
	"github.com/kolesa-team/go-webp/v2/encoder"
	"github.com/kolesa-team/go-webp/v2/webp"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/images"
	"golang.org/x/sync/singleflight"

	// Register the decoders the pixel guard has to know about. image.DecodeConfig
	// only sees formats registered this way.
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
)

type ImageSize string

const (
	ImageSizeXS     ImageSize = "64x64"
	ImageSizeSmall  ImageSize = "128x128"
	ImageSizeMedium ImageSize = "300x300"
	ImageSizeLarge  ImageSize = "640x640"
	ImageSizeXL     ImageSize = "1000x1000"
	ImageSizeSource ImageSize = "source"

	ImageCacheDir = "image_cache"
)

func (s ImageSize) Width() int {
	switch s {
	case ImageSizeXS:
		return 64
	case ImageSizeSmall:
		return 128
	case ImageSizeMedium:
		return 300
	case ImageSizeLarge:
		return 640
	case ImageSizeXL:
		return 1000
	case ImageSizeSource:
		return 1200
	default:
		return 0
	}
}

func (s ImageSize) String() string {
	return string(s)
}

// DownloadImage downloads an image from the given URL, then saves it to the cache at source quality.
func DownloadImage(imgid uuid.UUID, url string) error {
	err := images.ValidateImageURL(url)
	if err != nil {
		return fmt.Errorf("DownloadImage: %w", err)
	}
	resp, err := http.Get(url)
	if err != nil {
		return fmt.Errorf("DownloadImage: http.Get: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("DownloadImage: failed to download image, status: %s", resp.Status)
	}

	err = compressAndSaveImage(imgid, ImageSizeSource, resp.Body)
	if err != nil {
		return fmt.Errorf("DownloadImage: %w", err)
	}
	return nil
}

// SaveImage saves the image at source quality to the cache.
func SaveImage(imgid uuid.UUID, image io.Reader) error {
	return compressAndSaveImage(imgid, ImageSizeSource, image)
}

type ImageInfo struct {
	Path string
	Mime string
}

// resizeGroup coalesces concurrent rasterisations of the same image and size.
// It has to live at package level: a group created inside GetImage would be
// fresh (and therefore empty) for every caller and never coalesce anything.
var resizeGroup singleflight.Group

// rasterisations counts how often an image was converted. It only exists so
// tests can verify that concurrent requests are coalesced.
var rasterisations atomic.Int64

// GetImage takes the UUID image id and image filename e.g. "128x128.webp" and returns the path and mime type of the
// image in the cache. If the image does not exist in the cache in either the desired or source sizes,
// returns a fs.ErrNotExist error.
func GetImage(imgid uuid.UUID, image string) (*ImageInfo, error) {

	imageSize, err := ParseImageSize(strings.Split(image, ".")[0])
	if err != nil {
		return nil, errors.New("GetImage: failed to parse image size")
	}

	desiredImgPath := BuildImagePath(imgid, imageSize)
	if _, err := os.Stat(desiredImgPath); errors.Is(err, fs.ErrNotExist) {
		sourcePath := BuildImagePath(imgid, ImageSizeSource)

		if _, err = os.Stat(sourcePath); errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("GetImage: image does not exist in cache: %w", err)
		}

		// Reading the source happens inside the group as well, so that
		// concurrent callers do not all decode the same file.
		resizeKey := imgid.String() + "/" + imageSize.String()
		_, err, _ = resizeGroup.Do(resizeKey, func() (any, error) {
			imageBuf, err := os.ReadFile(sourcePath)
			if err != nil {
				return nil, fmt.Errorf("read source file: %w", err)
			}
			return nil, compressAndSaveImage(imgid, imageSize, bytes.NewReader(imageBuf))
		})
		if err != nil {
			return nil, fmt.Errorf("GetImage: failed to cache source file in desired size: %w", err)
		}

	} else if err != nil {
		return nil, fmt.Errorf("GetImage: failed to access desired image in cache: %w", err)
	}

	return &ImageInfo{
		Path: desiredImgPath,
		Mime: "image/webp",
	}, nil
}

// Returns the ImageSize from a filename such as "1000x1000.webp", or an error if the size cannot be parsed.
func ParseImageSize(s string) (ImageSize, error) {
	s = strings.Split(s, ".")[0]
	switch ImageSize(s) {
	case ImageSizeXS, ImageSizeSmall, ImageSizeMedium, ImageSizeLarge, ImageSizeXL:
		return ImageSize(s), nil
	default:
		return "", fmt.Errorf("ParseImageSize: invalid image size %q", s)
	}
}

func compressAndSaveImage(imgid uuid.UUID, size ImageSize, image io.Reader) error {
	rasterisations.Add(1)
	compressed, err := compressImage(size, image)
	if err != nil {
		return fmt.Errorf("CompressAndSaveImage: %w", err)
	}

	err = saveImage(imgid, size, compressed)
	if err != nil {
		return fmt.Errorf("CompressAndSaveImage: %w", err)
	}
	return nil
}

// saveImage saves an image to the imgid[:2]/imgid/{size}.ext path
func saveImage(imgid uuid.UUID, size ImageSize, data io.Reader) error {
	imagePath := BuildImagePath(imgid, size)

	// Ensure the cache directory exists
	dir := path.Dir(imagePath)
	if err := os.MkdirAll(dir, 0744); err != nil {
		return fmt.Errorf("saveImage: failed to create full image cache directory: %w", err)
	}

	// Write to a temporary file in the same directory and rename it into place,
	// so a concurrent reader can never see a half-written image.
	tmp, err := os.CreateTemp(dir, size.String()+"-*.tmp")
	if err != nil {
		return fmt.Errorf("saveImage: failed to create image file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := io.Copy(tmp, data); err != nil {
		tmp.Close()
		return fmt.Errorf("saveImage: failed to save image: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("saveImage: failed to close image file: %w", err)
	}
	if err := os.Rename(tmpName, imagePath); err != nil {
		return fmt.Errorf("saveImage: failed to move image into place: %w", err)
	}

	return nil
}

// maxDecodePixels bounds how much memory a single decode may allocate. Uploads
// are capped at MaxUploadSize, but a small file can still describe a gigantic
// image: decoding an 8 MB JPEG of 20000x20000 pixels would need over a gigabyte.
const maxDecodePixels = 40_000_000

func compressImage(size ImageSize, data io.Reader) (io.Reader, error) {
	imgBytes, err := io.ReadAll(data)
	if err != nil {
		return nil, fmt.Errorf("compressImage: io.ReadAll: %w", err)
	}

	img, err := decodeImage(imgBytes)
	if err != nil {
		return nil, fmt.Errorf("compressImage: %w", err)
	}

	px := size.Width()
	if size == ImageSizeSource {
		bounds := img.Bounds()
		px = min(min(bounds.Dx(), bounds.Dy()), ImageSizeSource.Width())
	}

	quality := 85
	if size == ImageSizeSource {
		quality = 100
	}

	// Fill crops to a square and scales it, which is what the old vips call did
	// with Crop: true. Caching a square keeps the layouts simple.
	out, err := encodeWebP(imaging.Fill(img, px, px, imaging.Center, imaging.Lanczos), quality)
	if err != nil {
		return nil, fmt.Errorf("compressImage: %w", err)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("compressImage: failed to compress image: empty result")
	}
	return bytes.NewReader(out), nil
}

// decodeImage decodes what the image sources and uploads produce and applies the
// EXIF orientation on the way, so photos taken in portrait do not end up sideways.
func decodeImage(data []byte) (image.Image, error) {
	// Reading only the header keeps oversized images from being decoded at all.
	var width, height int
	if isWebP(data) {
		cfg, err := webp.DecodeConfig(bytes.NewReader(data), nil)
		if err != nil {
			return nil, fmt.Errorf("read webp header: %w", err)
		}
		width, height = cfg.Width, cfg.Height
	} else {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("read image header: %w", err)
		}
		width, height = cfg.Width, cfg.Height
	}
	if err := guardPixels(image.Rect(0, 0, width, height)); err != nil {
		return nil, err
	}

	if isWebP(data) {
		img, err := webp.Decode(bytes.NewReader(data), nil)
		if err != nil {
			return nil, fmt.Errorf("decode webp: %w", err)
		}
		return img, nil
	}

	img, err := imaging.Decode(bytes.NewReader(data), imaging.AutoOrientation(true))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	return img, nil
}

func guardPixels(bounds image.Rectangle) error {
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return fmt.Errorf("guardPixels: image has no pixels")
	}
	if int64(bounds.Dx())*int64(bounds.Dy()) > maxDecodePixels {
		return fmt.Errorf("guardPixels: image is too large: %dx%d", bounds.Dx(), bounds.Dy())
	}
	return nil
}

func encodeWebP(img image.Image, quality int) ([]byte, error) {
	opts, err := encoder.NewLossyEncoderOptions(encoder.PresetDefault, float32(quality))
	if err != nil {
		return nil, fmt.Errorf("encoder options: %w", err)
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, opts); err != nil {
		return nil, fmt.Errorf("encode webp: %w", err)
	}
	return buf.Bytes(), nil
}

// isWebP reports whether data starts with a RIFF/WEBP header. The WebP decoder
// does not register itself with the image package, so it is detected by hand.
func isWebP(data []byte) bool {
	return len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP"
}

func DeleteImage(filename uuid.UUID) error {

	err := os.RemoveAll(filepath.Dir(BuildImagePath(filename, ImageSizeSource)))
	if err != nil {
		return fmt.Errorf("DeleteImage: %w", err)
	}

	return nil
}

func BuildImagePath(imageid uuid.UUID, size ImageSize) string {
	return filepath.Join(cfg.ConfigDir(), ImageCacheDir, imageid.String()[:2], imageid.String(), string(size)+".webp")
}

func ForEachCachedImageID(foreach func(imageID uuid.UUID)) error {
	cacheDir := filepath.Join(cfg.ConfigDir(), ImageCacheDir)
	prefixDirs, err := os.ReadDir(cacheDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("ForEachCachedImage: reading cache dir: %w", err)
	}

	for _, prefixEntry := range prefixDirs {
		if !prefixEntry.IsDir() {
			continue
		}
		prefixPath := filepath.Join(cacheDir, prefixEntry.Name())

		uuidDirs, err := os.ReadDir(prefixPath)
		if err != nil {
			return fmt.Errorf("ForEachCachedImage: reading prefix dir %s: %w", prefixEntry.Name(), err)
		}

		for _, uuidEntry := range uuidDirs {
			if !uuidEntry.IsDir() {
				continue
			}
			uuidStr := uuidEntry.Name()
			imgid, err := uuid.Parse(uuidStr)
			if err != nil {
				// non-uuid filaname -> ignore
				continue
			}
			foreach(imgid)
		}
	}
	return nil
}

// MaxUploadSize is the upper bound for artwork uploads accepted by SaveUpload.
const MaxUploadSize = 8 << 20

var (
	ErrUploadMissing    = errors.New("please choose an image file")
	ErrUploadTooLarge   = errors.New("image must be smaller than 8 MB")
	ErrUploadNotAnImage = errors.New("only PNG, JPEG, WebP and GIF images are supported")
	ErrUploadUnreadable = errors.New("the uploaded file could not be processed as an image")
)

// SaveUpload reads a multipart file upload from the request, verifies that it
// is an image and stores it in the cache at source quality. The request body is
// capped at MaxUploadSize, so callers do not need their own limit.
func SaveUpload(w http.ResponseWriter, r *http.Request, field string) (uuid.UUID, error) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxUploadSize)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return uuid.Nil, ErrUploadTooLarge
		}
		return uuid.Nil, ErrUploadMissing
	}

	file, header, err := r.FormFile(field)
	if err != nil {
		return uuid.Nil, ErrUploadMissing
	}
	defer file.Close()

	if header.Size > MaxUploadSize {
		return uuid.Nil, ErrUploadTooLarge
	}

	head := make([]byte, 512)
	n, err := file.Read(head)
	if err != nil && !errors.Is(err, io.EOF) {
		return uuid.Nil, ErrUploadUnreadable
	}
	if !strings.HasPrefix(http.DetectContentType(head[:n]), "image/") {
		return uuid.Nil, ErrUploadNotAnImage
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return uuid.Nil, ErrUploadUnreadable
	}

	id := uuid.New()
	if err := SaveImage(id, file); err != nil {
		return uuid.Nil, ErrUploadUnreadable
	}
	return id, nil
}
