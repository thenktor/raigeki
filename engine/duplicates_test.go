package engine

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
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

	// one kind per run: the flag is required, so the test asks three times. wantErr
	// is what the exit code reports; empty means the kind found nothing.
	var out bytes.Buffer
	report := func(kind, wantErr string) string {
		t.Helper()
		out.Reset()
		err := findDuplicatesData(logCtx, &l, store, &out, nil, kind, looseNone, "", false, false)
		if wantErr == "" {
			require.NoError(t, err)
		} else {
			require.ErrorContains(t, err, wantErr)
		}
		return out.String()
	}

	artists := report("artist", "1 group, see above")
	assert.Contains(t, artists, "Artists, spelling differs (1 group)")
	assert.Contains(t, artists, "StormWarrior")
	assert.Contains(t, artists, "Stormwarrior")
	assert.NotContains(t, artists, "Albums")
	assert.Contains(t, artists, "1 group in total.")
	assert.Contains(t, artists, "merge-artist -into-id", "the report says how to resolve a group")

	albums := report("album", "2 groups, see above")
	assert.Contains(t, albums, "Albums, same spelling (1 group)")
	assert.Contains(t, albums, "Albums, spelling differs (1 group)")
	assert.Contains(t, albums, "Collision Course")
	assert.NotContains(t, albums, "Artists")
	assert.Contains(t, albums, "2 groups in total.")

	// "Heresy" by Paradox and "Heresy" by Cover Band share title and album name
	// but not the artist, so they are no track group — and the two tracks of
	// Paradox differ in their title.
	tracks := report("track", "")
	assert.Contains(t, tracks, "No entries differ only in spelling.")
	assert.NotContains(t, tracks, "Heresy")
}

