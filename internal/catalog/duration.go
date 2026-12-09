package catalog

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/models"
)

// BackfillTrackDurations fills in missing track durations. A configured music
// server is asked first: it knows the file the scrobbler plays, it answers in
// milliseconds where MusicBrainz needs half a second, and it also has tracks that
// never got a MusicBrainz ID. MusicBrainz answers what is left.
func BackfillTrackDurations(
	ctx context.Context,
	store durationStore,
	mbzCaller mbz.MusicBrainzCaller,
) error {
	l := logger.FromContext(ctx)
	l.Info().Msg("BackfillTrackDurations: Starting backfill of track durations")

	var from int32 = 0
	var consecutiveErrs int

	for {
		l.Debug().Int32("ID", from).Msg("Fetching tracks to backfill from ID")
		tracks, err := store.GetTracksWithNoDuration(ctx, from)
		if err != nil {
			return fmt.Errorf("BackfillTrackDurations: failed to fetch tracks for duration backfill: %w", err)
		}

		// nil, nil means no more results
		if len(tracks) == 0 {
			if from == 0 {
				l.Info().Msg("BackfillTrackDurations: No tracks need updating. Skipping backfill...")
			} else {
				l.Info().Msg("BackfillTrackDurations: Backfill complete")
			}
			return nil
		}

		for _, track := range tracks {
			from = track.ID

			// The music server first: cheaper, faster, and it covers tracks
			// MusicBrainz cannot help with.
			l.Debug().Int32("track_id", track.ID).Str("title", track.Title).
				Msg("BackfillTrackDurations: asking the music server (Subsonic API)")
			if seconds, ok := durationFromMusicServer(ctx, store, track); ok {
				if err := store.UpdateTrack(ctx, db.UpdateTrackOpts{
					ID:             track.ID,
					Duration:       seconds,
					DurationSource: models.DurationSubsonic,
				}); err != nil {
					l.Err(err).Int32("track_id", track.ID).Str("title", track.Title).
						Str("source", models.DurationSubsonic).
						Msg("BackfillTrackDurations: failed to store the duration")
				} else {
					l.Info().Int32("track_id", track.ID).Str("title", track.Title).
						Str("source", models.DurationSubsonic).Int32("duration_seconds", seconds).
						Msg("BackfillTrackDurations: duration filled")
				}
				continue
			}

			if track.MbzID == nil || *track.MbzID == uuid.Nil {
				continue
			}

			l.Debug().
				Int32("track_id", track.ID).
				Str("title", track.Title).
				Str("mbz_id", track.MbzID.String()).
				Msg("BackfillTrackDurations: asking MusicBrainz")

			mbzTrack, err := mbzCaller.GetTrack(ctx, *track.MbzID)
			if err != nil {
				consecutiveErrs++
				l.Err(err).
					Int32("track_id", track.ID).
					Str("title", track.Title).
					Str("mbz_id", track.MbzID.String()).
					Msg("BackfillTrackDurations: failed to ask MusicBrainz")
				if consecutiveErrs >= backfillMaxErrors {
					l.Warn().Msg("BackfillTrackDurations: MusicBrainz keeps failing, stopping; the remaining tracks are retried on the next start")
					return nil
				}
				continue
			}
			consecutiveErrs = 0

			if mbzTrack.LengthMs <= 0 {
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
