package engine

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/models"
)

// seedPseudoAlbum creates an album named after its only track, the shape an import
// without a release name leaves behind.
func seedPseudoAlbum(t *testing.T, store *sqlite.Sqlite, artist string, album string, mbzID uuid.UUID) (albumID, artistID int32) {
	t.Helper()
	ctx := context.Background()
	a, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: artist})
	require.NoError(t, err)
	var mbz uuid.UUID
	if mbzID != uuid.Nil {
		mbz = mbzID
	}
	al, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: album, ArtistIDs: []int32{a.ID}, MusicBrainzID: mbz})
	require.NoError(t, err)
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: album, AlbumID: al.ID, ArtistIDs: []int32{a.ID}})
	require.NoError(t, err)
	return al.ID, a.ID
}

func fakeRelease(title string, artists ...string) *mbz.MusicBrainzRelease {
	credit := make([]mbz.MusicBrainzArtistCredit, 0, len(artists))
	for _, name := range artists {
		credit = append(credit, mbz.MusicBrainzArtistCredit{Name: name, Artist: mbz.MusicBrainzArtist{Name: name}})
	}
	return &mbz.MusicBrainzRelease{Title: title, ArtistCredit: credit}
}

func TestFixAlbumTitlesReportAndFix(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	wrongID := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	singleID := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	wrong, _ := seedPseudoAlbum(t, store, "Radiohead", "Creep", wrongID)
	single, _ := seedPseudoAlbum(t, store, "HIM", "Solitary Man", singleID)

	mbzc := &mbz.MbzMockCaller{Releases: map[uuid.UUID]*mbz.MusicBrainzRelease{
		wrongID:  fakeRelease("Pablo Honey", "Radiohead"),
		singleID: fakeRelease("Solitary Man", "HIM"),
	}}

	var out bytes.Buffer
	err = fixAlbumTitlesData(logCtx, &l, store, &out, nil, mbzc, false, false, string(sourceMusicBrainz), false, false, 0)
	require.ErrorContains(t, err, "1 album to fix", "the report alone has to say that something is to do")

	report := out.String()
	assert.Contains(t, report, "Pablo Honey")
	// the three outcomes have their own table
	assert.Contains(t, report, "Rename (1)")
	assert.Contains(t, report, "Merge (needs -merge) (0)")
	assert.Contains(t, report, "Skipped (1)")
	assert.Contains(t, report, "single, nothing to do")
	assert.Contains(t, report, "2 checked: 1 to rename, 1 already correct, 0 with an existing target")
	// what the run uses is printed before it starts, the credentials masked
	assert.Contains(t, report, "Source")
	assert.Contains(t, report, "RAIGEKI_MUSICBRAINZ_RATE_LIMIT")

	// nothing changed without -fix-it
	album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: wrong})
	require.NoError(t, err)
	assert.Equal(t, "Creep", album.Title, "the report must not rename anything")

	// with -fix-it and the word
	out.Reset()
	require.NoError(t, fixAlbumTitlesData(logCtx, &l, store, &out, strings.NewReader("FIX\n"), mbzc, true, false, string(sourceMusicBrainz), false, false, 0))

	album, err = store.GetAlbum(ctx, db.GetAlbumOpts{ID: wrong})
	require.NoError(t, err)
	assert.Equal(t, "Pablo Honey", album.Title)

	// the old spelling stays an alias, so a client that still sends it matches
	aliases, err := store.GetAllAlbumAliases(ctx, wrong)
	require.NoError(t, err)
	byName := map[string]models.Alias{}
	for _, a := range aliases {
		byName[a.Alias] = a
	}
	assert.False(t, byName["Creep"].Primary)
	assert.Equal(t, "Canonical", byName["Creep"].Source)
	assert.True(t, byName["Pablo Honey"].Primary)
	assert.Equal(t, "MusicBrainz", byName["Pablo Honey"].Source, "the name came from MusicBrainz")

	// the legitimate single was not touched
	singleAlbum, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: single})
	require.NoError(t, err)
	assert.Equal(t, "Solitary Man", singleAlbum.Title)
}

