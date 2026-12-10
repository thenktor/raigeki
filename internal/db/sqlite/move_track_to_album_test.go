package sqlite

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// Moving a track keeps its artists and listens, links those artists to the target
// album and deletes the source album when the track was its last one.
func TestMoveTrackToAlbum(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	require.NoError(t, err)
	second, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Second"})
	require.NoError(t, err)
	guest, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Guest"})
	require.NoError(t, err)

	source, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Source", ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)
	target, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Target", ArtistIDs: []int32{second.ID}})
	require.NoError(t, err)
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Moved", AlbumID: source.ID, ArtistIDs: []int32{first.ID, guest.ID}})
	require.NoError(t, err)

	require.NoError(t, store.MoveTrackToAlbum(ctx, track.ID, target.ID))

	moved, err := store.GetTrack(ctx, db.GetTrackOpts{ID: track.ID})
	require.NoError(t, err)
	assert.Equal(t, target.ID, moved.AlbumID)

	trackArtists, err := store.GetArtistsForTrack(ctx, track.ID)
	require.NoError(t, err)
	require.Len(t, trackArtists, 2, "the track lost or gained an artist")
	assert.Equal(t, first.ID, trackArtists[0].ID)
	assert.True(t, trackArtists[0].IsPrimary)

	albumArtists, err := store.GetArtistsForAlbum(ctx, target.ID)
	require.NoError(t, err)
	byID := map[int32]*models.Artist{}
	for _, a := range albumArtists {
		byID[a.ID] = a
	}
	assert.True(t, byID[second.ID].IsPrimary, "the target album lost its primary artist")
	assert.Contains(t, byID, first.ID, "the target album did not learn the track's artist")
	assert.Contains(t, byID, guest.ID, "the target album did not learn the track's guest")

	_, err = store.GetAlbum(ctx, db.GetAlbumOpts{ID: source.ID})
	assert.ErrorIs(t, err, db.ErrNotFound, "the empty source album was kept")
}

// A source album with another track stays, and so do its artist links.
func TestMoveTrackToAlbumKeepsTheSourceAlbum(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	require.NoError(t, err)
	second, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Second"})
	require.NoError(t, err)

	source, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Source", ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)
	target, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Target", ArtistIDs: []int32{second.ID}})
	require.NoError(t, err)
	moved, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Moved", AlbumID: source.ID, ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Stays", AlbumID: source.ID, ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)

	require.NoError(t, store.MoveTrackToAlbum(ctx, moved.ID, target.ID))

	kept, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: source.ID})
	require.NoError(t, err)
	assert.Equal(t, source.ID, kept.ID)

	sourceArtists, err := store.GetArtistsForAlbum(ctx, source.ID)
	require.NoError(t, err)
	require.Len(t, sourceArtists, 1)
	assert.Equal(t, first.ID, sourceArtists[0].ID)
	assert.True(t, sourceArtists[0].IsPrimary)
}

// A target album without a primary artist takes the primary artist of the track.
func TestMoveTrackToAlbumGivesTheTargetAPrimaryArtist(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "First"})
	require.NoError(t, err)
	second, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Second"})
	require.NoError(t, err)

	source, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Source", ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)
	target, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Target", ArtistIDs: []int32{second.ID}})
	require.NoError(t, err)
	require.NoError(t, store.SetPrimaryAlbumArtist(ctx, target.ID, second.ID, false))
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Moved", AlbumID: source.ID, ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)

	require.NoError(t, store.MoveTrackToAlbum(ctx, track.ID, target.ID))

	albumArtists, err := store.GetArtistsForAlbum(ctx, target.ID)
	require.NoError(t, err)
	byID := map[int32]*models.Artist{}
	for _, a := range albumArtists {
		byID[a.ID] = a
	}
	assert.True(t, byID[first.ID].IsPrimary, "the album was left without a primary artist")
	assert.False(t, byID[second.ID].IsPrimary)
}

// A track that is already on the album changes nothing.
func TestMoveTrackToAlbumSameAlbum(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Artist"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Album", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Track", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)

	require.NoError(t, store.MoveTrackToAlbum(ctx, track.ID, album.ID))

	moved, err := store.GetTrack(ctx, db.GetTrackOpts{ID: track.ID})
	require.NoError(t, err)
	assert.Equal(t, album.ID, moved.AlbumID)
}

// A missing track or target is reported as missing.
func TestMoveTrackToAlbumReportsMissingItems(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Artist"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Album", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Track", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)

	assert.ErrorIs(t, store.MoveTrackToAlbum(ctx, 999999, album.ID), db.ErrNotFound)
	assert.ErrorIs(t, store.MoveTrackToAlbum(ctx, track.ID, 999999), db.ErrNotFound)
}
