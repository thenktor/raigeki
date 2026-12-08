package images

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/cfg"
)

var initOnce sync.Once

// initProviders enables the providers that index into opts.Artists/opts.Aliases
// (Subsonic, Last.fm). They are pointed at an unreachable host so that any
// lookup fails fast without network access.
func initProviders(t *testing.T) {
	t.Helper()
	initOnce.Do(func() {
		if err := cfg.Load(func(key string) string {
			switch key {
			case cfg.DB_DIR_ENV:
				dir, err := os.MkdirTemp("", "raigeki-images-*")
				if err != nil {
					t.Fatalf("MkdirTemp: %v", err)
				}
				return dir
			case cfg.SUBSONIC_URL_ENV:
				return "http://127.0.0.1:1"
			case cfg.SUBSONIC_PARAMS_ENV:
				return "u=test&p=test&v=1.13.0&c=raigeki"
			default:
				return ""
			}
		}, "test"); err != nil {
			t.Fatalf("cfg.Load: %v", err)
		}
		Initialize(ImageSourceOpts{EnableSubsonic: true})
	})
}

// An album without artists used to panic with "index out of range" in the
// Subsonic and Last.fm branches, killing the process when the backfill called
// it from a background goroutine.
func TestGetAlbumImageWithoutArtistsDoesNotPanic(t *testing.T) {
	initProviders(t)

	url, err := GetAlbumImage(context.Background(), AlbumImageOpts{Album: "Orphan"})
	if err != nil {
		t.Fatalf("GetAlbumImage: %v", err)
	}
	if url != "" {
		t.Fatalf("url = %q, want empty", url)
	}
}

func TestGetArtistImageWithoutAliasesDoesNotPanic(t *testing.T) {
	initProviders(t)

	url, err := GetArtistImage(context.Background(), ArtistImageOpts{})
	if err != nil {
		t.Fatalf("GetArtistImage: %v", err)
	}
	if url != "" {
		t.Fatalf("url = %q, want empty", url)
	}
}

// CoverArtArchive is asked with a HEAD request; when that fails there is no
// response to read. The release-group branch dereferenced the nil response and
// panicked the import as soon as CoverArtArchive was unreachable — while
// MusicBrainz was failing, which is when the fallback runs.
func TestGetAlbumImageWhenCoverArtArchiveFailsDoesNotPanic(t *testing.T) {
	initProviders(t)

	imgsrc.caaEnabled = true
	backup := caaBaseUrl
	caaBaseUrl = "http://127.0.0.1:1" // nothing listens there
	defer func() { caaBaseUrl = backup }()

	mbid := uuid.MustParse("20d0530f-2176-447f-abf4-a9307f7d1c3f")
	url, err := GetAlbumImage(context.Background(), AlbumImageOpts{
		Artists:           []string{"OurR"},
		Album:             "Desert",
		ReleaseMbzID:      &mbid,
		ReleaseGroupMbzID: &mbid,
	})
	if err != nil {
		t.Fatalf("GetAlbumImage: %v", err)
	}
	if url != "" {
		t.Fatalf("url = %q, want empty", url)
	}
}
