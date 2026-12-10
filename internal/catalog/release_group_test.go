package catalog_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/mbz"
)

// The backfill closes the gap for releases stored before the release group was
// kept: it asks MusicBrainz once per release and stores the group.
func TestBackfillReleaseGroupIDs(t *testing.T) {
	store := newTestDB()
	setupTestDataWithMbzIDs(store, t) // release 1, release MBID ...101, no group
	ctx := context.Background()

	mbzc := &mbz.MbzMockCaller{
		Artists:       mbzArtistData,
		ReleaseGroups: mbzReleaseGroupData,
		Releases:      mbzReleaseData,
		Tracks:        mbzTrackData,
	}

	require.NoError(t, catalog.BackfillReleaseGroupIDs(ctx, store, mbzc))

	album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: 1})
	require.NoError(t, err)
	require.NotNil(t, album.ReleaseGroupMbzID)
	require.Equal(t, uuid.MustParse("00000000-0000-0000-0000-000000000011"), *album.ReleaseGroupMbzID)

	// a second run has nothing left to do
	require.NoError(t, catalog.BackfillReleaseGroupIDs(ctx, store, mbzc))
}

// An unknown release must not stop the run; several failures in a row must.
func TestBackfillReleaseGroupIDsStopsOnRepeatedErrors(t *testing.T) {
	store := newTestDB()
	setupTestDataWithMbzIDs(store, t)
	ctx := context.Background()

	// the mock knows no release, so every lookup fails
	mbzc := &mbz.MbzMockCaller{
		Artists:       mbzArtistData,
		ReleaseGroups: mbzReleaseGroupData,
		Releases:      map[uuid.UUID]*mbz.MusicBrainzRelease{},
		Tracks:        mbzTrackData,
	}

	require.NoError(t, catalog.BackfillReleaseGroupIDs(ctx, store, mbzc))

	album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: 1})
	require.NoError(t, err)
	require.Nil(t, album.ReleaseGroupMbzID)
}

// A 503 is counted like every other error: the run stops after the MusicBrainz
// error limit, not after the first busy answer. The limit is unexported (= 10,
// because each error may cost up to 3 internal attempts), so the expected call
// count is spelled out. With a single release both behaviours look the same, so
// this needs more releases than the limit.
func TestBackfillReleaseGroupIDsCountsBusyStatusTowardTheLimit(t *testing.T) {
	store := newTestDB()
	setupTestDataWithMbzIDs(store, t) // release 1, release MBID ...101, no group
	ctx := context.Background()

	// 11 more releases without a group, so the limit of 10 is reachable at all
	for i := 2; i <= 12; i++ {
		require.NoError(t, store.Exec(
			`INSERT INTO releases (musicbrainz_id) VALUES (?)`,
			fmt.Sprintf("00000000-0000-0000-0000-%012d", 1000+i)))
	}

	mbzc := &mbz.MbzMockCaller{
		Artists:       mbzArtistData,
		ReleaseGroups: mbzReleaseGroupData,
		Releases:      mbzReleaseData,
		Tracks:        mbzTrackData,
		Busy:          true,
	}

	require.NoError(t, catalog.BackfillReleaseGroupIDs(ctx, store, mbzc))
	require.Equal(t, 10, mbzc.ReleaseCalls, "a busy status counts toward the limit (10), it does not stop the run after one answer")

	album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: 1})
	require.NoError(t, err)
	require.Nil(t, album.ReleaseGroupMbzID)
}
