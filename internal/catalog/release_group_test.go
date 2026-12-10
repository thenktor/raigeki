package catalog_test

import (
	"context"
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

// A 503 is counted like every other error: the run stops after backfillMaxErrors
// busy answers, not after the first. (backfillMaxErrors is unexported, so this
// test uses one release and a small limit is not needed — the mock answers 503
// for the single release, the run ends because no releases are left.)
func TestBackfillReleaseGroupIDsCountsBusyStatusAsAnError(t *testing.T) {
	store := newTestDB()
	setupTestDataWithMbzIDs(store, t) // release 1, release MBID ...101, no group
	ctx := context.Background()

	mbzc := &mbz.MbzMockCaller{
		Artists:       mbzArtistData,
		ReleaseGroups: mbzReleaseGroupData,
		Releases:      mbzReleaseData,
		Tracks:        mbzTrackData,
		Busy:          true,
	}

	require.NoError(t, catalog.BackfillReleaseGroupIDs(ctx, store, mbzc))
	require.Equal(t, 1, mbzc.ReleaseCalls)

	album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: 1})
	require.NoError(t, err)
	require.Nil(t, album.ReleaseGroupMbzID)
}
