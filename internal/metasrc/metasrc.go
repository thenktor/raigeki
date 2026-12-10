// package metasrc talks to the external metadata and artwork sources: Deezer,
// Last.fm and the Cover Art Archive for images, a Subsonic music server for
// images and song lookups. One request queue per client enforces the rate limits.
package metasrc

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/logger"
)

type ImageSource struct {
	deezerEnabled   bool
	deezerC         *DeezerClient
	subsonicEnabled bool
	subsonicC       *SubsonicClient
	lastfmEnabled   bool
	lastfmC         *LastFMClient
	caaEnabled      bool
}
type ImageSourceOpts struct {
	UserAgent      string
	EnableCAA      bool
	EnableDeezer   bool
	EnableSubsonic bool
	EnableLastFM   bool
}

var once sync.Once
var src ImageSource

type ArtistImageOpts struct {
	Aliases []string
	MBID    *uuid.UUID
}

type AlbumImageOpts struct {
	Artists           []string
	Album             string
	ReleaseMbzID      *uuid.UUID
	ReleaseGroupMbzID *uuid.UUID
}

// caaBaseUrl is a variable so a test can point it at a host that does not answer.
var caaBaseUrl = "https://coverartarchive.org"

// caaClient is used for the HEAD requests to CoverArtArchive. It used to be
// http.DefaultClient, which has no timeout at all: a host that accepted the
// connection and then went quiet blocked the image backfill for as long as it
// liked — a 4 s stall showed up in a measurement. One client keeps the connection
// pool, which matters because the first request pays for DNS and TLS.
var caaClient = &http.Client{Timeout: 5 * time.Second}

// caaHasFront asks CoverArtArchive whether a release or a release group has a
// front cover. A failed request has no response to read: the release-group branch
// used to dereference it anyway, which panicked the import as soon as
// CoverArtArchive was unreachable.
func caaHasFront(ctx context.Context, l *zerolog.Logger, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		l.Debug().Err(err).Msg("GetAlbumImage: Could not build the CoverArtArchive request")
		return false
	}
	resp, err := caaClient.Do(req)
	if err != nil {
		l.Debug().Err(err).Msg("GetAlbumImage: Could not reach CoverArtArchive")
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return true
	}
	l.Debug().Int("status", resp.StatusCode).Msg("GetAlbumImage: Got non-OK response from CoverArtArchive")
	return false
}

// all functions are no-op if no providers are enabled
func Initialize(opts ImageSourceOpts) {
	once.Do(func() {
		if opts.EnableCAA {
			src.caaEnabled = true
		}
		if opts.EnableDeezer {
			src.deezerEnabled = true
			src.deezerC = NewDeezerClient()
		}
		if opts.EnableSubsonic {
			src.subsonicEnabled = true
			src.subsonicC = NewSubsonicClient()
		}
		if opts.EnableLastFM {
			src.lastfmEnabled = true
			src.lastfmC = NewLastFMClient()
		}
	})
}

// SubsonicConfigured reports whether a music server is set up, which is the
// source for track durations as well as for artwork.
func SubsonicConfigured() bool {
	return src.subsonicEnabled
}

// Shutdown stops the request queues of every initialised image provider.
func Shutdown() {
	src.deezerC.Shutdown()
	src.subsonicC.Shutdown()
	src.lastfmC.Shutdown()
}

