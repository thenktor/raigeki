package engine

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/db"
)

// MoveToAlbum moves one track to another album. The track keeps its artists and
// its listens; the target album learns the artists, and a source album that is
// left without a track is deleted with its name and picture.
func MoveToAlbum(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, trackID, albumID int32, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("MoveToAlbum: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("MoveToAlbum: %w", err)
	}
	defer store.Close(ctx)

	if err := moveToAlbumData(ctx, l, store, w, confirm, trackID, albumID, force); err != nil {
		return fmt.Errorf("MoveToAlbum: %w", err)
	}
	return nil
}

// moveToAlbumData is the part that talks to the database, separated so a test
// can hand in its own store.
func moveToAlbumData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, trackID, albumID int32, force bool) error {
	track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: trackID})
	if err != nil || track == nil {
		return fmt.Errorf("no track with id %d", trackID)
	}
	target, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: albumID})
	if err != nil || target == nil {
		return fmt.Errorf("no album with id %d", albumID)
	}
	if track.AlbumID == albumID {
		l.Info().Msgf("The track %q (%d) is already on the album %q", track.Title, trackID, target.Title)
		return nil
	}

	sourceLabel := fmt.Sprintf("the album %d", track.AlbumID)
	if source, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: track.AlbumID}); err == nil && source != nil {
		sourceLabel = fmt.Sprintf("the album %q (%d)", source.Title, track.AlbumID)
	}

	question := fmt.Sprintf("This moves the track %q (%d) from %s to the album %q (%d). The target album learns the artists of the track; if this was the last track of %s, that album is deleted.",
		track.Title, trackID, sourceLabel, target.Title, albumID, sourceLabel)
	ok, err := confirmed(w, confirm, force, question, "DELETE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	if err := store.MoveTrackToAlbum(ctx, trackID, albumID); err != nil {
		return fmt.Errorf("move track %d to album %d: %w", trackID, albumID, err)
	}

	// The source album may be gone now; say so instead of leaving the user with
	// a move that silently took a release away.
	if _, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: track.AlbumID}); errors.Is(err, db.ErrNotFound) {
		l.Info().Msgf("Moved the track %q (%d) from %s to the album %q (%d); the source album was empty and is gone",
			track.Title, trackID, sourceLabel, target.Title, albumID)
		return nil
	}
	l.Info().Msgf("Moved the track %q (%d) from %s to the album %q (%d)",
		track.Title, trackID, sourceLabel, target.Title, albumID)
	return nil
}
