package catalog

import (
	"context"
	"strconv"
	"time"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/memkv"
	"github.com/thenktor/raigeki/internal/models"
)

// nowPlayingUserID is the key a playing_now submission is remembered under:
// SubmitListen stores the user id in decimal, and this installation has one
// user, so reading uses the same id the endpoints have always used.
const nowPlayingUserID = 1

// NowPlaying returns the track the user started playing, if it still is:
// SubmitListen stores it with the track's duration as expiry, so the entry is
// gone when the track should have ended — or after memkv's default when the
// duration is unknown.
func NowPlaying(ctx context.Context, store db.TrackStore) (*models.Track, bool) {
	v, ok := memkv.Store.Get(strconv.Itoa(nowPlayingUserID))
	if !ok {
		return nil, false
	}
	trackID, ok := v.(int32)
	if !ok {
		return nil, false
	}
	track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: trackID})
	if err != nil {
		// the track can be deleted while it is playing
		logger.FromContext(ctx).Debug().AnErr("error", err).Msg("NowPlaying: failed to load the track")
		return nil, false
	}
	return track, true
}

// NowPlayingWindow is how far back a listen can lie and still belong to the play
// that is in progress. The entry lives for as long as the track runs (see
// NowPlaying), so an entry that still exists was stored at most one track
// length ago, and a listen of that track inside the window is this play rather
// than an earlier one.
//
// The window is deliberately a whole track length and not the time since the
// entry was stored: clients disagree about when a listen happened. One that
// sends playing_now at the start and the listen half way through can date the
// listen at the start of the play, which lies before the entry was stored. One
// track length covers every convention.
func NowPlayingWindow(t *models.Track) time.Duration {
	if t.Duration > 0 {
		return time.Duration(t.Duration) * time.Second
	}
	return memkv.Store.DefaultExpiration()
}