// -kind is required: a merge resolves one kind, so a report over three of them would
// ask for a single word over three different commands.
func TestFindDuplicatesNeedsAKind(t *testing.T) {
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	var out bytes.Buffer
	require.ErrorContains(t, findDuplicatesData(logCtx, &l, store, &out, nil, "", looseNone, "", false, false),
		`unknown kind "", use one of artist, album, track`)
	require.ErrorContains(t, findDuplicatesData(logCtx, &l, store, &out, nil, "release", looseNone, "", false, false),
		`unknown kind "release"`)
	assert.Empty(t, out.String(), "the run reported something before it refused the kind")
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
	require.NoError(t, findDuplicatesData(logCtx, &l, store, &out, nil, "artist", looseNone, "", false, false))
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
	require.ErrorContains(t, findDuplicatesData(logCtx, &l, store, &out, nil, "artist", looseNone, "", false, false), "1 group,")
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

// The loose levels decide how much of a spelling is ignored.
func TestFold(t *testing.T) {
	tests := []struct {
		a, b string
		want [3]bool // equal at level 0, 1, 2
	}{
		{"StormWarrior", "stormwarrior", [3]bool{true, true, true}},
		{" Testband ", "testband", [3]bool{true, true, true}},
		// a space inside is not punctuation: it still separates two words
		{"Test band", "Testband", [3]bool{false, false, false}},
		{"Oomph!", "Oomph", [3]bool{false, true, true}},
		{"Paul Di’Anno", "Paul Di'anno", [3]bool{false, true, true}},
		{"Dew‐Scented", "Dew-Scented", [3]bool{false, true, true}},
		{"Motörhead", "Motorhead", [3]bool{false, false, true}},
		{"Motörhead", "motörhead", [3]bool{true, true, true}},
		// ß is not a letter with a mark, so even level 2 keeps it apart
		{"Testbaß", "Testbass", [3]bool{false, false, false}},
	}

	for _, tc := range tests {
		for level := range 3 {
			got := fold(tc.a, level) == fold(tc.b, level)
			if got != tc.want[level] {
				t.Errorf("fold(%q, %d) == fold(%q, %d) is %v, want %v",
					tc.a, level, tc.b, level, got, tc.want[level])
			}
		}
	}
}

// A level that does not exist is refused instead of silently grouping nothing.
func TestFindDuplicatesUnknownLooseLevel(t *testing.T) {
	l := zerolog.Nop()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	var out bytes.Buffer
	err = findDuplicatesData(logger.NewContext(&l), &l, store, &out, nil, "artist", 3, "", false, false)
	require.ErrorContains(t, err, "unknown loose level 3")
}

// What a fix method decides, and when it refuses to decide.
func TestPlanGroupFix(t *testing.T) {
	members := []db.DuplicateItem{
		{ID: 1, Name: "StormWarrior", HasMbz: true, Listens: 418},
		{ID: 2, Name: "Stormwarrior", Listens: 16},
		{ID: 3, Name: "STORMWARRIOR", Listens: 2},
	}

	keep, drop, reason := planGroupFix(members, "mbid")
	assert.Equal(t, int32(1), keep, "the only member with an ID wins")
	assert.Equal(t, []int32{2, 3}, drop)
	assert.Empty(t, reason)

	keep, drop, _ = planGroupFix(members, "listens")
	assert.Equal(t, int32(1), keep, "the one with the most listens wins")
	assert.Equal(t, []int32{2, 3}, drop)

	// two members with an ID: the method cannot decide
	twoIDs := []db.DuplicateItem{
		{ID: 1, HasMbz: true, Listens: 10},
		{ID: 2, HasMbz: true, Listens: 5},
	}
	_, drop, reason = planGroupFix(twoIDs, "mbid")
	assert.Empty(t, drop)
	assert.Contains(t, reason, "2 members have a MusicBrainz ID")

	// nobody has one
	noIDs := []db.DuplicateItem{{ID: 1, Listens: 10}, {ID: 2, Listens: 5}}
	_, drop, reason = planGroupFix(noIDs, "mbid")
	assert.Empty(t, drop)
	assert.Contains(t, reason, "no member has a MusicBrainz ID")

	// the top listen count is shared
	tie := []db.DuplicateItem{{ID: 1, Listens: 10}, {ID: 2, Listens: 10}}
	_, drop, reason = planGroupFix(tie, "listens")
	assert.Empty(t, drop)
	assert.Contains(t, reason, "shared")
}

// The merge itself: with -fix mbid the duplicates are folded into the one that has
// the ID, and the group is gone afterwards.
func TestFindDuplicatesFixesByMbid(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	_, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "StormWarrior", MusicBrainzID: uuid.New()})
	require.NoError(t, err)
	drop, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Stormwarrior"})
	require.NoError(t, err)

	var out bytes.Buffer
	require.NoError(t, findDuplicatesData(logCtx, &l, store, &out, strings.NewReader("MERGE\n"), "artist", loosePunctuation, "mbid", false, false))
	assert.Contains(t, out.String(), "Merged 1 merge.")

	// the duplicate is gone, the group with it
	_, err = store.GetArtist(ctx, db.GetArtistOpts{ID: drop.ID})
	require.Error(t, err)
	var out2 bytes.Buffer
	require.NoError(t, findDuplicatesData(logCtx, &l, store, &out2, nil, "artist", loosePunctuation, "", false, false))
	assert.Contains(t, out2.String(), "No entries differ only in spelling.")
}

// The summary in front of the MERGE question lists the groups it will merge, not the
// ones the method cannot decide; -show-all brings the whole report back.
func TestFindDuplicatesShowsOnlyWhatItMerges(t *testing.T) {
	ctx := context.Background()
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)

	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	// two members carry a MusicBrainz ID, so -fix-by mbid refuses to pick one
	_, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Oomph!", MusicBrainzID: uuid.New()})
	require.NoError(t, err)
	_, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "OOMPH", MusicBrainzID: uuid.New()})
	require.NoError(t, err)

	var out bytes.Buffer
	err = findDuplicatesData(logCtx, &l, store, &out, nil, "artist", loosePunctuation, "mbid", true, false)
	require.ErrorContains(t, err, "none of them by mbid")
	assert.Contains(t, out.String(), "1 group is left alone and not listed; -show-all shows it.")
	assert.NotContains(t, out.String(), "Oomph", "a group without a decision is not part of the summary")

	var all bytes.Buffer
	err = findDuplicatesData(logCtx, &l, store, &all, nil, "artist", loosePunctuation, "mbid", true, true)
	require.ErrorContains(t, err, "none of them by mbid")
	assert.Contains(t, all.String(), "skipped: 2 members have a MusicBrainz ID")
	assert.Contains(t, all.String(), "Oomph!")
	assert.Contains(t, all.String(), "1 group in total.")
}

