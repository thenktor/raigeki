package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// topFixture is a small library that exercises every variant of the paginated
// top queries: two artists, one track linked to both, one track without any
// artist link and without a duration, listens inside and outside the last week,
// and a tie in the listen counts for RANK.
//
//	t1 "T1" on rel1, artists alpha+beta, duration 200: 3 listens (2 this week, 1 old)
//	t2 "T2" on rel1, artist alpha,     duration 100: 3 listens (all old)
//	t3 "T3" on rel2, no artists,        no duration: 1 listen (this week)
type topFixture struct {
	store                        *Sqlite
	alpha, beta                  *models.Artist
	rel1, rel2                   *models.Album
	t1, t2, t3                   *models.Track
	now, thisWeek, threeWeeksAgo time.Time
}

func newTopFixture(t *testing.T) *topFixture {
	t.Helper()
	ctx := context.Background()
	store, err := NewInMemory()
	require.NoError(t, err)
	require.NoError(t, store.Exec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`))

	f := &topFixture{
		store:         store,
		now:           time.Now(),
		thisWeek:      time.Now().Add(-24 * time.Hour),
		threeWeeksAgo: time.Now().Add(-21 * 24 * time.Hour),
	}
	f.alpha, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Alpha"})
	require.NoError(t, err)
	f.beta, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Beta"})
	require.NoError(t, err)
	f.rel1, err = store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Release One", ArtistIDs: []int32{f.alpha.ID}})
	require.NoError(t, err)
	// rel2 belongs to a third artist with no listens; its track t3 has no artist link
	gamma, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Gamma"})
	require.NoError(t, err)
	f.rel2, err = store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Release Two", ArtistIDs: []int32{gamma.ID}})
	require.NoError(t, err)

	f.t1, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "T1", AlbumID: f.rel1.ID, ArtistIDs: []int32{f.alpha.ID, f.beta.ID}, Duration: 200, DurationSource: models.DurationSubsonic})
	require.NoError(t, err)
	f.t2, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "T2", AlbumID: f.rel1.ID, ArtistIDs: []int32{f.alpha.ID}, Duration: 100, DurationSource: models.DurationSubsonic})
	require.NoError(t, err)
	// t3 has no artist link: SaveTrack requires artists, so insert it directly,
	// with the primary alias the tracks_with_title view joins on
	require.NoError(t, store.Exec(`INSERT INTO tracks (release_id) VALUES (?)`, f.rel2.ID))
	var t3ID int32
	require.NoError(t, store.QueryRow(`SELECT id FROM tracks WHERE release_id = ? ORDER BY id DESC LIMIT 1`, f.rel2.ID).Scan(&t3ID))
	require.NoError(t, store.Exec(`INSERT INTO track_aliases (track_id, alias, source, is_primary) VALUES (?, 'T3', 'Testing', 1)`, t3ID))
	f.t3 = &models.Track{ID: t3ID, AlbumID: f.rel2.ID, Title: "T3"}

	listen := func(track *models.Track, at time.Time) {
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{TrackID: track.ID, Time: at, UserID: 1}))
	}
	listen(f.t1, f.thisWeek.Add(-time.Hour))
	listen(f.t1, f.thisWeek.Add(-2*time.Hour))
	listen(f.t1, f.threeWeeksAgo)
	listen(f.t2, f.threeWeeksAgo.Add(-time.Hour))
	listen(f.t2, f.threeWeeksAgo.Add(-2*time.Hour))
	listen(f.t2, f.threeWeeksAgo.Add(-3*time.Hour))
	listen(f.t3, f.thisWeek.Add(-3*time.Hour))
	return f
}

func (f *topFixture) weekTF() db.Timeframe {
	return db.Timeframe{Period: db.PeriodWeek, Timezone: time.UTC}
}

func (f *topFixture) allTimeTF() db.Timeframe {
	return db.Timeframe{Period: db.PeriodAllTime, Timezone: time.UTC}
}

// wholeSpan forces the period path (From/To set) over the same data the all
// time path sees, so both paths can be compared on identical input.
func (f *topFixture) wholeSpanTF() db.Timeframe {
	return db.Timeframe{From: time.Unix(1, 0), To: f.now.Add(24 * time.Hour), Timezone: time.UTC}
}

type topRow struct {
	id    int32
	count int64
	time  int64
	rank  int64
}

func artistRows(t *testing.T, res *db.PaginatedResponse[db.RankedItem[*models.Artist]]) ([]topRow, int64) {
	t.Helper()
	rows := make([]topRow, 0, len(res.Items))
	for _, it := range res.Items {
		rows = append(rows, topRow{it.Item.ID, it.Item.ListenCount, it.Item.TimeListened, it.Rank})
	}
	return rows, res.TotalCount
}

func albumRows(t *testing.T, res *db.PaginatedResponse[db.RankedItem[*models.Album]]) ([]topRow, int64) {
	t.Helper()
	rows := make([]topRow, 0, len(res.Items))
	for _, it := range res.Items {
		rows = append(rows, topRow{it.Item.ID, it.Item.ListenCount, it.Item.TimeListened, it.Rank})
	}
	return rows, res.TotalCount
}

func trackRows(t *testing.T, res *db.PaginatedResponse[db.RankedItem[*models.Track]]) ([]topRow, int64) {
	t.Helper()
	rows := make([]topRow, 0, len(res.Items))
	for _, it := range res.Items {
		rows = append(rows, topRow{it.Item.ID, it.Item.ListenCount, it.Item.TimeListened, it.Rank})
	}
	return rows, res.TotalCount
}

// The all time path answers from the per-track listen counter, the period path
// from the listens table. Both must agree on the same data.
func TestTopArtistsPaginatedAllTimeMatchesPeriodPath(t *testing.T) {
	f := newTopFixture(t)
	ctx := context.Background()

	res, err := f.store.GetTopArtistsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.allTimeTF()})
	require.NoError(t, err)
	rowsAll, totalAll := artistRows(t, res)
	// alpha: t1+t2 = 6 listens, 3*200 + 3*100 = 900s; beta: t1 = 3 listens, 600s
	assert.Equal(t, []topRow{
		{f.alpha.ID, 6, 900, 1},
		{f.beta.ID, 3, 600, 2},
	}, rowsAll)
	assert.EqualValues(t, 2, totalAll)

	res, err = f.store.GetTopArtistsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.weekTF()})
	require.NoError(t, err)
	rows, total := artistRows(t, res)
	// week: only t1's two listens count, and t1 is linked to both artists — a tie
	assert.Equal(t, []topRow{
		{f.alpha.ID, 2, 400, 1},
		{f.beta.ID, 2, 400, 1},
	}, rows)
	assert.EqualValues(t, 2, total)

	res, err = f.store.GetTopArtistsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.wholeSpanTF()})
	require.NoError(t, err)
	rowsSpan, totalSpan := artistRows(t, res)
	assert.Equal(t, rowsAll, rowsSpan, "period path over the whole span must equal the counter path at all time")
	assert.Equal(t, totalAll, totalSpan)
}

func TestTopAlbumsPaginatedAllTimeMatchesPeriodPath(t *testing.T) {
	f := newTopFixture(t)
	ctx := context.Background()

	res, err := f.store.GetTopAlbumsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.allTimeTF()})
	require.NoError(t, err)
	rows, total := albumRows(t, res)
	// rel1: 6 listens, 900s; rel2: 1 listen, no duration -> 0s
	assert.Equal(t, []topRow{
		{f.rel1.ID, 6, 900, 1},
		{f.rel2.ID, 1, 0, 2},
	}, rows)
	assert.EqualValues(t, 2, total)

	res, err = f.store.GetTopAlbumsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.weekTF()})
	require.NoError(t, err)
	rows, total = albumRows(t, res)
	assert.Equal(t, []topRow{
		{f.rel1.ID, 2, 400, 1},
		{f.rel2.ID, 1, 0, 2},
	}, rows)

	// per artist: only rel1 is linked to alpha
	res, err = f.store.GetTopAlbumsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.allTimeTF(), ArtistID: int(f.alpha.ID)})
	require.NoError(t, err)
	rowsA, totalA := albumRows(t, res)
	assert.Equal(t, []topRow{{f.rel1.ID, 6, 900, 1}}, rowsA)
	assert.EqualValues(t, 1, totalA)

	// same variant at week: t1's two listens, args in the reordered form
	res, err = f.store.GetTopAlbumsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.weekTF(), ArtistID: int(f.alpha.ID)})
	require.NoError(t, err)
	rowsAW, totalAW := albumRows(t, res)
	assert.Equal(t, []topRow{{f.rel1.ID, 2, 400, 1}}, rowsAW)
	assert.EqualValues(t, 1, totalAW)

	res, err = f.store.GetTopAlbumsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.wholeSpanTF()})
	require.NoError(t, err)
	rowsSpan, totalSpan := albumRows(t, res)
	resAll, err := f.store.GetTopAlbumsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.allTimeTF()})
	require.NoError(t, err)
	rowsAll, _ := albumRows(t, resAll)
	assert.Equal(t, rowsAll, rowsSpan, "period path over the whole span must equal the counter path at all time")
	assert.Equal(t, totalSpan, resAll.TotalCount)
}

func TestTopTracksPaginatedAllTimeMatchesPeriodPath(t *testing.T) {
	f := newTopFixture(t)
	ctx := context.Background()

	res, err := f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.allTimeTF()})
	require.NoError(t, err)
	rows, total := trackRows(t, res)
	// t1 and t2 tie at 3 listens (rank 1), t3 has 1 (rank 3); order falls back to id
	assert.Equal(t, []topRow{
		{f.t1.ID, 3, 600, 1},
		{f.t2.ID, 3, 300, 1},
		{f.t3.ID, 1, 0, 3},
	}, rows)
	assert.EqualValues(t, 3, total)

	// pagination: limit 2 -> page 1 has the tie, page 2 the rest; total stays
	res, err = f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 2, Timeframe: f.allTimeTF()})
	require.NoError(t, err)
	rowsP1, totalP1 := trackRows(t, res)
	assert.Equal(t, []topRow{{f.t1.ID, 3, 600, 1}, {f.t2.ID, 3, 300, 1}}, rowsP1)
	assert.EqualValues(t, 3, totalP1)
	res, err = f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 2, Limit: 2, Timeframe: f.allTimeTF()})
	require.NoError(t, err)
	rowsP2, totalP2 := trackRows(t, res)
	assert.Equal(t, []topRow{{f.t3.ID, 1, 0, 3}}, rowsP2)
	assert.EqualValues(t, 3, totalP2)

	res, err = f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.weekTF()})
	require.NoError(t, err)
	rows, total = trackRows(t, res)
	// week: t1 has 2 listens, t3 has 1; t2 has none in range and must not appear
	assert.Equal(t, []topRow{
		{f.t1.ID, 2, 400, 1},
		{f.t3.ID, 1, 0, 2},
	}, rows)
	assert.EqualValues(t, 2, total)

	// per album: only rel1's tracks
	res, err = f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.allTimeTF(), AlbumID: int(f.rel1.ID)})
	require.NoError(t, err)
	rowsA, totalA := trackRows(t, res)
	assert.Equal(t, []topRow{{f.t1.ID, 3, 600, 1}, {f.t2.ID, 3, 300, 1}}, rowsA)
	assert.EqualValues(t, 2, totalA)

	// same variant at week: only t1 has listens in range
	res, err = f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.weekTF(), AlbumID: int(f.rel1.ID)})
	require.NoError(t, err)
	rowsAW, totalAW := trackRows(t, res)
	assert.Equal(t, []topRow{{f.t1.ID, 2, 400, 1}}, rowsAW)
	assert.EqualValues(t, 1, totalAW)

	// per artist: beta is only linked to t1; t3 has no artist link at all
	res, err = f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.allTimeTF(), ArtistID: int(f.beta.ID)})
	require.NoError(t, err)
	rowsB, totalB := trackRows(t, res)
	assert.Equal(t, []topRow{{f.t1.ID, 3, 600, 1}}, rowsB)
	assert.EqualValues(t, 1, totalB)

	// same variant at week
	res, err = f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.weekTF(), ArtistID: int(f.beta.ID)})
	require.NoError(t, err)
	rowsBW, totalBW := trackRows(t, res)
	assert.Equal(t, []topRow{{f.t1.ID, 2, 400, 1}}, rowsBW)
	assert.EqualValues(t, 1, totalBW)

	// the period path over the whole span must equal the counter path
	res, err = f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.wholeSpanTF()})
	require.NoError(t, err)
	rowsSpan, totalSpan := trackRows(t, res)
	resAll, err := f.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: f.allTimeTF()})
	require.NoError(t, err)
	rowsAll, _ := trackRows(t, resAll)
	assert.Equal(t, rowsAll, rowsSpan, "period path over the whole span must equal the counter path at all time")
	assert.Equal(t, resAll.TotalCount, totalSpan)
}