func GetArtistImage(ctx context.Context, opts ArtistImageOpts) (string, error) {
	l := logger.FromContext(ctx)
	if !src.deezerEnabled && !src.subsonicEnabled && !src.lastfmEnabled {
		l.Warn().Msg("GetArtistImage: No image providers are enabled")
		return "", nil
	}
	if src.subsonicEnabled && len(opts.Aliases) > 0 {
		img, err := src.subsonicC.GetArtistImage(ctx, opts.MBID, opts.Aliases[0])
		if err != nil {
			l.Debug().Err(err).Msg("GetArtistImage: Could not find artist image from Subsonic")
		} else if img != "" {
			return img, nil
		}
	} else {
		l.Debug().Msg("GetArtistImage: Subsonic image fetching is disabled")
	}
	if src.deezerEnabled {
		img, err := src.deezerC.GetArtistImages(ctx, opts.Aliases)
		if err != nil {
			l.Debug().Err(err).Msg("GetArtistImage: Could not find artist image from Deezer")
		} else if img != "" {
			return img, nil
		}
	} else {
		l.Debug().Msg("GetArtistImage: Deezer image fetching is disabled")
	}
	if src.lastfmEnabled && len(opts.Aliases) > 0 {
		img, err := src.lastfmC.GetArtistImage(ctx, opts.MBID, opts.Aliases[0])
		if err != nil {
			l.Debug().Err(err).Msg("GetArtistImage: Could not find artist image from LastFM")
		} else if img != "" {
			return img, nil
		}
	} else {
		l.Debug().Msg("GetArtistImage: LastFM image fetching is disabled")
	}
	return "", nil
}

func GetAlbumImage(ctx context.Context, opts AlbumImageOpts) (string, error) {
	l := logger.FromContext(ctx)
	if src.subsonicEnabled && len(opts.Artists) > 0 {
		img, err := src.subsonicC.GetAlbumImage(ctx, opts.ReleaseMbzID, opts.ReleaseGroupMbzID, opts.Artists[0], opts.Album)
		if err != nil {
			l.Debug().Err(err).Msg("GetAlbumImage: Could not find artist image from Subsonic")
		}
		if img != "" {
			return img, nil
		}
		l.Debug().Msg("Could not find album cover from Subsonic")
	}
	if src.caaEnabled {
		l.Debug().Msg("Attempting to find album image from CoverArtArchive")
		if opts.ReleaseMbzID != nil && *opts.ReleaseMbzID != uuid.Nil {
			url := fmt.Sprintf(caaBaseUrl+"/release/%s/front", opts.ReleaseMbzID.String())
			if caaHasFront(ctx, l, url) {
				return url, nil
			}
		}
		if opts.ReleaseGroupMbzID != nil && *opts.ReleaseGroupMbzID != uuid.Nil {
			url := fmt.Sprintf(caaBaseUrl+"/release-group/%s/front", opts.ReleaseGroupMbzID.String())
			if caaHasFront(ctx, l, url) {
				return url, nil
			}
		}
	}
	if src.lastfmEnabled && len(opts.Artists) > 0 {
		img, err := src.lastfmC.GetAlbumImage(ctx, opts.ReleaseMbzID, opts.Artists[0], opts.Album)
		if err != nil {
			l.Debug().Err(err).Msg("GetAlbumImage: Could not find artist image from Subsonic")
		}
		if img != "" {
			return img, nil
		}
		l.Debug().Msg("Could not find album cover from Subsonic")
	}
	if src.deezerEnabled {
		l.Debug().Msg("Attempting to find album image from Deezer")
		img, err := src.deezerC.GetAlbumImages(ctx, opts.Artists, opts.Album)
		if err != nil {
			l.Debug().Err(err).Msg("GetAlbumImage: Could not find artist image from Deezer")
			return "", err
		}
		return img, nil
	}
	l.Warn().Msg("GetAlbumImage: No image providers are enabled")
	return "", nil
}

// ValidateImageURL checks if the URL points to a valid image by performing a HEAD request.
func ValidateImageURL(url string) error {
	resp, err := http.Head(url)
	if err != nil {
		return fmt.Errorf("ValidateImageURL: http.Head: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ValidateImageURL: HEAD request failed, status code: %d", resp.StatusCode)
	}

	contentType := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(contentType, "image/") {
		return fmt.Errorf("ValidateImageURL: URL does not point to an image, content type: %s", contentType)
	}

	return nil
}
