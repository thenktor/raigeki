package engine

import (
	"context"
	"fmt"
	"io"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// RemoveTrackArtist takes an artist off a track. The artist stays as long as it
// has other tracks; the primary one cannot be removed.
func RemoveTrackArtist(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, trackID, artistID int32, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("RemoveTrackArtist: %w", err)
	}

	store := connectDB(l)
	defer store.Close(ctx)

	if err := removeTrackArtistData(ctx, l, store, w, confirm, trackID, artistID, force); err != nil {
		return fmt.Errorf("RemoveTrackArtist: %w", err)
	}
	return nil
}

// removeTrackArtistData is the part that talks to the database, separated so a
// test can hand in its own store.
func removeTrackArtistData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, trackID, artistID int32, force bool) error {
	track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: trackID})
	if err != nil || track == nil {
		return fmt.Errorf("no track with id %d", trackID)
	}
	artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: artistID})
	if err != nil || artist == nil {
		return fmt.Errorf("no artist with id %d", artistID)
	}

	// The API answered 204 for all of this without doing anything: say what is
	// wrong instead of pretending.
	linked, err := store.GetArtistsForTrack(ctx, trackID)
	if err != nil {
		return fmt.Errorf("read the artists of track %d: %w", trackID, err)
	}
	var onTrack *models.Artist
	for _, a := range linked {
		if a.ID == artistID {
			onTrack = a
			break
		}
	}
	if onTrack == nil {
		return fmt.Errorf("the track %q has no artist %q", track.Title, artist.Name)
	}
	if onTrack.IsPrimary {
		return fmt.Errorf("%q is the primary artist of the track %q, make another one primary first", artist.Name, track.Title)
	}

	question := fmt.Sprintf("This removes the artist %q from the track %q. If that was the artist's last track, the artist is deleted with it.",
		artist.Name, track.Title)
	ok, err := confirmed(w, confirm, force, question, "DELETE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	if err := store.UpdateTrack(ctx, db.UpdateTrackOpts{ID: trackID, RemoveArtists: []int32{artistID}}); err != nil {
		return fmt.Errorf("remove artist %d from track %d: %w", artistID, trackID, err)
	}
	l.Info().Msgf("Removed the artist %q (%d) from the track %q (%d)", artist.Name, artistID, track.Title, trackID)
	return nil
}
