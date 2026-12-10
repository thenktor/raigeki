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

type moveAlbumFixture struct {
	store  *sqlite.Sqlite
	source *models.Album
	target *models.Album
	track  *models.Track
}

func newMoveAlbumFixture(t *testing.T) moveAlbumFixture {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	sourceArtist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Source Artist"})
	require.NoError(t, err)
	targetArtist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Target Artist"})
	require.NoError(t, err)

	source, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Source Album", ArtistIDs: []int32{sourceArtist.ID}})
	require.NoError(t, err)
	target, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Target Album", ArtistIDs: []int32{targetArtist.ID}})
	require.NoError(t, err)
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Moved Track", AlbumID: source.ID, ArtistIDs: []int32{sourceArtist.ID}})
	require.NoError(t, err)

	return moveAlbumFixture{store: store, source: source, target: target, track: track}
}

func TestMoveToAlbum(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	f := newMoveAlbumFixture(t)

	// without the word the track stays where it is
	err := moveToAlbumData(ctx, &l, f.store, io.Discard, strings.NewReader("ja\n"), f.track.ID, f.target.ID, false)
	require.ErrorIs(t, err, errNothingDeleted)
	track, err := f.store.GetTrack(ctx, db.GetTrackOpts{ID: f.track.ID})
	require.NoError(t, err)
	assert.Equal(t, f.source.ID, track.AlbumID, "the refused move changed the track")

	require.NoError(t, moveToAlbumData(ctx, &l, f.store, io.Discard, strings.NewReader("DELETE\n"), f.track.ID, f.target.ID, false))

	track, err = f.store.GetTrack(ctx, db.GetTrackOpts{ID: f.track.ID})
	require.NoError(t, err)
	assert.Equal(t, f.target.ID, track.AlbumID)

	// the track was the only one on the source album
	_, err = f.store.GetAlbum(ctx, db.GetAlbumOpts{ID: f.source.ID})
	assert.ErrorIs(t, err, db.ErrNotFound, "the empty source album was kept")
}

func TestMoveToAlbumSameAlbumDoesNotAsk(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	f := newMoveAlbumFixture(t)

	require.NoError(t, moveToAlbumData(ctx, &l, f.store, io.Discard, strings.NewReader(""), f.track.ID, f.source.ID, false))

	track, err := f.store.GetTrack(ctx, db.GetTrackOpts{ID: f.track.ID})
	require.NoError(t, err)
	assert.Equal(t, f.source.ID, track.AlbumID)
}

func TestMoveToAlbumRefusesUnknownIDs(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	f := newMoveAlbumFixture(t)

	require.ErrorContains(t,
		moveToAlbumData(ctx, &l, f.store, io.Discard, strings.NewReader("DELETE\n"), 999999, f.target.ID, true),
		"no track with id 999999")
	require.ErrorContains(t,
		moveToAlbumData(ctx, &l, f.store, io.Discard, strings.NewReader("DELETE\n"), f.track.ID, 999999, true),
		"no album with id 999999")
}
