package catalog

import (
	"context"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/metasrc"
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
// track. It reports false when no server is configured or nothing matched — in which
// case MusicBrainz may still answer — and an error when the server itself failed, so
// the backfill can tell a missing track from a server that does not answer.
func durationFromMusicServer(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
	if !metasrc.SubsonicConfigured() {
		return 0, false, nil
	}

	// The recording ID is the strongest key there is: the server matches it
	// exactly, so a hit does not need to be compared with anything.
	if track.MbzID != nil && *track.MbzID != uuid.Nil {
		seconds, ok, err := metasrc.SongDurationByMBID(ctx, *track.MbzID)
		if err != nil {
			return 0, false, err
		}
		if ok {
			return seconds, true, nil
		}
	}

	artist, album := trackArtistAndAlbum(ctx, store, track)
	if artist == "" {
		return 0, false, nil
	}
	seconds, ok, err := metasrc.SongDurationByTitle(ctx, track.Title, artist, album)
	if err != nil {
		return 0, false, err
	}
	return seconds, ok, nil
}

// trackArtistAndAlbum returns the primary artist and the album title of a track,
// the two things a song search needs besides the title.
func trackArtistAndAlbum(ctx context.Context, store durationStore, track *models.Track) (artist, album string) {
	l := logger.FromContext(ctx)
	artists, err := store.GetArtistsForTrack(ctx, track.ID)
	if err != nil {
		// A store error must not look like "no artist": that would send the track
		// to MusicBrainz as if the music server knew nothing about it.
		l.Debug().Err(err).Int32("track_id", track.ID).
			Msg("trackArtistAndAlbum: failed to read the artists of the track")
	} else {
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
		al, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: track.AlbumID})
		if err != nil {
			l.Debug().Err(err).Int32("album_id", track.AlbumID).
				Msg("trackArtistAndAlbum: failed to read the album of the track")
		} else if al != nil {
			album = al.Title
		}
	}
	return artist, album
}
