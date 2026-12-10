package catalog_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/mbz"
)

func TestBackfillDuration(t *testing.T) {
	store := newTestDB()

	setupTestDataWithMbzIDs(store, t)

	ctx := context.Background()
	mbzc := &mbz.MbzMockCaller{
		Artists:  mbzArtistData,
		Releases: mbzReleaseData,
		Tracks:   mbzTrackData,
	}

	var err error

	err = catalog.BackfillTrackDurations(context.Background(), store, &mbz.MbzErrorCaller{})
	assert.NoError(t, err)

	err = catalog.BackfillTrackDurations(ctx, store, mbzc)
	assert.NoError(t, err)

	count, err := store.Count(`
		SELECT COUNT(*) FROM tracks_with_title WHERE title = $1 AND duration > 0
		`, "Tokyo Calling")
	require.NoError(t, err)
	assert.Equal(t, 1, count, "track was not updated with duration")
}

// MusicBrainz answering 503 for every request used to make the backfill walk the
// whole library, three requests and two retries per track. It has to stop.
func TestBackfillTrackDurationsStopsOnRepeatedErrors(t *testing.T) {
	store := newTestDB()
	setupTestDataWithMbzIDs(store, t) // track 1 without duration

	const trackCount = 12 // more than the MusicBrainz limit of 10, so the give-up is reached
	for i := 2; i <= trackCount; i++ {
		require.NoError(t, store.Exec(
			`INSERT INTO tracks (release_id, musicbrainz_id) VALUES (1, ?)`,
			fmt.Sprintf("00000000-0000-0000-0000-%012d", 1000+i)))
		require.NoError(t, store.Exec(
			`INSERT INTO track_aliases (track_id, alias, source, is_primary) VALUES (?, ?, 'Testing', true)`,
			i, fmt.Sprintf("Track %d", i)))
		require.NoError(t, store.Exec(
			`INSERT INTO artist_tracks (artist_id, track_id) VALUES (1, ?)`, i))
	}

	// the mock knows no tracks, so every lookup fails
	mbzc := &mbz.MbzMockCaller{
		Artists:       mbzArtistData,
		ReleaseGroups: mbzReleaseGroupData,
		Releases:      mbzReleaseData,
		Tracks:        map[uuid.UUID]*mbz.MusicBrainzTrack{},
	}

	require.NoError(t, catalog.BackfillTrackDurations(context.Background(), store, mbzc))
	require.Equal(t, 10, mbzc.TrackCalls, "the backfill should give up after 10 MusicBrainz failures (each may cost 3 internal attempts)")

	count, err := store.Count(`SELECT COUNT(*) FROM tracks WHERE duration > 0`)
	require.NoError(t, err)
	require.Zero(t, count)
}