// A group the method can decide stays in the summary, and the group is still there
// with -show-all: there is one list, and it holds what the run changes.
func TestFindDuplicatesShowsMergedGroups(t *testing.T) {
	for _, showAll := range []bool{false, true} {
		t.Run(fmt.Sprintf("show-all=%v", showAll), func(t *testing.T) {
			ctx := context.Background()
			l := zerolog.Nop()
			logCtx := logger.NewContext(&l)

			store, err := sqlite.NewInMemory()
			require.NoError(t, err)

			_, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "StormWarrior", MusicBrainzID: uuid.New()})
			require.NoError(t, err)
			_, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Stormwarrior"})
			require.NoError(t, err)

			var out bytes.Buffer
			require.NoError(t, findDuplicatesData(logCtx, &l, store, &out, strings.NewReader("MERGE\n"), "artist", looseNone, "mbid", false, showAll))
			assert.Contains(t, out.String(), "merge [2] into 1 (mbid)")
			assert.NotContains(t, out.String(), "left alone")
			assert.Contains(t, out.String(), "Merged 1 merge.")
		})
	}
}

// Merging by listens decides by a number, not by the name, and -loose widens what
// counts as the same name: both get a warning in front of the question, and only for
// that method.
func TestFindDuplicatesWarnsAboutFixingByListens(t *testing.T) {
	seed := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		require.NoError(t, store.Exec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`))

		// two spellings of one band, the first with more listens and a MusicBrainz ID
		for i, opts := range []db.SaveArtistOpts{
			{Name: "Mercyless", MusicBrainzID: uuid.New()},
			{Name: "MercyLess"},
		} {
			artist, err := store.SaveArtist(ctx, opts)
			require.NoError(t, err)
			album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Coloured Funeral", ArtistIDs: []int32{artist.ID}})
			require.NoError(t, err)
			track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Coloured Funeral", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
			require.NoError(t, err)
			for n := range 2 - i {
				require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{
					TrackID: track.ID,
					Time:    time.Unix(int64(1700000000+i*100+n), 0),
					UserID:  1,
				}))
			}
		}
		return store
	}

	run := func(t *testing.T, fix string, loose int) string {
		t.Helper()
		l := zerolog.Nop()
		var out bytes.Buffer
		err := findDuplicatesData(logger.NewContext(&l), &l, seed(t), &out, strings.NewReader(""), "artist", loose, fix, false, false)
		require.ErrorIs(t, err, errNothingChanged, "an empty answer means no")
		return out.String()
	}

	listens := run(t, "listens", looseNone)
	assert.Contains(t, listens, "ATTENTION: Fixing by listens is dangerous!")
	assert.NotContains(t, listens, "WARNING:", "nothing was loosened")
	assert.Contains(t, listens, "Type MERGE to continue:")

	loose := run(t, "listens", loosePunctuation)
	assert.Contains(t, loose, "ATTENTION: Fixing by listens is dangerous!")
	assert.Contains(t, loose, "WARNING: Fixing by listens with -loose > 0 is very dangerous!")

	mbid := run(t, "mbid", loosePunctuation)
	assert.Contains(t, mbid, "Type MERGE to continue:")
	assert.NotContains(t, mbid, "ATTENTION:", "the warning belongs to the listens method")
}
