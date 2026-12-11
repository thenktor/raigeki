package handlers

import (
	"net/http"

	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
)

type NowPlayingResponse struct {
	CurrentlyPlaying bool         `json:"currently_playing"`
	Track            models.Track `json:"track"`
}

func NowPlayingHandler(store db.TrackStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		l := logger.FromContext(ctx)

		l.Debug().Msg("NowPlayingHandler: Got request")

		track, playing := catalog.NowPlaying(ctx, store)
		if !playing {
			utils.WriteJSON(w, http.StatusOK, NowPlayingResponse{CurrentlyPlaying: false})
			return
		}
		utils.WriteJSON(w, http.StatusOK, NowPlayingResponse{CurrentlyPlaying: true, Track: *track})
	}
}
