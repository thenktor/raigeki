package catalog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/models"
)

// durationStoreStub is the two store calls the backfill makes: the tracks without a
// duration, paged by ID, and the write. It keeps the store out of this test, which is
// about the log and the decisions, not about SQL.
type durationStoreStub struct {
	db.DB // one interface, so no method of the three stores is ambiguous here

	tracks    []*models.Track
	written   map[int32]int32
	artistErr error
	albumErr  error
}

func newDurationStoreStub(n int) *durationStoreStub {
	s := &durationStoreStub{written: map[int32]int32{}}
	for i := range n {
		recording := uuid.MustParse(fmt.Sprintf("00000000-0000-0000-0000-%012d", i+1))
		s.tracks = append(s.tracks, &models.Track{
			ID:      int32(i + 1),
			Title:   fmt.Sprintf("Track %d", i),
			MbzID:   &recording,
			AlbumID: int32(i + 1),
		})
	}
	return s
}

func (s *durationStoreStub) GetTracksWithNoDuration(ctx context.Context, from int32) ([]*models.Track, error) {
	var out []*models.Track
	for _, track := range s.tracks {
		if track.ID > from {
			out = append(out, track)
		}
	}
	return out, nil
}

func (s *durationStoreStub) UpdateTrack(ctx context.Context, opts db.UpdateTrackOpts) error {
	s.written[opts.ID] = opts.Duration
	return nil
}

func (s *durationStoreStub) CountTracksWithoutDuration(ctx context.Context) (int64, error) {
	return int64(len(s.tracks) - len(s.written)), nil
}

func (s *durationStoreStub) GetArtistsForTrack(ctx context.Context, id int32) ([]*models.Artist, error) {
	if s.artistErr != nil {
		return nil, s.artistErr
	}
	return []*models.Artist{{Name: "Gamma Ray", IsPrimary: true}}, nil
}

func (s *durationStoreStub) GetAlbum(ctx context.Context, opts db.GetAlbumOpts) (*models.Album, error) {
	if s.albumErr != nil {
		return nil, s.albumErr
	}
	return &models.Album{Title: "Somewhere Out In Space"}, nil
}

// A music server that does not answer used to be logged at debug, track by track, and
// the run went on asking it about every track of a library that had thousands. It is
// an error now, like a failing MusicBrainz call, and a run of them stops that lookup
// so MusicBrainz can fill what it knows.
func TestBackfillTrackDurationsSurvivesTheMusicServer(t *testing.T) {
	const tracks = backfillMaxErrors + 2
	store := newDurationStoreStub(tracks)
	known := map[uuid.UUID]*mbz.MusicBrainzTrack{}
	for _, track := range store.tracks {
		known[*track.MbzID] = &mbz.MusicBrainzTrack{LengthMs: 200000}
	}

	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })
	asked := 0
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		asked++
		return 0, false, errors.New("connection refused")
	}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, &mbz.MbzMockCaller{Tracks: known}))

	out := logs.String()
	assert.Equal(t, backfillMaxErrors, asked, "the server was asked until the limit was reached")
	assert.Equal(t, backfillMaxErrors, strings.Count(out, "failed to ask the music server"),
		"the failures are not logged per request")
	assert.Equal(t, 1, strings.Count(out, "the music server keeps failing"),
		"the run does not say that it stopped asking the server")
	assert.Contains(t, out, "MusicBrainz answers the rest")

	// what MusicBrainz knows is still filled, and the closing line adds it up
	assert.Equal(t, tracks, strings.Count(out, "duration filled"))
	assert.Contains(t, out, fmt.Sprintf(
		"Backfill complete: %d checked, 0 filled from the music server, %d from MusicBrainz", tracks, tracks))
	assert.Contains(t, out, "0 tracks still have no duration")
	assert.Len(t, store.written, tracks)
	assert.EqualValues(t, 200000/1000, store.written[1])
}

// noMusicServer is a configured server that knows no track: the run has to fall
// through to MusicBrainz for every candidate.
func noMusicServer(t *testing.T) {
	t.Helper()
	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		return 0, false, nil
	}
}

// The closing line counts what the run leaves, so a pass that fills nothing says so
// instead of looking like one that is still going.
func TestBackfillTrackDurationsSummarisesWhatItLeft(t *testing.T) {
	const tracks = 3
	store := newDurationStoreStub(tracks)
	noMusicServer(t)
	// the mock knows no tracks, so every MusicBrainz lookup fails
	mbzc := &mbz.MbzMockCaller{Tracks: map[uuid.UUID]*mbz.MusicBrainzTrack{}}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	assert.Contains(t, logs.String(), fmt.Sprintf(
		"Backfill complete: %d checked, 0 filled from the music server, 0 from MusicBrainz", tracks))
	assert.Contains(t, logs.String(), fmt.Sprintf("%d tracks still have no duration", tracks))
	assert.Empty(t, store.written)
}

