package catalog

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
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

// BackfillTrackDurations fills in missing track durations. A configured music
// server is asked first: it knows the file the scrobbler plays, it answers in
// milliseconds where MusicBrainz needs half a second, and it also has tracks that
// never got a MusicBrainz ID. MusicBrainz answers what is left.
//
// The run is one pass per call, started with the server and once more after an
// import; it does not run on a timer. A track that stays without a duration is a
// candidate again on the next start, which is why the closing line counts what it
// left instead of only what it filled.
func BackfillTrackDurations(
	ctx context.Context,
	store durationStore,
	mbzCaller mbz.MusicBrainzCaller,
) error {
	backfillMu.Lock()
	defer backfillMu.Unlock()

	l := logger.FromContext(ctx)
	l.Info().Msg("BackfillTrackDurations: Starting backfill of track durations")

	var from int32
	var checked, fromServer, fromMB int
	// the two servers fail separately: a music server that does not answer must not
	// cost the tracks MusicBrainz could still fill
	var serverErrs, mbErrs int
	serverDown, mbDown := false, false
	started, lastLog := time.Now(), time.Now()

	// summary is the closing line: what the run did and what it left for the next
	// one. Without it a fruitless or stopped run looks like one that is still going.
	summary := func(outcome string) {
		l.Info().Msgf("BackfillTrackDurations: %s: %d checked, %d filled from the music server, %d from MusicBrainz (%s)",
			outcome, checked, fromServer, fromMB, time.Since(started).Round(time.Second))
		// The library, not this run: it says what is left for the next start, and
		// the counts of the run cannot, because it stops before its last track.
		remaining, err := store.CountTracksWithoutDuration(ctx)
		if err != nil {
			l.Err(err).Msg("BackfillTrackDurations: failed to count the tracks without a duration")
			return
		}
		l.Info().Msgf("BackfillTrackDurations: %d tracks still have no duration", remaining)
	}
	// Both lookups fail on their own, and either one alone still leaves something to
	// fill. Only when both are gone does the walk become rows that nothing can answer
	// for, and that is where the run ends early.
	nothingLeft := func() bool { return mbDown && serverDown }

	for {
		// The same check the release group backfill has: on shutdown the context
		// is canceled and the run ends with its summary instead of an error.
		select {
		case <-ctx.Done():
			summary("stopped, shutting down")
			return nil
		default:
		}

		l.Debug().Int32("ID", from).Msg("Fetching tracks to backfill from ID")
		tracks, err := store.GetTracksWithNoDuration(ctx, from)
		if err != nil {
			return fmt.Errorf("BackfillTrackDurations: failed to fetch tracks for duration backfill: %w", err)
		}

		// nil, nil means no more results
		if len(tracks) == 0 {
			if checked == 0 {
				l.Info().Msg("BackfillTrackDurations: No tracks need updating. Skipping backfill...")
			} else {
				summary("Backfill complete")
			}
			return nil
		}

		for _, track := range tracks {
			select {
			case <-ctx.Done():
				summary("stopped, shutting down")
				return nil
			default:
			}

			// The cursor moves past every track of the page, filled or not: a track
			// that stays without a duration is not asked again in this pass, it is
			// a candidate again on the next start.
			from = track.ID
			checked++

			// A run over thousands of tracks takes minutes; say where it is instead
			// of leaving the log at "starting" until the end.
			if time.Since(lastLog) >= backfillProgressEvery {
				l.Info().Msgf("BackfillTrackDurations: %d checked, %d filled (%s)",
					checked, fromServer+fromMB, time.Since(started).Round(time.Second))
				lastLog = time.Now()
			}

			// The music server first: cheaper, faster, and it covers tracks
			// MusicBrainz cannot help with.
			if !serverDown {
				l.Debug().Int32("track_id", track.ID).Str("title", track.Title).
					Msg("BackfillTrackDurations: asking the music server (Subsonic API)")
				seconds, ok, err := backfillDurations(ctx, store, track)
				switch {
				case err != nil:
					// Same level as a failing MusicBrainz call, and the same end: a
					// server that keeps failing stops its own lookups, not the run.
					serverErrs++
					l.Err(err).Int32("track_id", track.ID).Str("title", track.Title).
						Msg("BackfillTrackDurations: failed to ask the music server")
					if serverErrs >= backfillMaxErrors {
						l.Warn().Msg("BackfillTrackDurations: the music server keeps failing, not asking it again; MusicBrainz answers the rest, the remaining tracks are retried on the next start")
						serverDown = true
						if nothingLeft() {
							l.Warn().Msg("BackfillTrackDurations: no source is left that could answer, stopping")
							summary("stopped, no source left")
							return nil
						}
					}
				// A hit without a length is no hit: duration 0 is "unknown" in the
				// schema and UpdateTrack would write nothing, while the run would
				// still count the track as filled. The default branch treats it as
				// "no hit" and MusicBrainz is asked.
				case ok && seconds > 0:
					serverErrs = 0
					if err := store.UpdateTrack(ctx, db.UpdateTrackOpts{
						ID:             track.ID,
						Duration:       seconds,
						DurationSource: models.DurationSubsonic,
					}); err != nil {
						l.Err(err).Int32("track_id", track.ID).Str("title", track.Title).
							Str("source", models.DurationSubsonic).
							Msg("BackfillTrackDurations: failed to store the duration")
					} else {
						fromServer++
						l.Info().Int32("track_id", track.ID).Str("title", track.Title).
							Str("source", models.DurationSubsonic).Int32("duration_seconds", seconds).
							Msg("BackfillTrackDurations: duration filled")
					}
					continue
				default:
					serverErrs = 0
				}
			}

			if mbDown || track.MbzID == nil || *track.MbzID == uuid.Nil {
				continue
			}

			l.Debug().
				Int32("track_id", track.ID).
				Str("title", track.Title).
				Str("mbz_id", track.MbzID.String()).
				Msg("BackfillTrackDurations: asking MusicBrainz")

			mbzTrack, err := mbzCaller.GetTrack(ctx, *track.MbzID)
			if err != nil {
				mbErrs++
				l.Err(err).
					Int32("track_id", track.ID).
					Str("title", track.Title).
					Str("mbz_id", track.MbzID.String()).
					Msg("BackfillTrackDurations: failed to ask MusicBrainz")
				if mbErrs >= backfillMaxErrors {
					l.Warn().Msg("BackfillTrackDurations: MusicBrainz keeps failing, not asking it again; the music server answers the rest, the remaining tracks are retried on the next start")
					mbDown = true
					if nothingLeft() {
						l.Warn().Msg("BackfillTrackDurations: no source is left that could answer, stopping")
						summary("stopped, no source left")
						return nil
					}
				}
				continue
			}
			mbErrs = 0

			// Under a second truncates to 0, and 0 is "no duration" in the schema:
			// the write would be skipped but the track counted as filled, so it
			// would be asked again on every start while the log says it was not.
			if mbzTrack.LengthMs < 1000 {
				l.Debug().
					Int32("track_id", track.ID).
					Str("title", track.Title).
					Msg("BackfillTrackDurations: MusicBrainz knows no duration")
				continue
			}

			durationSeconds := int32(mbzTrack.LengthMs / 1000)

			err = store.UpdateTrack(ctx, db.UpdateTrackOpts{
				ID:             track.ID,
				Duration:       durationSeconds,
				DurationSource: models.DurationMusicBrainz,
			})
			if err != nil {
				l.Err(err).
					Int32("track_id", track.ID).
					Str("title", track.Title).
					Str("source", models.DurationMusicBrainz).
					Msg("BackfillTrackDurations: failed to store the duration")
			} else {
				fromMB++
				l.Info().
					Int32("track_id", track.ID).
					Str("title", track.Title).
					Str("source", models.DurationMusicBrainz).
					Int32("duration_seconds", durationSeconds).
					Msg("BackfillTrackDurations: duration filled")
			}
		}
	}
}
