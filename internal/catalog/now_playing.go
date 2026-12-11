package catalog

import (
	"context"
	"strconv"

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