// MusicBrainz failing does not end the run: the music server is still asked, because
// it answers more tracks than MusicBrainz ever will. MusicBrainz is dropped after ten
// failures in a row and the pass finishes.
func TestBackfillTrackDurationsDropsMusicBrainzAndKeepsTheMusicServer(t *testing.T) {
	const tracks = backfillMaxErrors + 2
	store := newDurationStoreStub(tracks)
	mbzc := &mbz.MbzMockCaller{Tracks: map[uuid.UUID]*mbz.MusicBrainzTrack{}}

	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })
	asked := 0
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		asked++
		return 0, false, nil
	}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	assert.Equal(t, backfillMaxErrors, mbzc.TrackCalls, "MusicBrainz was asked again after the failures reached the limit")
	assert.Equal(t, tracks, asked, "the music server was dropped along with MusicBrainz")
	assert.Contains(t, logs.String(), "MusicBrainz keeps failing, not asking it again")
	assert.Contains(t, logs.String(), fmt.Sprintf(
		"Backfill complete: %d checked, 0 filled from the music server, 0 from MusicBrainz", tracks))
	assert.Contains(t, logs.String(), fmt.Sprintf("%d tracks still have no duration", tracks))
	assert.Empty(t, store.written)
}

// When neither source answers any more, the rest of the walk is rows nothing can fill:
// the run says so and stops instead of walking the library.
func TestBackfillTrackDurationsStopsWhenBothSourcesFail(t *testing.T) {
	const tracks = backfillMaxErrors + 2
	store := newDurationStoreStub(tracks)
	mbzc := &mbz.MbzMockCaller{Tracks: map[uuid.UUID]*mbz.MusicBrainzTrack{}}

	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		return 0, false, errors.New("connection refused")
	}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	assert.Equal(t, backfillMaxErrors, mbzc.TrackCalls)
	assert.Contains(t, logs.String(), "no source is left that could answer, stopping")
	assert.Contains(t, logs.String(), fmt.Sprintf(
		"stopped, no source left: %d checked, 0 filled from the music server, 0 from MusicBrainz", backfillMaxErrors))
	// the count is the library, not the run: ten were checked, all twelve are left
	assert.Contains(t, logs.String(), fmt.Sprintf("%d tracks still have no duration", tracks))
	assert.Empty(t, store.written)
}

// A library whose tracks all have a duration is one line, not a run that counts up
// from zero.
func TestBackfillTrackDurationsWithoutCandidates(t *testing.T) {
	store := newDurationStoreStub(0)

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, &mbz.MbzMockCaller{}))

	assert.Contains(t, logs.String(), "No tracks need updating. Skipping backfill...")
	assert.NotContains(t, logs.String(), "Backfill complete: ")
}

// The summary names a track as filled from the music server when the server answered,
// and does not ask MusicBrainz about it.
func TestBackfillTrackDurationsFillsFromTheMusicServer(t *testing.T) {
	const tracks = 2
	store := newDurationStoreStub(tracks)
	mbzc := &mbz.MbzMockCaller{Tracks: map[uuid.UUID]*mbz.MusicBrainzTrack{}}

	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		return 187, true, nil
	}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	assert.Contains(t, logs.String(), fmt.Sprintf(
		"Backfill complete: %d checked, %d filled from the music server, 0 from MusicBrainz", tracks, tracks))
	assert.Contains(t, logs.String(), "0 tracks still have no duration")
	assert.Zero(t, mbzc.TrackCalls, "a track the music server knew was asked about twice")
	assert.EqualValues(t, 187, store.written[1])
}

// A hit without a length must not be counted as filled: duration 0 is "unknown" in
// the schema, the write would be skipped, and the summary would still say the server
// filled the track. It is no hit — MusicBrainz is asked instead.
func TestBackfillTrackDurationsTreatsAZeroLengthHitAsNoHit(t *testing.T) {
	const tracks = 3
	store := newDurationStoreStub(tracks)
	known := map[uuid.UUID]*mbz.MusicBrainzTrack{}
	for _, track := range store.tracks {
		known[*track.MbzID] = &mbz.MusicBrainzTrack{LengthMs: 200000}
	}
	mbzc := &mbz.MbzMockCaller{Tracks: known}

	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })
	asked := 0
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		asked++
		return 0, true, nil // a hit that carries no length
	}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	assert.Equal(t, tracks, asked)
	assert.Equal(t, tracks, mbzc.TrackCalls, "a zero-length hit must not stop the MusicBrainz lookup")
	assert.Contains(t, logs.String(), fmt.Sprintf(
		"Backfill complete: %d checked, 0 filled from the music server, %d from MusicBrainz", tracks, tracks))
	assert.EqualValues(t, 200, store.written[1], "the duration comes from MusicBrainz, not from the empty hit")
}

