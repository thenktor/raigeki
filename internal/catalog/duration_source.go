package catalog

import (
	"context"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/images"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
)

// durationStore is what the music server lookup needs: the track and the album it
// belongs to, to have something to compare a search hit with.
type durationStore interface {
	db.TrackStore
	db.AlbumStore
	db.ArtistStore
}

// durationFromMusicServer asks the configured Subsonic server for the length of a
// track. It reports false when no server is configured, when nothing matched, or
// when more than one song did — in which case MusicBrainz may still answer.
func durationFromMusicServer(ctx context.Context, store durationStore, track *models.Track) (int32, bool) {
	if !images.SubsonicConfigured() {
		return 0, false
	}
	l := logger.FromContext(ctx)

	// The recording ID is the strongest key there is: the server matches it
	// exactly, so a hit does not need to be compared with anything.
	if track.MbzID != nil && *track.MbzID != uuid.Nil {
		seconds, ok, err := images.SongDurationByMBID(ctx, *track.MbzID)
		if err != nil {
			l.Debug().Err(err).Str("title", track.Title).Msg("durationFromMusicServer: MBID lookup failed")
		} else if ok {
			return seconds, true
		}
	}

	artist, album := trackArtistAndAlbum(ctx, store, track)
	if artist == "" {
		return 0, false
	}
	seconds, ok, err := images.SongDurationByTitle(ctx, track.Title, artist, album)
	if err != nil {
		l.Debug().Err(err).Str("title", track.Title).Msg("durationFromMusicServer: title lookup failed")
		return 0, false
	}
	return seconds, ok
}

// trackArtistAndAlbum returns the primary artist and the album title of a track,
// the two things a song search needs besides the title.
func trackArtistAndAlbum(ctx context.Context, store durationStore, track *models.Track) (artist, album string) {
	artists, err := store.GetArtistsForTrack(ctx, track.ID)
	if err == nil {
		for _, a := range artists {
			if a.IsPrimary {
				artist = a.Name
				break
			}
		}
		if artist == "" && len(artists) > 0 {
			artist = artists[0].Name
		}
	}
	if track.AlbumID != 0 {
		if al, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: track.AlbumID}); err == nil && al != nil {
			album = al.Title
		}
	}
	return artist, album
}
