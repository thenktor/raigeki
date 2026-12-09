package engine

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/logger"
)

// Two spellings of one band are a duplicate; the report says which kind of
// duplicate it is, because that decides whether a human has to look.
func TestFindDuplicatesData(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	saveAlbumWithTrack := func(artistID int32, album, track string) int32 {
		t.Helper()
		al, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: album, ArtistIDs: []int32{artistID}})
		require.NoError(t, err)
		_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: track, AlbumID: al.ID, ArtistIDs: []int32{artistID}})
		require.NoError(t, err)
		return al.ID
	}

	// two spellings of one artist
	upper, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "StormWarrior"})
	require.NoError(t, err)
	lower, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Stormwarrior"})
	require.NoError(t, err)
	saveAlbumWithTrack(upper.ID, "StormWarrior", "The Oath")
	saveAlbumWithTrack(lower.ID, "Bound by the Oath", "Bound by the Oath")

	// the same album title twice under one artist: a duplicate for sure
	other, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Paradox"})
	require.NoError(t, err)
	saveAlbumWithTrack(other.ID, "Heresy", "Heresy")
	saveAlbumWithTrack(other.ID, "Heresy", "Heresy (live)")

	// a third spelling variant of an album title
	saveAlbumWithTrack(other.ID, "Collision Course", "One")
	saveAlbumWithTrack(other.ID, "Collision course", "Two")

	// the same track title on an album of the same name, but by another artist:
	// not a duplicate, and the artist is part of the key
	third, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Cover Band"})
	require.NoError(t, err)
	saveAlbumWithTrack(third.ID, "Heresy", "Heresy")

	var out bytes.Buffer
	require.ErrorContains(t, findDuplicatesData(logCtx, &l, store, &out, ""), "groups, see above")

	report := out.String()
	assert.Contains(t, report, "Artists, spelling differs (1 group)")
	assert.Contains(t, report, "StormWarrior")
	assert.Contains(t, report, "Stormwarrior")
	assert.Contains(t, report, "Albums, same spelling (1 group)")
	// "Heresy" by Paradox and "Heresy" by Cover Band share title and album name
	// but not the artist, so no track group may contain both
	for _, line := range strings.Split(report, "\n") {
		if strings.Contains(line, "Heresy") && strings.Contains(line, "Cover Band") {
			t.Fatalf("tracks of different artists were grouped: %s", line)
		}
	}
	assert.Contains(t, report, "Albums, spelling differs (1 group)")
	assert.Contains(t, report, "Collision Course")
	assert.Contains(t, report, "Nothing was changed")
}

// The report answers with an exit code, like check; a clean library is not an error.
func TestFindDuplicatesClean(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Savatage"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Hall of the Mountain King", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Hall of the Mountain King", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)

	var out bytes.Buffer
	require.NoError(t, findDuplicatesData(logCtx, &l, store, &out, ""))
	assert.Contains(t, out.String(), "No entries differ only in spelling.")
}

// -kind narrows the report to one table.
func TestFindDuplicatesKind(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	_, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "WIZO"})
	require.NoError(t, err)
	_, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Wizo"})
	require.NoError(t, err)

	var out bytes.Buffer
	require.ErrorContains(t, findDuplicatesData(logCtx, &l, store, &out, "artist"), "1 group,")
	assert.Contains(t, out.String(), "Artists, spelling differs (1 group)")
	assert.NotContains(t, out.String(), "Albums")
}

// The two groups are told apart by the whole name, not only by the title: an album
// whose artist is spelled differently is a variant group, not a certain duplicate.
func TestSplitByCertainty(t *testing.T) {
	same := []db.DuplicateItem{{ID: 1, Name: "Heresy", Artist: "Paradox"}, {ID: 2, Name: "Heresy", Artist: "Paradox"}}
	artistDiffers := []db.DuplicateItem{{ID: 3, Name: "Heresy", Artist: "Paradox"}, {ID: 4, Name: "Heresy", Artist: "PARADOX"}}
	titleDiffers := []db.DuplicateItem{{ID: 5, Name: "Heresy", Artist: "A"}, {ID: 6, Name: "heresy", Artist: "A"}}

	exact, variant := splitByCertainty([][]db.DuplicateItem{same, artistDiffers, titleDiffers})
	assert.Len(t, exact, 1, "only the byte-identical group is a certain duplicate")
	assert.Equal(t, int32(1), exact[0][0].ID)
	assert.Len(t, variant, 2)
}