// A MusicBrainz length under a second truncates to zero, and zero is "no duration":
// the track must not be written and not counted as filled, otherwise it is asked
// again on every start while the log says it was.
func TestBackfillTrackDurationsIgnoresASubSecondLength(t *testing.T) {
	const tracks = 3
	store := newDurationStoreStub(tracks)
	noMusicServer(t)
	short := map[uuid.UUID]*mbz.MusicBrainzTrack{}
	for _, track := range store.tracks {
		short[*track.MbzID] = &mbz.MusicBrainzTrack{LengthMs: 500}
	}
	mbzc := &mbz.MbzMockCaller{Tracks: short}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	assert.Equal(t, tracks, mbzc.TrackCalls)
	assert.Empty(t, store.written, "a sub-second length must not be written as a duration")
	assert.Contains(t, logs.String(), fmt.Sprintf(
		"Backfill complete: %d checked, 0 filled from the music server, 0 from MusicBrainz", tracks))
	assert.Contains(t, logs.String(), fmt.Sprintf("%d tracks still have no duration", tracks))
}

// The server starts one pass at startup and the importer another one after an
// import; both walk the same candidates from id 0. The runs are serialised, so
// the second waits and never asks a server about a track the first is on.
func TestBackfillTrackDurationsRunsAreSerialised(t *testing.T) {
	const tracks = 4
	store := newDurationStoreStub(tracks)
	mbzc := &mbz.MbzMockCaller{Tracks: map[uuid.UUID]*mbz.MusicBrainzTrack{}}

	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })
	var inside, maxInside atomic.Int32
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		cur := inside.Add(1)
		for {
			m := maxInside.Load()
			if cur <= m || maxInside.CompareAndSwap(m, cur) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond) // give a second run every chance to overlap
		inside.Add(-1)
		return 0, false, nil
	}

	l := zerolog.New(io.Discard)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- BackfillTrackDurations(logger.NewContext(&l), store, mbzc)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	assert.EqualValues(t, 1, maxInside.Load(), "two backfill runs overlapped")
}

// A store error while reading artist or album must be logged, not swallowed: without
// the log it looks exactly like "no artist", and the track goes to MusicBrainz as if
// the music server knew nothing about it.
func TestTrackArtistAndAlbumLogsStoreErrors(t *testing.T) {
	store := newDurationStoreStub(1)

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	artist, album := trackArtistAndAlbum(logger.NewContext(&l), store, store.tracks[0])
	assert.Equal(t, "Gamma Ray", artist)
	assert.Equal(t, "Somewhere Out In Space", album)
	assert.NotContains(t, logs.String(), "failed to read")

	store.artistErr = errors.New("artist read failed")
	store.albumErr = errors.New("album read failed")
	logs.Reset()
	artist, album = trackArtistAndAlbum(logger.NewContext(&l), store, store.tracks[0])
	assert.Empty(t, artist)
	assert.Empty(t, album)
	assert.Contains(t, logs.String(), "failed to read the artists of the track")
	assert.Contains(t, logs.String(), "failed to read the album of the track")
}

// On shutdown the engine cancels the context the background tasks run with. The
// backfill then ends with its summary instead of walking on or returning an error
// that Run would log as a failure.
func TestBackfillTrackDurationsStopsWhenTheContextIsCancelled(t *testing.T) {
	const tracks = 3
	store := newDurationStoreStub(tracks)
	mbzc := &mbz.MbzMockCaller{Tracks: map[uuid.UUID]*mbz.MusicBrainzTrack{}}

	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	ctx, cancel := context.WithCancel(logger.NewContext(&l))
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		cancel() // the shutdown lands while the first page is being walked
		return 0, false, nil
	}

	require.NoError(t, BackfillTrackDurations(ctx, store, mbzc))
	out := logs.String()
	assert.Contains(t, out, "stopped, shutting down")
	assert.NotContains(t, out, "Backfill complete: ")
	assert.NotContains(t, out, "failed to fetch tracks")
}
