package sqlite

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// Moving a track to one artist replaces its credits and keeps the album in step:
// the new artist is linked to the album as well, the artist that lost its last
// track is cleaned up with the rest.
func TestMoveTrackToArtistReplacesTheCredits(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	require.NoError(t, err)
	second, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Second"})
	require.NoError(t, err)
	target, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Target"})
	require.NoError(t, err)

	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Shared Album", ArtistIDs: []int32{first.ID, second.ID}})
	require.NoError(t, err)
	moved, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "One", AlbumID: album.ID, ArtistIDs: []int32{first.ID, second.ID}})
	require.NoError(t, err)
	// the first artist keeps a track of the album, so only the second one is
	// left without any
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Two", AlbumID: album.ID, ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)

	require.NoError(t, store.MoveTrackToArtist(ctx, moved.ID, target.ID))

	trackArtists, err := store.GetArtistsForTrack(ctx, moved.ID)
	require.NoError(t, err)
	require.Len(t, trackArtists, 1)
	assert.Equal(t, target.ID, trackArtists[0].ID)
	assert.True(t, trackArtists[0].IsPrimary, "the artist that stayed is not primary")

	albumArtists, err := store.GetArtistsForAlbum(ctx, album.ID)
	require.NoError(t, err)
	byID := map[int32]*models.Artist{}
	for _, a := range albumArtists {
		byID[a.ID] = a
	}
	assert.Contains(t, byID, target.ID, "the album did not get the artist of its track")
	assert.NotContains(t, byID, second.ID, "the album kept the artist without a track")
	assert.True(t, byID[first.ID].IsPrimary, "the track move took the primary place from the album")

	_, err = store.GetArtist(ctx, db.GetArtistOpts{ID: second.ID})
	assert.ErrorIs(t, err, db.ErrNotFound, "the artist without a track was kept")
}

// The artist of a track is also the only artist of its album: the cleanup must
// not take the release with the artist whose last track moved away.
func TestMoveTrackToArtistKeepsTheAlbum(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	require.NoError(t, err)
	target, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Target"})
	require.NoError(t, err)

	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Only Album", ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Only Track", AlbumID: album.ID, ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)

	require.NoError(t, store.MoveTrackToArtist(ctx, track.ID, target.ID))

	kept, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: album.ID})
	require.NoError(t, err)
	assert.Equal(t, album.ID, kept.ID, "the move deleted the album with its last artist")

	trackArtists, err := store.GetArtistsForTrack(ctx, track.ID)
	require.NoError(t, err)
	require.Len(t, trackArtists, 1)
	assert.Equal(t, target.ID, trackArtists[0].ID)
	assert.True(t, trackArtists[0].IsPrimary)

	albumArtists, err := store.GetArtistsForAlbum(ctx, album.ID)
	require.NoError(t, err)
	require.Len(t, albumArtists, 1)
	assert.Equal(t, target.ID, albumArtists[0].ID)
	assert.True(t, albumArtists[0].IsPrimary, "the album was left without a primary artist")
}

// Moving an album takes its tracks along by default: every track credits the
// target and nobody else. The artists that lose their last track are cleaned up.
func TestMoveAlbumToArtistTakesTheTracksAlong(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	require.NoError(t, err)
	second, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Second"})
	require.NoError(t, err)
	target, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Target"})
	require.NoError(t, err)

	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Shared Album", ArtistIDs: []int32{first.ID, second.ID}})
	require.NoError(t, err)
	var tracks []*models.Track
	for _, title := range []string{"One", "Two"} {
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: title, AlbumID: album.ID, ArtistIDs: []int32{first.ID, second.ID}})
		require.NoError(t, err)
		tracks = append(tracks, track)
	}

	require.NoError(t, store.MoveAlbumToArtist(ctx, album.ID, target.ID, true))

	albumArtists, err := store.GetArtistsForAlbum(ctx, album.ID)
	require.NoError(t, err)
	require.Len(t, albumArtists, 1)
	assert.Equal(t, target.ID, albumArtists[0].ID)
	assert.True(t, albumArtists[0].IsPrimary, "the artist that stayed is not primary")

	for _, track := range tracks {
		trackArtists, err := store.GetArtistsForTrack(ctx, track.ID)
		require.NoError(t, err)
		require.Len(t, trackArtists, 1, "track %q kept another artist", track.Title)
		assert.Equal(t, target.ID, trackArtists[0].ID)
		assert.True(t, trackArtists[0].IsPrimary)
	}

	// neither old artist has a track left
	_, err = store.GetArtist(ctx, db.GetArtistOpts{ID: first.ID})
	assert.ErrorIs(t, err, db.ErrNotFound)
	_, err = store.GetArtist(ctx, db.GetArtistOpts{ID: second.ID})
	assert.ErrorIs(t, err, db.ErrNotFound)
}

