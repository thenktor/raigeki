package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
)

// AddListen adds one listen of a track at the given timestamp — what POST /listens
// does over HTTP, for history a scrobbler never reported.
func AddListen(getenv func(string) string, w io.Writer, version, commit string, trackID int32, timestamp int64, client string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("AddListen: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("AddListen: %w", err)
	}
	defer store.Close(ctx)

	if err := addListenData(ctx, l, store, trackID, timestamp, client); err != nil {
		return fmt.Errorf("AddListen: %w", err)
	}
	return nil
}

// addListenData is the part that talks to the database, separated so a test can
// hand in its own store.
func addListenData(ctx context.Context, l *zerolog.Logger, store db.DB, trackID int32, timestamp int64, client string) error {
	track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: trackID})
	if err != nil || track == nil {
		return fmt.Errorf("no track with id %d", trackID)
	}

	// The API answers 400 for this, the command says which stamp is too late.
	if now := time.Now().Unix(); timestamp > now {
		return fmt.Errorf("the timestamp %s is in the future, now is %s",
			listenTime(timestamp), listenTime(now))
	}

	// SaveListen inserts with OR IGNORE, so a second call would report success
	// for a listen that was already there.
	existing, err := store.GetListensPaginated(ctx, db.GetItemsOpts{
		Page:      1,
		Limit:     1,
		TrackID:   int(trackID),
		Timeframe: db.Timeframe{FromUnix: timestamp, ToUnix: timestamp},
	})
	if err != nil {
		return fmt.Errorf("look for the listen: %w", err)
	}
	if existing != nil && existing.TotalCount > 0 {
		l.Info().Msgf("The track %q already has a listen at %s", track.Title, listenTime(timestamp))
		return nil
	}

	// Without a session the listen belongs to the admin, the only account these
	// commands know about.
	user, err := store.GetAdminUser(ctx)
	if err != nil {
		return fmt.Errorf("read the admin user: %w", err)
	}
	if user == nil {
		return errors.New("no admin user found, start the server once to create it")
	}

	client = strings.TrimSpace(client)
	if client == "" {
		client = "Command line"
	}

	if err := store.SaveListen(ctx, db.SaveListenOpts{
		TrackID: trackID,
		Time:    time.Unix(timestamp, 0),
		UserID:  user.ID,
		Client:  client,
	}); err != nil {
		return fmt.Errorf("save the listen: %w", err)
	}

	l.Info().Msgf("Added the listen of the track %q (%d) at %s as %q",
		track.Title, trackID, listenTime(timestamp), client)
	return nil
}

// DeleteListen deletes one listen: the one of the track with trackID at the given
// timestamp. Track and time together identify it.
func DeleteListen(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, trackID int32, timestamp int64, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("DeleteListen: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("DeleteListen: %w", err)
	}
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

// DeleteListensInRange deletes every listen of a track between the two
// timestamps, both included. Both bounds are required: an open end would delete
// the whole history of the track on a typo.
func DeleteListensInRange(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, trackID int32, from, to time.Time, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("DeleteListensInRange: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("DeleteListensInRange: %w", err)
	}
	defer store.Close(ctx)

	if err := deleteListensInRangeData(ctx, l, store, w, confirm, trackID, from, to, force); err != nil {
		return fmt.Errorf("DeleteListensInRange: %w", err)
	}
	return nil
}

// deleteListensInRangeData is the part that talks to the database, separated so a
// test can hand in its own store.
func deleteListensInRangeData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, trackID int32, from, to time.Time, force bool) error {
	if from.After(to) {
		return fmt.Errorf("the range ends before it starts: %s is after %s", listenTime(from.Unix()), listenTime(to.Unix()))
	}

	track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: trackID})
	if err != nil || track == nil {
		return fmt.Errorf("no track with id %d", trackID)
	}

	// Count first: the question has to name how many listens are about to go,
	// and a range without any match is refused.
	existing, err := store.GetListensPaginated(ctx, db.GetItemsOpts{
		Page:      1,
		Limit:     1,
		TrackID:   int(trackID),
		Timeframe: db.Timeframe{FromUnix: from.Unix(), ToUnix: to.Unix()},
	})
	if err != nil {
		return fmt.Errorf("count the listens: %w", err)
	}
	if existing == nil || existing.TotalCount == 0 {
		return fmt.Errorf("the track %q has no listen between %s and %s", track.Title, listenTime(from.Unix()), listenTime(to.Unix()))
	}

	question := fmt.Sprintf("This deletes %s of the track %q between %s and %s, both included.",
		listensLabel(existing.TotalCount), track.Title, listenTime(from.Unix()), listenTime(to.Unix()))
	ok, err := confirmed(w, confirm, force, question, "DELETE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	deleted, err := store.DeleteListensInRange(ctx, trackID, from, to)
	if err != nil {
		return fmt.Errorf("delete the listens of track %d: %w", trackID, err)
	}
	l.Info().Msgf("Deleted %s of the track %q (%d) between %s and %s", listensLabel(deleted), track.Title, trackID, listenTime(from.Unix()), listenTime(to.Unix()))
	return nil
}

// listensLabel writes "1 listen" or "2 listens".
func listensLabel(n int64) string {
	if n == 1 {
		return "1 listen"
	}
	return fmt.Sprintf("%d listens", n)
}

// listenTime renders a unix timestamp the way it is stored, in UTC, so the
// output can be compared with the database without guessing a time zone.
func listenTime(timestamp int64) string {
	return time.Unix(timestamp, 0).UTC().Format("2006-01-02 15:04:05 UTC")
}
