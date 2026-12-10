package catalog

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/models"
)

// backfillProgressEvery is how often a long backfill says where it is. Thirty seconds,
// not the five the commands use: those run in a terminal the reader is watching, this
// one writes to a log nobody sits in front of.
const backfillProgressEvery = 30 * time.Second

// backfillDurations is the music server lookup of the backfill. It is a variable so
// a test can hand in a server that does not answer: the real one is a package
// function over a client that is initialised once per process.
var backfillDurations = durationFromMusicServer

// backfillMu serialises the runs. The server starts one pass at startup and the
// importer starts another one after an import, and both walk the same candidates
// from id 0 — without this they would ask both servers about every track twice and
// write the same rows from two goroutines. The second run waits here and then
// finds what the first one left.
var backfillMu sync.Mutex

// BackfillTrackDurations fills in missing track durations in two phases. Phase
// 1 asks a configured music server about every candidate: it knows the file the
// scrobbler plays, answers in milliseconds where MusicBrainz needs half a
// second, and also covers tracks that never got a MusicBrainz ID. Phase 2 asks
// MusicBrainz about the remainder — the cursor restarts at 0 and the tracks
// filled in phase 1 drop out of GetTracksWithNoDuration by themselves, so no
// set of "done" tracks has to be kept.
//
// The run is one pass per call, started with the server and once more after an
// import; it does not run on a timer. A track that stays without a duration is
// a candidate again on the next start, which is why the closing line counts
// what it left instead of only what it filled.
func BackfillTrackDurations(
	ctx context.Context,
	store durationStore,
	mbzCaller mbz.MusicBrainzCaller,
) error {
	backfillMu.Lock()
	defer backfillMu.Unlock()

	l := logger.FromContext(ctx)
	l.Info().Msg("BackfillTrackDurations: Starting backfill of track durations")

	st := &backfillRun{started: time.Now(), lastLog: time.Now()}

	// summary is the closing line: what each phase did and what the library
	// still has open. Without it a fruitless or stopped run looks like one that
	// is still going.
	summary := func(outcome string) {
		l.Info().Msgf("BackfillTrackDurations: %s: music server %d checked, %d filled; MusicBrainz %d checked, %d filled (%s)",
			outcome, st.server.checked, st.server.filled, st.mb.checked, st.mb.filled, time.Since(st.started).Round(time.Second))
		// The library, not this run: it says what is left for the next start, and
		// the counts of the run cannot, because a phase stops before its last track.
		remaining, err := store.CountTracksWithoutDuration(ctx)
		if err != nil {
			l.Err(err).Msg("BackfillTrackDurations: failed to count the tracks without a duration")
			return
		}
		l.Info().Msgf("BackfillTrackDurations: %d tracks still have no duration", remaining)
	}

	askMusicServer := func(ctx context.Context, store durationStore, track *models.Track) (bool, error) {
		l.Debug().Int32("track_id", track.ID).Str("title", track.Title).
			Msg("BackfillTrackDurations: asking the music server (Subsonic API)")
		seconds, ok, err := backfillDurations(ctx, store, track)
		switch {
		case err != nil:
			return false, err
		case !ok || seconds <= 0:
			// No hit — or a hit without a length: duration 0 is "unknown" in the
			// schema and UpdateTrack would write nothing, while the run would
			// still count the track as filled.
			return false, nil
		}
		if err := store.UpdateTrack(ctx, db.UpdateTrackOpts{
			ID:             track.ID,
			Duration:       seconds,
			DurationSource: models.DurationSubsonic,
		}); err != nil {
			l.Err(err).Int32("track_id", track.ID).Str("title", track.Title).
				Str("source", models.DurationSubsonic).
				Msg("BackfillTrackDurations: failed to store the duration")
			return false, nil
		}
		l.Info().Int32("track_id", track.ID).Str("title", track.Title).
			Str("source", models.DurationSubsonic).Int32("duration_seconds", seconds).
			Msg("BackfillTrackDurations: duration filled")
		return true, nil
	}

	askMusicBrainz := func(ctx context.Context, store durationStore, track *models.Track) (bool, error) {
		if track.MbzID == nil || *track.MbzID == uuid.Nil {
			return false, nil
		}
		l.Debug().
			Int32("track_id", track.ID).
			Str("title", track.Title).
			Str("mbz_id", track.MbzID.String()).
			Msg("BackfillTrackDurations: asking MusicBrainz")
		mbzTrack, err := mbzCaller.GetTrack(ctx, *track.MbzID)
		if err != nil {
			return false, err
		}
		// Under a second truncates to 0, and 0 is "no duration" in the schema:
		// the write would be skipped but the track counted as filled, so it
		// would be asked again on every start while the log says it was not.
		if mbzTrack.LengthMs < 1000 {
			l.Debug().
				Int32("track_id", track.ID).
				Str("title", track.Title).
				Msg("BackfillTrackDurations: MusicBrainz knows no duration")
			return false, nil
		}
		durationSeconds := int32(mbzTrack.LengthMs / 1000)
		if err := store.UpdateTrack(ctx, db.UpdateTrackOpts{
			ID:             track.ID,
			Duration:       durationSeconds,
			DurationSource: models.DurationMusicBrainz,
		}); err != nil {
			l.Err(err).
				Int32("track_id", track.ID).
				Str("title", track.Title).
				Str("source", models.DurationMusicBrainz).
				Msg("BackfillTrackDurations: failed to store the duration")
			return false, nil
		}
		l.Info().
			Int32("track_id", track.ID).
			Str("title", track.Title).
			Str("source", models.DurationMusicBrainz).
			Int32("duration_seconds", durationSeconds).
			Msg("BackfillTrackDurations: duration filled")
		return true, nil
	}

	// Phase 1: the music server over all candidates.
	runBackfillPhase(ctx, l, store, "the music server", askMusicServer, st, &st.server, backfillMaxErrors)
	if st.fetchErr != nil {
		return st.fetchErr
	}
	if ctx.Err() != nil {
		summary("stopped, shutting down")
		return nil
	}

	// Phase 2: MusicBrainz over the remainder. The cursor restarts at 0; the
	// tracks filled in phase 1 are no longer candidates.
	runBackfillPhase(ctx, l, store, "MusicBrainz", askMusicBrainz, st, &st.mb, mbzBackfillMaxErrors)
	if st.fetchErr != nil {
		return st.fetchErr
	}
	if ctx.Err() != nil {
		summary("stopped, shutting down")
		return nil
	}

	if st.server.checked == 0 && st.mb.checked == 0 {
		l.Info().Msg("BackfillTrackDurations: No tracks need updating. Skipping backfill...")
		return nil
	}
	outcome := "Backfill complete"
	if st.server.down || st.mb.down {
		outcome = "stopped early, a source gave up"
	}
	summary(outcome)
	return nil
}

