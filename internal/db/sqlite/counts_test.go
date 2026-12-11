package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
)

// countsFixture is a library where "new in the period" and "listened in the
// period" differ: the old track is played both a month ago and yesterday, the
// new one only yesterday.
//
//	oldArtist / oldAlbum / oldTrack: 1 listen 30 days ago, 1 listen 1 day ago
//	newArtist / newAlbum / newTrack: 1 listen 1 day ago
type countsFixture struct {
	store *Sqlite
}

func newCountsFixture(t *testing.T) *countsFixture {
	t.Helper()
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)
	require.NoError(t, store.Exec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`))

	add := func(artistName, albumTitle, trackTitle string, listens ...time.Time) {
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: artistName})
		require.NoError(t, err)
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: albumTitle, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: trackTitle, AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		for _, at := range listens {
			require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{TrackID: track.ID, Time: at, UserID: 1}))
		}
	}

	now := time.Now()
	add("Old Artist", "Old Album", "Old Track", now.Add(-30*24*time.Hour), now.Add(-24*time.Hour))
	add("New Artist", "New Album", "New Track", now.Add(-24*time.Hour))
	return &countsFixture{store: store}
}

// lastWeek is the period the period tests use: it holds yesterday's listens but
// not the one a month ago.
func (f *countsFixture) lastWeek() db.Timeframe {
	now := time.Now()
	return db.Timeframe{FromUnix: now.Add(-7 * 24 * time.Hour).Unix(), ToUnix: now.Unix(), Timezone: time.UTC}
}

// TestCountNewMatchesUniqueForAllTime pins the all-time shortcut: the whole
// history is a range that starts before every listen, so nothing can be "not
// new" and CountNew* has to agree with Count* while answering from the counters.
func TestCountNewMatchesUniqueForAllTime(t *testing.T) {
	f := newCountsFixture(t)
	ctx := context.Background()

	timeframes := map[string]db.Timeframe{
		"period all_time": {Period: db.PeriodAllTime, Timezone: time.UTC},
		"empty timeframe": {},
	}
	for name, tf := range timeframes {
		t.Run(name, func(t *testing.T) {
			uniqueTracks, err := f.store.CountTracks(ctx, tf)
			require.NoError(t, err)
			uniqueAlbums, err := f.store.CountAlbums(ctx, tf)
			require.NoError(t, err)
			uniqueArtists, err := f.store.CountArtists(ctx, tf)
			require.NoError(t, err)

			newTracks, err := f.store.CountNewTracks(ctx, tf)
			require.NoError(t, err)
			newAlbums, err := f.store.CountNewAlbums(ctx, tf)
			require.NoError(t, err)
			newArtists, err := f.store.CountNewArtists(ctx, tf)
			require.NoError(t, err)

			// the fixture is only meaningful if the shortcut has work to do
			assert.EqualValues(t, 2, uniqueTracks)
			assert.EqualValues(t, 2, uniqueAlbums)
			assert.EqualValues(t, 2, uniqueArtists)

			assert.Equal(t, uniqueTracks, newTracks)
			assert.Equal(t, uniqueAlbums, newAlbums)
			assert.Equal(t, uniqueArtists, newArtists)
		})
	}
}

// TestCountNewCountsOnlyItemsFirstHeardInThePeriod keeps the period path honest:
// the old artist was played yesterday too, so it is listed but not new.
func TestCountNewCountsOnlyItemsFirstHeardInThePeriod(t *testing.T) {
	f := newCountsFixture(t)
	ctx := context.Background()
	tf := f.lastWeek()

	uniqueTracks, err := f.store.CountTracks(ctx, tf)
	require.NoError(t, err)
	uniqueAlbums, err := f.store.CountAlbums(ctx, tf)
	require.NoError(t, err)
	uniqueArtists, err := f.store.CountArtists(ctx, tf)
	require.NoError(t, err)

	newTracks, err := f.store.CountNewTracks(ctx, tf)
	require.NoError(t, err)
	newAlbums, err := f.store.CountNewAlbums(ctx, tf)
	require.NoError(t, err)
	newArtists, err := f.store.CountNewArtists(ctx, tf)
	require.NoError(t, err)

	assert.EqualValues(t, 2, uniqueTracks)
	assert.EqualValues(t, 2, uniqueAlbums)
	assert.EqualValues(t, 2, uniqueArtists)

	assert.EqualValues(t, 1, newTracks)
	assert.EqualValues(t, 1, newAlbums)
	assert.EqualValues(t, 1, newArtists)
}
