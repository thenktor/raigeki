package imagecache

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/kolesa-team/go-webp/v2/webp"
	"github.com/thenktor/raigeki/internal/cfg"
)

var cfgOnce sync.Once

func tempConfigDir(t *testing.T) {
	t.Helper()
	cfgOnce.Do(func() {
		dir, err := os.MkdirTemp("", "raigeki-imagecache-*")
		if err != nil {
			t.Fatalf("MkdirTemp: %v", err)
		}
		if err := cfg.Load(func(key string) string {
			if key == cfg.CONFIG_DIR_ENV {
				return dir
			}
			return ""
		}, "test"); err != nil {
			t.Fatalf("cfg.Load: %v", err)
		}
	})
}

// cacheSource stores the test image at source quality and returns its id.
func cacheSource(t *testing.T) uuid.UUID {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "test_assets", "yuu.jpg"))
	if err != nil {
		t.Fatalf("open test image: %v", err)
	}
	defer f.Close()

	id := uuid.New()
	if err := SaveImage(id, f); err != nil {
		t.Fatalf("SaveImage: %v", err)
	}
	return id
}

// Concurrent requests for the same image size must be coalesced into a single
// rasterisation and must always leave a complete file behind.
func TestGetImageCoalescesConcurrentRequests(t *testing.T) {
	tempConfigDir(t)
	id := cacheSource(t)

	const size = ImageSizeSmall
	const workers = 20

	before := rasterisations.Load()
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			info, err := GetImage(id, string(size)+".webp")
			if err != nil {
				errs <- err
				return
			}
			if info.Mime != "image/webp" {
				t.Errorf("mime = %q, want image/webp", info.Mime)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("GetImage: %v", err)
	}

	// with the group at package level only a handful of conversions may run;
	// a group created per call would convert once per request
	if n := rasterisations.Load() - before; n > workers/2 {
		t.Errorf("image was rasterised %d times for %d concurrent requests, want far fewer", n, workers)
	}

	// the cached file has to be complete and decodable
	path := BuildImagePath(id, size)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read cached image: %v", err)
	}
	dim, err := webp.DecodeConfig(bytes.NewReader(data), nil)
	if err != nil {
		t.Fatalf("cached image is not decodable: %v", err)
	}
	if dim.Width != size.Width() || dim.Height != size.Width() {
		t.Fatalf("cached image is %dx%d, want %dx%d", dim.Width, dim.Height, size.Width(), size.Width())
	}

	// the atomic write must not leave temporary files behind
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("read cache dir: %v", err)
	}
	for _, e := range entries {
		switch name := e.Name(); name {
		case "source.webp", string(size) + ".webp":
		default:
			t.Errorf("unexpected file in cache dir: %s", name)
		}
	}
}
