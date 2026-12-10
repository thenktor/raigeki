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
		// like the real store: a track that got a duration drops out of the
		// candidate set, so phase 2 sees only the remainder
		if _, filled := s.written[track.ID]; track.ID > from && !filled {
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

// A music server that does not answer is an error, like a failing MusicBrainz
// call, and a run of them ends phase 1 — phase 2 then fills what MusicBrainz
// knows from the remainder.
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
	assert.Equal(t, backfillMaxErrors, asked, "phase 1 asks the server until the limit is reached, then gives up")
	assert.Equal(t, 1, strings.Count(out, "the music server keeps failing"),
		"the run says once that it stopped asking the server")
	assert.Equal(t, tracks, len(store.written), "phase 2 fills everything MusicBrainz knows")
	assert.Equal(t, tracks, strings.Count(out, "duration filled"))
	assert.Contains(t, out, fmt.Sprintf(
		"music server %d checked, 0 filled; MusicBrainz %d checked, %d filled", backfillMaxErrors, tracks, tracks))
	assert.Contains(t, out, "0 tracks still have no duration")
	assert.EqualValues(t, 200000/1000, store.written[1])
}

// noMusicServer is a configured server that knows no track: phase 1 finds no
// hit, phase 2 asks MusicBrainz about every candidate.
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
	// the mock knows no tracks, so every MusicBrainz lookup fails (plain errors)
	mbzc := &mbz.MbzMockCaller{Tracks: map[uuid.UUID]*mbz.MusicBrainzTrack{}}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	assert.Contains(t, logs.String(), fmt.Sprintf(
		"Backfill complete: music server %d checked, 0 filled; MusicBrainz %d checked, 0 filled", tracks, tracks))
	assert.Contains(t, logs.String(), fmt.Sprintf("%d tracks still have no duration", tracks))
	assert.Empty(t, store.written)
}

// MusicBrainz failing with plain per-track errors is counted up to the limit in
// phase 2 — a 404-style miss is not a server outage. The music server was asked
// about every candidate in phase 1 before that.
func TestBackfillTrackDurationsDropsMusicBrainzInPhaseTwo(t *testing.T) {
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

	assert.Equal(t, tracks, asked, "phase 1 asks the music server about every candidate")
	assert.Equal(t, mbzBackfillMaxErrors, mbzc.TrackCalls, "plain errors count up to the MusicBrainz limit, not stop immediately")
	assert.Contains(t, logs.String(), "MusicBrainz keeps failing, not asking it again")
	assert.Contains(t, logs.String(), fmt.Sprintf(
		"music server %d checked, 0 filled; MusicBrainz %d checked, 0 filled", tracks, mbzBackfillMaxErrors))
	assert.Contains(t, logs.String(), fmt.Sprintf("%d tracks still have no duration", tracks))
	assert.Empty(t, store.written)
}

// When both phases give their source up, the run says so and stops instead of
// walking the library to the end.
func TestBackfillTrackDurationsStopsWhenBothSourcesFail(t *testing.T) {
	const tracks = backfillMaxErrors + 2
	store := newDurationStoreStub(tracks)
	mbzc := &mbz.MbzMockCaller{Tracks: map[uuid.UUID]*mbz.MusicBrainzTrack{}}

	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })
	asked := 0
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		asked++
		return 0, false, errors.New("connection refused")
	}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	assert.Equal(t, backfillMaxErrors, asked)
	assert.Equal(t, mbzBackfillMaxErrors, mbzc.TrackCalls)
	assert.Contains(t, logs.String(), "the music server keeps failing")
	assert.Contains(t, logs.String(), "MusicBrainz keeps failing")
	assert.Contains(t, logs.String(), "stopped early, a source gave up")
	assert.Contains(t, logs.String(), fmt.Sprintf(
		"music server %d checked, 0 filled; MusicBrainz %d checked, 0 filled", backfillMaxErrors, mbzBackfillMaxErrors))
	// the count is the library, not the runs: 30 were checked per phase, all are left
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
	assert.NotContains(t, logs.String(), "Backfill complete")
}