// With withTracks false only the album link changes; the tracks keep their own
// credits.
func TestMoveAlbumToArtistWithoutTracks(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	require.NoError(t, err)
	second, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Second"})
	require.NoError(t, err)
	target, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Target"})
	require.NoError(t, err)

	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Shared Album", ArtistIDs: []int32{first.ID, second.ID}})
	require.NoError(t, err)
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "One", AlbumID: album.ID, ArtistIDs: []int32{first.ID, second.ID}})
	require.NoError(t, err)

	require.NoError(t, store.MoveAlbumToArtist(ctx, album.ID, target.ID, false))

	albumArtists, err := store.GetArtistsForAlbum(ctx, album.ID)
	require.NoError(t, err)
	require.Len(t, albumArtists, 1)
	assert.Equal(t, target.ID, albumArtists[0].ID)
	assert.True(t, albumArtists[0].IsPrimary)

	trackArtists, err := store.GetArtistsForTrack(ctx, track.ID)
	require.NoError(t, err)
	assert.Len(t, trackArtists, 2, "the album move changed the credits of its tracks")
}

// An album without tracks keeps its new artist instead of being deleted by the
// release trigger when the old link goes.
func TestMoveAlbumToArtistKeepsAnEmptyAlbum(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	require.NoError(t, err)
	target, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Target"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "No Tracks", ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)

	require.NoError(t, store.MoveAlbumToArtist(ctx, album.ID, target.ID, true))

	kept, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: album.ID})
	require.NoError(t, err)
	assert.Equal(t, album.ID, kept.ID)

	albumArtists, err := store.GetArtistsForAlbum(ctx, album.ID)
	require.NoError(t, err)
	require.Len(t, albumArtists, 1)
	assert.Equal(t, target.ID, albumArtists[0].ID)
}

// The artists of the tracks are listed without the album links that point at
// them; the move needs them before it removes their credits.
func TestGetArtistsForAlbumTracks(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	require.NoError(t, err)
	second, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Second"})
	require.NoError(t, err)
	target, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Target"})
	require.NoError(t, err)

	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Album", ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "One", AlbumID: album.ID, ArtistIDs: []int32{first.ID, second.ID}})
	require.NoError(t, err)
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Two", AlbumID: album.ID, ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)

	artists, err := store.GetArtistsForAlbumTracks(ctx, album.ID)
	require.NoError(t, err)

	got := map[int32]bool{}
	for _, a := range artists {
		got[a.ID] = true
	}
	assert.True(t, got[first.ID], "the album's artist is missing")
	assert.True(t, got[second.ID], "the artist of only one track is missing")
	assert.False(t, got[target.ID], "an artist without a track was listed")
}

// A missing item is reported as missing, not as a write that changed nothing.
func TestMoveToArtistReportsMissingItems(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	target, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Target"})
	require.NoError(t, err)

	assert.ErrorIs(t, store.MoveTrackToArtist(ctx, 999999, target.ID), db.ErrNotFound)
	assert.ErrorIs(t, store.MoveAlbumToArtist(ctx, 999999, target.ID, true), db.ErrNotFound)
}
