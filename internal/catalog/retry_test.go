package catalog_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
	_ "github.com/thenktor/raigeki/testing_init"
)

// A merge deletes every track without listens, library-wide — so it also removes
// the album and track a scrobble of entirely different artists was about to
// write. That write fails on the foreign key; the listen has to end up somewhere
// instead of only in the log.
func TestSubmitListenRetriesWhenTheAlbumIsGone(t *testing.T) {
	ctx, store, userID := newStore(t)

	// Lets the first write of the track run into the merge: it removes the last
	// artist link of the album, and the trigger removes the album.
	saboteur := &saboteurStore{Sqlite: store}

	err := catalog.SubmitListen(ctx, saboteur, catalog.SubmitListenOpts{
		Artist:     "Endhammer",
		TrackTitle: "Cosmic Egg",
		Time:       time.Unix(1700000000, 0),
		UserID:     userID,
		Client:     "test",
	})
	if err != nil {
		t.Fatalf("SubmitListen: %v", err)
	}

	if saboteur.trackWrites != 2 {
		t.Fatalf("SaveTrack was called %d times, want 2 (one failure, one retry)", saboteur.trackWrites)
	}
	assertListenOnExistingAlbum(t, store)
}

// An error that is not about a vanished row must not be retried: the second
// attempt could only fail the same way, and the caller should hear about it.
func TestSubmitListenDoesNotRetryOtherErrors(t *testing.T) {
	ctx, store, userID := newStore(t)
	boom := &saboteurStore{Sqlite: store, failWith: errors.New("disk is full")}

	err := catalog.SubmitListen(ctx, boom, catalog.SubmitListenOpts{
		Artist:     "Endhammer",
		TrackTitle: "Cosmic Egg",
		Time:       time.Unix(1700000000, 0),
		UserID:     userID,
		Client:     "test",
	})
	if err == nil {
		t.Fatal("SubmitListen: got nil, want the error back")
	}
	if boom.trackWrites != 1 {
		t.Fatalf("SaveTrack was called %d times, want 1", boom.trackWrites)
	}
}

func newStore(t *testing.T) (context.Context, *sqlite.Sqlite, int32) {
	t.Helper()
	l := zerolog.Nop()
	ctx := logger.NewContext(&l)
	store, err := sqlite.NewInMemory()
	if err != nil {
		t.Fatalf("NewInMemory: %v", err)
	}
	user, err := store.SaveUser(ctx, db.SaveUserOpts{Username: "admin", Password: "hunter2hunter2", Role: models.UserRoleAdmin})
	if err != nil {
		t.Fatalf("SaveUser: %v", err)
	}
	return ctx, store, user.ID
}

func assertListenOnExistingAlbum(t *testing.T, store *sqlite.Sqlite) {
	t.Helper()
	count, err := store.Count(`SELECT COUNT(*) FROM listens`)
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if count != 1 {
		t.Fatalf("listens = %d, want 1", count)
	}
	// the listen hangs on a track whose album exists, not on the deleted one
	var trackID int32
	if err := store.QueryRow(`
		SELECT t.id FROM listens l
		JOIN tracks t ON t.id = l.track_id
		JOIN releases r ON r.id = t.release_id`).Scan(&trackID); err != nil {
		t.Fatalf("the listen has no track with an album: %v", err)
	}
}

// saboteurStore breaks the first SaveTrack and then behaves like the real store.
type saboteurStore struct {
	*sqlite.Sqlite
	trackWrites int
	failWith    error // nil: delete the album instead, like a merge does
}

func (s *saboteurStore) SaveTrack(ctx context.Context, opts db.SaveTrackOpts) (*models.Track, error) {
	s.trackWrites++
	if s.trackWrites == 1 {
		if s.failWith != nil {
			return nil, s.failWith
		}
		if err := s.Exec(`DELETE FROM artist_releases WHERE release_id = ?`, opts.AlbumID); err != nil {
			return nil, fmt.Errorf("saboteur: %w", err)
		}
	}
	return s.Sqlite.SaveTrack(ctx, opts)
}
