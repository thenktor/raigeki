package summary_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/summary"
)

// seedTestDB creates two artists ("Test Artist" and "Old Artist"), each with one
// album and one track. Only the first pair is listened to inside the timeframe
// that TestGenerateSummary uses, so everything belonging to "Old Artist" must
// stay out of the summary.
func seedTestDB(t *testing.T, store *sqlite.Sqlite, start time.Time) {
	t.Helper()

	stmts := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO users (id, username, password) VALUES (1, 'test', 0x123)`, nil},
		{`INSERT INTO artists (id, musicbrainz_id) VALUES (1, NULL)`, nil},
		{`INSERT INTO artist_aliases (artist_id, alias, source, is_primary)
			VALUES (1, 'Test Artist', 'Testing', 1)`, nil},
		{`INSERT INTO releases (id, musicbrainz_id) VALUES (1, NULL)`, nil},
		{`INSERT INTO release_aliases (release_id, alias, source, is_primary)
			VALUES (1, 'Test Album', 'Testing', 1)`, nil},
		{`INSERT INTO artist_releases (artist_id, release_id) VALUES (1, 1)`, nil},
		{`INSERT INTO tracks (id, release_id, duration) VALUES (1, 1, 180)`, nil},
		{`INSERT INTO track_aliases (track_id, alias, source, is_primary)
			VALUES (1, 'Test Track', 'Testing', 1)`, nil},
		{`INSERT INTO artist_tracks (artist_id, track_id) VALUES (1, 1)`, nil},
		{`INSERT INTO artists (id, musicbrainz_id) VALUES (2, NULL)`, nil},
		{`INSERT INTO artist_aliases (artist_id, alias, source, is_primary)
			VALUES (2, 'Old Artist', 'Testing', 1)`, nil},
		{`INSERT INTO releases (id, musicbrainz_id) VALUES (2, NULL)`, nil},
		{`INSERT INTO release_aliases (release_id, alias, source, is_primary)
			VALUES (2, 'Old Album', 'Testing', 1)`, nil},
		{`INSERT INTO artist_releases (artist_id, release_id) VALUES (2, 2)`, nil},
		{`INSERT INTO tracks (id, release_id, duration) VALUES (2, 2, 240)`, nil},
		{`INSERT INTO track_aliases (track_id, alias, source, is_primary)
			VALUES (2, 'Old Track', 'Testing', 1)`, nil},
		{`INSERT INTO artist_tracks (artist_id, track_id) VALUES (2, 2)`, nil},
	}

	// three listens of the first track inside the timeframe, one listen of the
	// second track two days before it
	listens := []struct {
		trackID    int
		listenedAt time.Time
	}{
		{1, start},
		{1, start.Add(time.Minute)},
		{1, start.Add(2 * time.Minute)},
		{2, start.Add(-48 * time.Hour)},
	}
	for _, l := range listens {
		stmts = append(stmts, struct {
			query string
			args  []any
		}{
			`INSERT INTO listens (track_id, listened_at, user_id) VALUES (?, ?, 1)`,
			[]any{l.trackID, l.listenedAt.Unix()},
		})
	}

	for _, s := range stmts {
		require.NoError(t, store.Exec(s.query, s.args...), s.query)
	}
}

func TestGenerateSummary(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, cfg.Load(func(env string) string {
		if env == cfg.DB_DIR_ENV {
			return dir
		}
		return ""
	}, "test"))

	ctx := context.Background()
	store, err := sqlite.New()
	require.NoError(t, err)
	defer store.Close(ctx)

	start := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	seedTestDB(t, store, start)

	timeframe := db.Timeframe{
		FromUnix: start.Unix(),
		ToUnix:   start.Add(24 * time.Hour).Unix(),
		Timezone: time.UTC,
	}

	got, err := summary.GenerateSummary(ctx, store, 1, timeframe, "Test Rewind")
	require.NoError(t, err)

	// totals only cover the three listens inside the timeframe
	assert.Equal(t, 3, got.Plays)
	assert.Equal(t, 9, got.MinutesListened) // 3 listens * 180s
	assert.Equal(t, 1, got.UniqueTracks)
	assert.Equal(t, 1, got.UniqueAlbums)
	assert.Equal(t, 1, got.UniqueArtists)
	assert.Equal(t, 1, got.NewTracks)
	assert.Equal(t, 1, got.NewAlbums)
	assert.Equal(t, 1, got.NewArtists)

	// the timeframe spans exactly one day
	assert.InDelta(t, 3.0, got.AvgPlaysPerDay, 0.001)
	assert.Equal(t, 9, got.AvgMinutesPerDay)

	require.Len(t, got.TopArtists, 1)
	assert.Equal(t, "Test Artist", got.TopArtists[0].Item.Name)
	assert.EqualValues(t, 3, got.TopArtists[0].Item.ListenCount)
	assert.EqualValues(t, 540, got.TopArtists[0].Item.TimeListened)

	require.Len(t, got.TopAlbums, 1)
	assert.Equal(t, "Test Album", got.TopAlbums[0].Item.Title)
	assert.EqualValues(t, 3, got.TopAlbums[0].Item.ListenCount)

	require.Len(t, got.TopTracks, 1)
	assert.Equal(t, "Test Track", got.TopTracks[0].Item.Title)
	assert.EqualValues(t, 3, got.TopTracks[0].Item.ListenCount)
	assert.EqualValues(t, 540, got.TopTracks[0].Item.TimeListened)
}
