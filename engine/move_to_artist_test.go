package engine

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/models"
)

type moveArtistFixture struct {
	store  *sqlite.Sqlite
	first  *models.Artist
	second *models.Artist
	target *models.Artist
	album  *models.Album
	track  *models.Track
	other  *models.Track
}

func newMoveArtistFixture(t *testing.T) moveArtistFixture {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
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
	other, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Two", AlbumID: album.ID, ArtistIDs: []int32{first.ID}})
	require.NoError(t, err)

	return moveArtistFixture{store: store, first: first, second: second, target: target, album: album, track: track, other: other}
}

func TestMoveToArtistTrack(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	f := newMoveArtistFixture(t)

	// without the word the credits stay as they are
	err := moveToArtistData(ctx, &l, f.store, io.Discard, strings.NewReader("ja\n"), "track", f.track.ID, f.target.ID, false, false)
	require.ErrorIs(t, err, errNothingDeleted)
	artists, err := f.store.GetArtistsForTrack(ctx, f.track.ID)
	require.NoError(t, err)
	assert.Len(t, artists, 2, "the refused move changed the track")

	require.NoError(t, moveToArtistData(ctx, &l, f.store, io.Discard, strings.NewReader("DELETE\n"), "track", f.track.ID, f.target.ID, false, false))

	artists, err = f.store.GetArtistsForTrack(ctx, f.track.ID)
	require.NoError(t, err)
	require.Len(t, artists, 1)
	assert.Equal(t, f.target.ID, artists[0].ID)
	assert.True(t, artists[0].IsPrimary)

	// the second artist had only this track; the album keeps the first one
	// because the other track still credits it
	_, err = f.store.GetArtist(ctx, db.GetArtistOpts{ID: f.second.ID})
	assert.ErrorIs(t, err, db.ErrNotFound, "the artist without a track was kept")
	albumArtists, err := f.store.GetArtistsForAlbum(ctx, f.album.ID)
	require.NoError(t, err)
	assert.Len(t, albumArtists, 2, "the album should credit the first artist and the target")
}

func TestMoveToArtistAlbumTakesTheTracksAlong(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	f := newMoveArtistFixture(t)

	require.NoError(t, moveToArtistData(ctx, &l, f.store, io.Discard, strings.NewReader("DELETE\n"), "album", f.album.ID, f.target.ID, true, false))

	albumArtists, err := f.store.GetArtistsForAlbum(ctx, f.album.ID)
	require.NoError(t, err)
	require.Len(t, albumArtists, 1)
	assert.Equal(t, f.target.ID, albumArtists[0].ID)
	assert.True(t, albumArtists[0].IsPrimary)

	for _, track := range []*models.Track{f.track, f.other} {
		trackArtists, err := f.store.GetArtistsForTrack(ctx, track.ID)
		require.NoError(t, err)
		require.Len(t, trackArtists, 1, "track %q kept another artist", track.Title)
		assert.Equal(t, f.target.ID, trackArtists[0].ID)
		assert.True(t, trackArtists[0].IsPrimary)
	}

	// asking again is not a failure and needs no confirmation
	require.NoError(t, moveToArtistData(ctx, &l, f.store, io.Discard, strings.NewReader(""), "album", f.album.ID, f.target.ID, true, true))
}

func TestMoveToArtistAlbumWithoutTracks(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	f := newMoveArtistFixture(t)

	require.NoError(t, moveToArtistData(ctx, &l, f.store, io.Discard, strings.NewReader("DELETE\n"), "album", f.album.ID, f.target.ID, false, false))

	albumArtists, err := f.store.GetArtistsForAlbum(ctx, f.album.ID)
	require.NoError(t, err)
	require.Len(t, albumArtists, 1)
	assert.Equal(t, f.target.ID, albumArtists[0].ID)
	assert.True(t, albumArtists[0].IsPrimary)

	trackArtists, err := f.store.GetArtistsForTrack(ctx, f.track.ID)
	require.NoError(t, err)
	assert.Len(t, trackArtists, 2, "-not-tracks changed the credits of a track")
}

// An item that has no other artist is only made primary; there is nothing to
// delete, so the command does not ask.
func TestMoveToArtistWithoutAnotherArtistDoesNotAsk(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	target, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Target"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Solo", ArtistIDs: []int32{target.ID}})
	require.NoError(t, err)
	// the only artist is there, just not the primary one
	require.NoError(t, store.SetPrimaryAlbumArtist(ctx, album.ID, target.ID, false))

	require.NoError(t, moveToArtistData(ctx, &l, store, io.Discard, strings.NewReader(""), "album", album.ID, target.ID, true, false))

	artists, err := store.GetArtistsForAlbum(ctx, album.ID)
	require.NoError(t, err)
	require.Len(t, artists, 1)
	assert.Equal(t, target.ID, artists[0].ID)
	assert.True(t, artists[0].IsPrimary)
}

func TestMoveToArtistRefusesUnknownKind(t *testing.T) {
	err := MoveToArtist(func(string) string { return "" }, io.Discard, strings.NewReader(""), "vTest", "testsha", "artist", 1, 1, true, true)
	require.ErrorContains(t, err, `unknown kind "artist"`)
}

func TestMoveToArtistRefusesUnknownIDs(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	f := newMoveArtistFixture(t)

	require.ErrorContains(t,
		moveToArtistData(ctx, &l, f.store, io.Discard, strings.NewReader("DELETE\n"), "track", 999999, f.target.ID, false, true),
		"no track with id 999999")
	require.ErrorContains(t,
		moveToArtistData(ctx, &l, f.store, io.Discard, strings.NewReader("DELETE\n"), "track", f.track.ID, 999999, false, true),
		"no artist with id 999999")
	require.ErrorContains(t,
		moveToArtistData(ctx, &l, f.store, io.Discard, strings.NewReader("DELETE\n"), "album", 999999, f.target.ID, true, true),
		"no album with id 999999")
}
