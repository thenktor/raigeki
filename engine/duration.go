package engine

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// SetDuration sets the duration of a track. It is the correction path: the write
// paths only ever fill a duration that is still 0, so a wrong value would
// otherwise stay wrong forever.
func SetDuration(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, trackID, seconds int32, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("SetDuration: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("SetDuration: %w", err)
	}
	defer store.Close(ctx)

	if err := setDurationData(ctx, l, store, w, confirm, trackID, seconds, force); err != nil {
		return fmt.Errorf("SetDuration: %w", err)
	}
	return nil
}

// setDurationData is the part that talks to the database, separated so a test can
// hand in its own store.
func setDurationData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, trackID, seconds int32, force bool) error {
	if seconds <= 0 {
		return errors.New("the duration has to be a positive number of seconds")
	}

	track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: trackID})
	if err != nil || track == nil {
		return fmt.Errorf("no track with id %d", trackID)
	}
	if track.Duration == seconds {
		return fmt.Errorf("the track %q is already %s long", track.Title, fmtDuration(int32(seconds)))
	}

	question := fmt.Sprintf("This overwrites the duration of the track %q: it is %s, it becomes %s.",
		track.Title, sourceLabel(track.Duration, track.DurationSource), fmtDuration(seconds))
	ok, err := confirmed(w, confirm, force, question, "SET")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingChanged
	}

	if err := store.UpdateTrack(ctx, db.UpdateTrackOpts{
		ID:             trackID,
		Duration:       seconds,
		DurationSource: models.DurationManual,
	}); err != nil {
		return fmt.Errorf("set the duration: %w", err)
	}

	l.Info().Msgf("The track %q (%d) is %s long from now on, it was %s",
		track.Title, trackID, fmtDuration(seconds), sourceLabel(track.Duration, track.DurationSource))
	return nil
}

// fmtDuration writes a length the way the web interface does: "5m 24s", "49s",
// "1h 2m 5s".
func fmtDuration(seconds int32) string {
	if seconds <= 0 {
		return "—"
	}
	h, m, sec := seconds/3600, (seconds%3600)/60, seconds%60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, sec)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, sec)
	default:
		return fmt.Sprintf("%ds", sec)
	}
}

// sourceLabel names a stored duration together with where it came from, so the
// question shows what is about to be replaced and how trustworthy it is.
func sourceLabel(seconds int32, source string) string {
	if seconds == 0 {
		return "without a duration"
	}
	switch source {
	case "", models.DurationUnknown:
		return fmtDuration(seconds) + " of unknown origin"
	case models.DurationScrobble:
		return fmtDuration(seconds) + " from a scrobble"
	case models.DurationMusicBrainz:
		return fmtDuration(seconds) + " from MusicBrainz"
	case models.DurationSubsonic:
		return fmtDuration(seconds) + " from the music server"
	case models.DurationImport:
		return fmtDuration(seconds) + " from an import"
	case models.DurationManual:
		return fmtDuration(seconds) + " set by hand"
	default:
		return fmt.Sprintf("%s from %q", fmtDuration(seconds), source)
	}
}