// Phase 1 fills what the music server knows; phase 2 never asks MusicBrainz about
// those tracks again — the candidate query drops them.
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
		"Backfill complete: music server %d checked, %d filled; MusicBrainz 0 checked, 0 filled", tracks, tracks))
	assert.Contains(t, logs.String(), "0 tracks still have no duration")
	assert.Zero(t, mbzc.TrackCalls, "a track the music server filled is not asked of MusicBrainz in phase 2")
	assert.EqualValues(t, 187, store.written[1])
}

// Phase 2 asks MusicBrainz only about the tracks phase 1 did not fill.
func TestBackfillTrackDurationsPhaseTwoOnlyAsksTheRemainder(t *testing.T) {
	const tracks = 3
	store := newDurationStoreStub(tracks)
	// the mock knows only tracks 2 and 3 — if phase 2 asked about track 1, the
	// lookup would fail and show up in the log
	known := map[uuid.UUID]*mbz.MusicBrainzTrack{}
	for _, track := range store.tracks[1:] {
		known[*track.MbzID] = &mbz.MusicBrainzTrack{LengthMs: 200000}
	}
	mbzc := &mbz.MbzMockCaller{Tracks: known}

	old := backfillDurations
	t.Cleanup(func() { backfillDurations = old })
	backfillDurations = func(ctx context.Context, store durationStore, track *models.Track) (int32, bool, error) {
		if track.ID == 1 {
			return 100, true, nil // the music server knows track 1
		}
		return 0, false, nil
	}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	out := logs.String()
	assert.EqualValues(t, 100, store.written[1], "track 1 got its duration from the music server")
	assert.Equal(t, tracks-1, mbzc.TrackCalls, "phase 2 asks MusicBrainz only about the remainder")
	assert.NotContains(t, out, "failed to ask MusicBrainz")
	assert.Contains(t, out, fmt.Sprintf(
		"music server %d checked, 1 filled; MusicBrainz %d checked, %d filled", tracks, tracks-1, tracks-1))
	assert.Contains(t, out, "0 tracks still have no duration")
}

// A hit without a length must not be counted as filled: duration 0 is "unknown" in
// the schema, the write would be skipped, and the summary would still say the server
// filled the track. It is no hit — phase 2 asks MusicBrainz instead.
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
	assert.Equal(t, tracks, mbzc.TrackCalls, "a zero-length hit does not stop the MusicBrainz phase")
	assert.Contains(t, logs.String(), fmt.Sprintf(
		"music server %d checked, 0 filled; MusicBrainz %d checked, %d filled", tracks, tracks, tracks))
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
		"music server %d checked, 0 filled; MusicBrainz %d checked, 0 filled", tracks, tracks))
	assert.Contains(t, logs.String(), fmt.Sprintf("%d tracks still have no duration", tracks))
}

// A busy status (503/429/502/504) is counted like every other error: the source
// is dropped after backfillMaxErrors of them, not earlier — with phase 1 running
// to completion first, an early abort would gain nothing.
func TestBackfillTrackDurationsCountsBusyStatusTowardTheLimit(t *testing.T) {
	const tracks = backfillMaxErrors + 2
	store := newDurationStoreStub(tracks)
	noMusicServer(t)
	mbzc := &mbz.MbzMockCaller{Tracks: map[uuid.UUID]*mbz.MusicBrainzTrack{}, Busy: true}

	var logs bytes.Buffer
	l := zerolog.New(&logs)
	require.NoError(t, BackfillTrackDurations(logger.NewContext(&l), store, mbzc))

	out := logs.String()
	assert.Equal(t, mbzBackfillMaxErrors, mbzc.TrackCalls, "a 503 counts toward the MusicBrainz limit like any other error")
	assert.Contains(t, out, "MusicBrainz keeps failing, not asking it again")
	assert.Contains(t, out, "stopped early, a source gave up")
	assert.Contains(t, out, fmt.Sprintf("MusicBrainz %d checked, 0 filled", mbzBackfillMaxErrors))
	assert.Empty(t, store.written)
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
