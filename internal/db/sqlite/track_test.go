package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// A duration and an artist in one call: the artist links belong to the same
// transaction as the duration. Read and written through a second connection, they
// would wait for the write that transaction already holds — SQLITE_BUSY on a file
// database, and forever with the single connection of the in-memory store.
func TestUpdateTrackWritesDurationAndArtistsTogether(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	if err != nil {
		t.Fatalf("NewInMemory: %v", err)
	}

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	second, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Second"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "An Album", ArtistIDs: []int32{first.ID}})
	if err != nil {
		t.Fatalf("SaveAlbum: %v", err)
	}
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "A Track", AlbumID: album.ID, ArtistIDs: []int32{first.ID}})
	if err != nil {
		t.Fatalf("SaveTrack: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- store.UpdateTrack(ctx, db.UpdateTrackOpts{
			ID:             track.ID,
			Duration:       200,
			DurationSource: models.DurationManual,
			AddArtists:     []int32{second.ID},
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("UpdateTrack: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("UpdateTrack blocked: the artist links must not be written through a second connection")
	}

	updated, err := store.GetTrack(ctx, db.GetTrackOpts{ID: track.ID})
	if err != nil {
		t.Fatalf("GetTrack: %v", err)
	}
	if updated.Duration != 200 || updated.DurationSource != models.DurationManual {
		t.Fatalf("duration = %d from %q, want 200 from %q", updated.Duration, updated.DurationSource, models.DurationManual)
	}

	artists, err := store.GetArtistsForTrack(ctx, track.ID)
	if err != nil {
		t.Fatalf("GetArtistsForTrack: %v", err)
	}
	if len(artists) != 2 {
		t.Fatalf("the track has %d artists, want 2", len(artists))
	}

	// the album of the track carries the new artist as well, without making it
	// the primary one
	linked, err := store.RowExists(
		`SELECT EXISTS (SELECT 1 FROM artist_releases WHERE release_id = ? AND artist_id = ? AND is_primary = false)`,
		album.ID, second.ID)
	if err != nil {
		t.Fatalf("RowExists: %v", err)
	}
	if !linked {
		t.Fatal("the album did not get the artist the track got")
	}
}

// An id that is not there is reported as a missing track, the way the read that
// used to happen in this branch reported it.
func TestUpdateTrackArtistsForMissingTrack(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	if err != nil {
		t.Fatalf("NewInMemory: %v", err)
	}
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Somebody"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}

	err = store.UpdateTrack(ctx, db.UpdateTrackOpts{ID: 999999, AddArtists: []int32{artist.ID}})
	if !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("UpdateTrack: got %v, want %v", err, db.ErrNotFound)
	}
}

// The count a backfill reports at the end is the library, not the run: it has to
// include the tracks the run did not reach.
func TestCountTracksWithoutDuration(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Gamma Ray"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Power Plant", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)

	count, err := store.CountTracksWithoutDuration(ctx)
	require.NoError(t, err)
	assert.Zero(t, count, "an empty library has no track without a duration")

	withDuration, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Anywhere in the Galaxy", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	withoutDuration, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Send Me a Sign", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)

	count, err = store.CountTracksWithoutDuration(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)

	require.NoError(t, store.UpdateTrack(ctx, db.UpdateTrackOpts{
		ID:             withDuration.ID,
		Duration:       292,
		DurationSource: models.DurationSubsonic,
	}))

	count, err = store.CountTracksWithoutDuration(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)
	assert.NotZero(t, withoutDuration.ID)
}