// phaseCounters is what one phase of a backfill did.
type phaseCounters struct {
	checked int
	filled  int
	// down is set when the source gave up (kept failing, or answered busy):
	// the phase ended early and the rest is retried on the next start.
	down bool
}

// backfillRun carries the state both phases share: timing for the progress log
// and the per-phase counters for the summary.
type backfillRun struct {
	started  time.Time
	lastLog  time.Time
	server   phaseCounters
	mb       phaseCounters
	fetchErr error
}

// backfillAsk is one phase's lookup for a single track: it reports whether the
// track got a duration, and an error when the source itself failed — as opposed
// to "no answer for this track", which is a nil error and not filled.
type backfillAsk func(ctx context.Context, store durationStore, track *models.Track) (filled bool, err error)

// runBackfillPhase pages through the tracks without a duration (cursor from 0)
// and asks the phase's lookup for each of them. A source that keeps failing —
// maxErrs consecutive errors, busy statuses (503/429/502/504) included — ends
// the phase early with a warning; the remaining tracks are retried on the
// next start. On shutdown the context ends the phase silently; the caller decides
// what to log.
func runBackfillPhase(
	ctx context.Context,
	l *zerolog.Logger,
	store durationStore,
	source string,
	ask backfillAsk,
	st *backfillRun,
	pc *phaseCounters,
	maxErrs int,
) {
	var from int32
	var errs int
	for {
		// On shutdown the context is canceled and the phase ends; the caller
		// logs the summary instead of an error.
		select {
		case <-ctx.Done():
			return
		default:
		}

		l.Debug().Int32("ID", from).Msg("Fetching tracks to backfill from ID")
		tracks, err := store.GetTracksWithNoDuration(ctx, from)
		if err != nil {
			st.fetchErr = fmt.Errorf("BackfillTrackDurations: failed to fetch tracks for duration backfill: %w", err)
			return
		}
		// no more candidates: the phase is done
		if len(tracks) == 0 {
			return
		}

		for _, track := range tracks {
			select {
			case <-ctx.Done():
				return
			default:
			}

			// The cursor moves past every track of the page, filled or not: a track
			// that stays without a duration is not asked again in this phase, it is
			// a candidate again on the next start.
			from = track.ID
			pc.checked++

			// A run over thousands of tracks takes minutes; say where it is instead
			// of leaving the log at "starting" until the end.
			if time.Since(st.lastLog) >= backfillProgressEvery {
				l.Info().Msgf("BackfillTrackDurations: %s: %d checked, %d filled (%s)",
					source, pc.checked, pc.filled, time.Since(st.started).Round(time.Second))
				st.lastLog = time.Now()
			}

			filled, err := ask(ctx, store, track)
			switch {
			case err != nil:
				errs++
				l.Err(err).Int32("track_id", track.ID).Str("title", track.Title).
					Msgf("BackfillTrackDurations: failed to ask %s", source)
				if errs >= maxErrs {
					l.Warn().Msgf("BackfillTrackDurations: %s keeps failing, not asking it again this pass; the remaining tracks are retried on the next start", source)
					pc.down = true
					return
				}
			default:
				errs = 0
				if filled {
					pc.filled++
				}
			}
		}
	}
}
