package engine

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
)

// DeleteListen deletes one listen: the one of the track with trackID at the given
// timestamp. Track and time together identify it.
func DeleteListen(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, trackID int32, timestamp int64, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("DeleteListen: %w", err)
	}

	store := connectDB(l)
	defer store.Close(ctx)

	if err := deleteListenData(ctx, l, store, w, confirm, trackID, timestamp, force); err != nil {
		return fmt.Errorf("DeleteListen: %w", err)
	}
	return nil
}

// deleteListenData is the part that talks to the database, separated so a test
// can hand in its own store.
func deleteListenData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, trackID int32, timestamp int64, force bool) error {
	track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: trackID})
	if err != nil || track == nil {
		return fmt.Errorf("no track with id %d", trackID)
	}

	// The API answered 204 for a listen that was not there; find out first.
	existing, err := store.GetListensPaginated(ctx, db.GetItemsOpts{
		Page:      1,
		Limit:     1,
		TrackID:   int(trackID),
		Timeframe: db.Timeframe{FromUnix: timestamp, ToUnix: timestamp},
	})
	if err != nil {
		return fmt.Errorf("look for the listen: %w", err)
	}
	if existing == nil || existing.TotalCount == 0 {
		return fmt.Errorf("the track %q has no listen at %s", track.Title, listenTime(timestamp))
	}

	question := fmt.Sprintf("This deletes the listen of the track %q at %s.", track.Title, listenTime(timestamp))
	ok, err := confirmed(w, confirm, force, question, "DELETE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	if err := store.DeleteListen(ctx, trackID, time.Unix(timestamp, 0)); err != nil {
		return fmt.Errorf("delete listen of track %d at %d: %w", trackID, timestamp, err)
	}
	l.Info().Msgf("Deleted the listen of the track %q (%d) at %s", track.Title, trackID, listenTime(timestamp))
	return nil
}

// listenTime renders a unix timestamp the way it is stored, in UTC, so the
// output can be compared with the database without guessing a time zone.
func listenTime(timestamp int64) string {
	return time.Unix(timestamp, 0).UTC().Format("2006-01-02 15:04:05 UTC")
}
