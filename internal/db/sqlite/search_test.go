package sqlite

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// The search functions attach the artists of the top hits after the result rows
// are closed. If they ran the lookups while the rows were still open, the
// in-memory store with its single connection would deadlock — these tests would
// hang, not fail.
func TestSearchTracksAttachesArtists(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Alpha"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Release One", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Hello World", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)

	tracks, err := store.SearchTracks(ctx, "Hello")
	require.NoError(t, err)
	require.Len(t, tracks, 1)
	assert.Equal(t, "Hello World", tracks[0].Title)
	assert.Equal(t, []string{"Alpha"}, artistNames(tracks[0].Artists))
}

func TestSearchAlbumsAttachesArtists(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)

	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Alpha"})
	require.NoError(t, err)
	_, err = store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Release One", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)

	albums, err := store.SearchAlbums(ctx, "Release")
	require.NoError(t, err)
	require.Len(t, albums, 1)
	assert.Equal(t, "Release One", albums[0].Title)
	assert.Equal(t, []string{"Alpha"}, artistNames(albums[0].Artists))
}

func artistNames(artists []models.SimpleArtist) []string {
	names := make([]string, 0, len(artists))
	for _, a := range artists {
		names = append(names, a.Name)
	}
	return names
}