// An album whose corrected name already exists would turn into a duplicate; the
// report names the target and only -merge touches it.
func TestFixAlbumTitlesTargetExists(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	mbzID := uuid.MustParse("33333333-3333-3333-3333-333333333333")
	pseudo, artistID := seedPseudoAlbum(t, store, "Gamma Ray", "Rebellion", mbzID)
	real, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Power Plant", ArtistIDs: []int32{artistID}})
	require.NoError(t, err)
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Another", AlbumID: real.ID, ArtistIDs: []int32{artistID}})
	require.NoError(t, err)

	mbzc := &mbz.MbzMockCaller{Releases: map[uuid.UUID]*mbz.MusicBrainzRelease{
		mbzID: fakeRelease("Power Plant", "Gamma Ray"),
	}}

	// Without -merge there is nothing to do: the album is simply not renamed, and
	// the report says why.
	var out bytes.Buffer
	require.NoError(t, fixAlbumTitlesData(logCtx, &l, store, &out, nil, mbzc, false, false, string(sourceMusicBrainz), false, false, 0))
	assert.Contains(t, out.String(), "Merge (needs -merge) (1)")
	assert.Contains(t, out.String(), "into id 2")

	// without -merge the pseudo album keeps its name
	album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: pseudo})
	require.NoError(t, err)
	assert.Equal(t, "Rebellion", album.Title)

	// The merge itself is not exercised here: MergeAlbums reads the artists through
	// a second connection while its transaction is open, which the single-connection
	// in-memory store cannot do. TestFixAlbumTitlesMerges does that against the file
	// database.
}

// A release that names other artists means the MusicBrainz ID on the album is
// probably wrong: renaming on that would be a guess.
func TestFixAlbumTitlesArtistMismatch(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	mbzID := uuid.MustParse("44444444-4444-4444-4444-444444444444")
	albumID, _ := seedPseudoAlbum(t, store, "Dawnrider", "Assassin", mbzID)
	mbzc := &mbz.MbzMockCaller{Releases: map[uuid.UUID]*mbz.MusicBrainzRelease{
		mbzID: fakeRelease("Some Other Album", "Assassin"),
	}}

	var out bytes.Buffer
	require.NoError(t, fixAlbumTitlesData(logCtx, &l, store, &out, strings.NewReader("FIX\n"), mbzc, true, false, string(sourceMusicBrainz), true, true, 0))
	assert.Contains(t, out.String(), "another artist, not renamed")

	album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: albumID})
	require.NoError(t, err)
	assert.Equal(t, "Assassin", album.Title, "a suspicious release is not renamed")
}

// MusicBrainz failing must stop the run instead of asking 400 more times.
func TestFixAlbumTitlesStopsOnRepeatedErrors(t *testing.T) {
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	for range 15 {
		seedPseudoAlbum(t, store, "Artist", "Album", uuid.New())
	}

	var out bytes.Buffer
	counted := &countingErrorCaller{}
	require.NoError(t, fixAlbumTitlesData(logCtx, &l, store, &out, nil, counted, false, false, string(sourceMusicBrainz), true, false, 0))
	assert.LessOrEqual(t, counted.calls, albumTitleMaxErrors, "the run has to stop after repeated failures")
	assert.Contains(t, out.String(), "lookup failed")
}

// countingErrorCaller fails every lookup and counts them.
type countingErrorCaller struct {
	calls int
}

func (c *countingErrorCaller) GetRelease(ctx context.Context, id uuid.UUID) (*mbz.MusicBrainzRelease, error) {
	c.calls++
	return nil, assert.AnError
}

func (c *countingErrorCaller) GetReleaseGroup(ctx context.Context, id uuid.UUID) (*mbz.MusicBrainzReleaseGroup, error) {
	return nil, assert.AnError
}

func (c *countingErrorCaller) GetReleaseTitles(ctx context.Context, id uuid.UUID) ([]string, error) {
	return nil, assert.AnError
}

func (c *countingErrorCaller) GetTrack(ctx context.Context, id uuid.UUID) (*mbz.MusicBrainzTrack, error) {
	return nil, assert.AnError
}

func (c *countingErrorCaller) GetArtistPrimaryAliases(ctx context.Context, id uuid.UUID) ([]string, error) {
	return nil, assert.AnError
}

func (c *countingErrorCaller) Shutdown() {}

// What a source reports is classified here; the source itself is not part of it.
func TestClassifyFoundAlbum(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Radiohead"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Creep", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	other, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Pablo Honey", ArtistIDs: []int32{artist.ID}, MusicBrainzID: uuid.New()})
	require.NoError(t, err)
	_ = other

	item := db.AlbumNamedAfterTrack{ID: album.ID, Title: "Creep", ArtistID: artist.ID, Artist: "Radiohead"}

	assert.Equal(t, outcomeSame, classifyFoundAlbum(ctx, store, item, "Creep", true), "same name: a single")
	assert.Equal(t, outcomeNoAlbumTag, classifyFoundAlbum(ctx, store, item, "[Unknown Album]", true))
	assert.Equal(t, outcomeNoAlbumTag, classifyFoundAlbum(ctx, store, item, "", true))
	assert.Equal(t, outcomeSuspicious, classifyFoundAlbum(ctx, store, item, "Pablo Honey", false), "another artist: ID probably wrong")
	assert.Equal(t, outcomeTwin, classifyFoundAlbum(ctx, store, item, "Pablo Honey", true), "an album with that name exists")
	assert.Equal(t, outcomeRename, classifyFoundAlbum(ctx, store, item, "A New Name", true))
}

