package catalog

import (
	"context"

	"github.com/google/uuid"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/mbz"
)

const (
	// releaseGroupBackfillBatch is the number of releases fetched per round.
	releaseGroupBackfillBatch = 100
	// backfillMaxErrors stops a backfill whose source keeps failing instead of
	// asking once per entity and flooding the log with errors. Thirty, not ten:
	// a short outage of the music server must not end the pass, the tracks are
	// retried on the next start anyway. One music server error is one request.
	backfillMaxErrors = 30
	// mbzBackfillMaxErrors is the same limit for MusicBrainz, which retries every
	// busy answer internally (maxAttempts = 3): one counted error can cost up to
	// three requests plus the cooldown wait, so ten counted errors are the same
	// effective load as thirty music server errors.
	mbzBackfillMaxErrors = 10
)

// BackfillReleaseGroupIDs resolves the MusicBrainz release group of every
// release that has a release ID but no group yet. Clients send the group with
// their listens, but the database predates that, and without it the image
// lookup cannot retry with the release group.
func BackfillReleaseGroupIDs(ctx context.Context, store db.AlbumStore, mbzc mbz.MusicBrainzCaller) error {
	l := logger.FromContext(ctx)
	l.Info().Msg("BackfillReleaseGroupIDs: Starting backfill of release groups")

	var from int32
	var consecutiveErrs int
	for {
		apps, err := store.AlbumsWithoutReleaseGroupID(ctx, from)
		if err != nil {
			return err
		}
		if len(apps) == 0 {
			l.Info().Msg("BackfillReleaseGroupIDs: Finished")
			return nil
		}
		for _, a := range apps {
			from = a.ID
			// Same shutdown behaviour as the duration backfill: nil plus a log line,
			// not ctx.Err(), which Run would log as a failure on every shutdown
			// that lands while a pass is running.
			select {
			case <-ctx.Done():
				l.Info().Msg("BackfillReleaseGroupIDs: stopped, shutting down")
				return nil
			default:
			}

			release, err := mbzc.GetRelease(ctx, a.ReleaseMbzID)
			if err != nil {
				consecutiveErrs++
				l.Debug().Err(err).Msgf("BackfillReleaseGroupIDs: Skipping release %d", a.ID)
				if consecutiveErrs >= mbzBackfillMaxErrors {
					l.Warn().Msg("BackfillReleaseGroupIDs: MusicBrainz keeps failing, stopping; the remaining releases are retried on the next start")
					return nil
				}
				continue
			}
			consecutiveErrs = 0

			if release.ReleaseGroup.ID == "" {
				continue
			}
			rgID, err := uuid.Parse(release.ReleaseGroup.ID)
			if err != nil {
				continue
			}
			if err := store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: a.ID, ReleaseGroupMbzID: rgID}); err != nil {
				l.Err(err).Msgf("BackfillReleaseGroupIDs: Failed to update album %d", a.ID)
			}
		}
		if len(apps) < releaseGroupBackfillBatch {
			l.Info().Msg("BackfillReleaseGroupIDs: Finished")
			return nil
		}
	}
}