// What the run will not change is counted but not listed in the summary that leads to
// the FIX question; -show-all asks for the whole picture again. Without -fix-it the
// report is the whole point, so nothing is held back.
func TestFixAlbumTitlesShowsOnlyWhatChanges(t *testing.T) {
	t.Run("skipped rows", func(t *testing.T) {
		l := zerolog.Nop()
		logCtx := logger.NewContext(&l)

		store, err := sqlite.NewInMemory()
		require.NoError(t, err)

		mbzID := uuid.MustParse("66666666-6666-6666-6666-666666666666")
		seedPseudoAlbum(t, store, "Dawnrider", "Assassin", mbzID)
		// the release names another artist, so the ID on the album is a guess
		mbzc := &mbz.MbzMockCaller{Releases: map[uuid.UUID]*mbz.MusicBrainzRelease{
			mbzID: fakeRelease("Some Other Album", "Assassin"),
		}}

		var out bytes.Buffer
		require.NoError(t, fixAlbumTitlesData(logCtx, &l, store, &out, strings.NewReader("FIX\n"), mbzc, true, false, string(sourceMusicBrainz), true, false, 0))
		assert.Contains(t, out.String(), "Skipped (1)")
		assert.Contains(t, out.String(), "not listed, -show-all shows them")
		assert.NotContains(t, out.String(), "another artist, not renamed", "the summary is what changes")
		assert.Contains(t, out.String(), "1 suspicious", "the count still says what was looked at")

		out.Reset()
		require.NoError(t, fixAlbumTitlesData(logCtx, &l, store, &out, strings.NewReader("FIX\n"), mbzc, true, false, string(sourceMusicBrainz), true, true, 0))
		assert.Contains(t, out.String(), "another artist, not renamed")

		out.Reset()
		require.NoError(t, fixAlbumTitlesData(logCtx, &l, store, &out, nil, mbzc, false, false, string(sourceMusicBrainz), false, false, 0))
		assert.Contains(t, out.String(), "another artist, not renamed", "the report alone lists everything")
	})

	t.Run("rows with an existing target", func(t *testing.T) {
		ctx := context.Background()
		l := zerolog.Nop()
		logCtx := logger.NewContext(&l)

		store, err := sqlite.NewInMemory()
		require.NoError(t, err)

		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Gamma Ray"})
		require.NoError(t, err)
		mbzID := uuid.MustParse("77777777-7777-7777-7777-777777777777")
		pseudo, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Rebellion", ArtistIDs: []int32{artist.ID}, MusicBrainzID: mbzID})
		require.NoError(t, err)
		_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Rebellion", AlbumID: pseudo.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		real, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Power Plant", ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Another", AlbumID: real.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)

		mbzc := &mbz.MbzMockCaller{Releases: map[uuid.UUID]*mbz.MusicBrainzRelease{
			mbzID: fakeRelease("Power Plant", "Gamma Ray"),
		}}

		// without -merge the target rows are not touched, so the summary leaves them out
		var out bytes.Buffer
		require.NoError(t, fixAlbumTitlesData(logCtx, &l, store, &out, strings.NewReader("FIX\n"), mbzc, true, false, string(sourceMusicBrainz), true, false, 0))
		assert.Contains(t, out.String(), "Merge (needs -merge) (1)")
		assert.Contains(t, out.String(), "not listed, -show-all shows them")
		assert.NotContains(t, out.String(), "into id", "the target of a merge that does not happen is not printed")

		out.Reset()
		require.NoError(t, fixAlbumTitlesData(logCtx, &l, store, &out, strings.NewReader("FIX\n"), mbzc, true, false, string(sourceMusicBrainz), true, true, 0))
		assert.Contains(t, out.String(), fmt.Sprintf("into id %d", real.ID), "-show-all names the target")
	})
}

// -source is required and checked: an album name comes from one of two places, and a
// third one would be a guess.
func TestFixAlbumTitlesRejectsUnknownSource(t *testing.T) {
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	var out bytes.Buffer
	err = fixAlbumTitlesData(logCtx, &l, store, &out, nil, &mbz.MbzMockCaller{}, false, false, "mbid", false, false, 0)
	require.ErrorContains(t, err, `unknown source "mbid", use one of musicbrainz, subsonic`)
	assert.Empty(t, out.String(), "an unknown source does not reach the report")
}
