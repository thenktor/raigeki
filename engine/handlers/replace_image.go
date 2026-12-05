package handlers

import (
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/imagecache"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/utils"
)

type ReplaceImageResponse struct {
	Success bool   `json:"success"`
	Image   string `json:"image"`
	Message string `json:"message,omitempty"`
}

// ReplaceArtistImageHandler replaces the image for a given artist.
func ReplaceArtistImageHandler(store db.ArtistStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		l := logger.FromContext(ctx)

		artistID, err := utils.ParseIDParam(r, "id")
		if err != nil {
			l.Debug().AnErr("error", err).Msg("ReplaceArtistImageHandler: Invalid artist id")
			utils.WriteError(w, "invalid artist id", http.StatusBadRequest)
			return
		}

		artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: artistID})
		if err != nil {
			l.Err(err).Msg("ReplaceArtistImageHandler: Artist with specified ID could not be found")
			utils.WriteError(w, "artist with specified id could not be found", http.StatusBadRequest)
			return
		}

		id, imgsrc, err := resolveImage(w, r)
		if err != nil {
			utils.WriteError(w, err.Error(), http.StatusBadRequest)
			return
		}

		if err = store.UpdateArtist(ctx, db.UpdateArtistOpts{
			ID:       artistID,
			Image:    id,
			ImageSrc: imgsrc,
		}); err != nil {
			l.Err(err).Msg("ReplaceArtistImageHandler: Artist image could not be updated")
			utils.WriteError(w, "artist image could not be updated", http.StatusInternalServerError)
			return
		}

		if old := parseOldImage(artist.Image.Small); old != nil {
			if err = imagecache.DeleteImage(*old); err != nil {
				l.Err(err).Msg("ReplaceArtistImageHandler: Failed to delete old image file")
				utils.WriteError(w, "could not delete old image file", http.StatusInternalServerError)
				return
			}
		}

		utils.WriteJSON(w, http.StatusOK, ReplaceImageResponse{Success: true, Image: id.String()})
	}
}

// ReplaceAlbumImageHandler replaces the image for a given album.
func ReplaceAlbumImageHandler(store db.AlbumStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		l := logger.FromContext(ctx)

		albumID, err := utils.ParseIDParam(r, "id")
		if err != nil {
			l.Debug().AnErr("error", err).Msg("ReplaceAlbumImageHandler: Invalid album id")
			utils.WriteError(w, "invalid album id", http.StatusBadRequest)
			return
		}

		album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: albumID})
		if err != nil {
			l.Err(err).Msg("ReplaceAlbumImageHandler: Album with specified ID could not be found")
			utils.WriteError(w, "album with specified id could not be found", http.StatusBadRequest)
			return
		}

		id, imgsrc, err := resolveImage(w, r)
		if err != nil {
			utils.WriteError(w, err.Error(), http.StatusBadRequest)
			return
		}

		if err = store.UpdateAlbum(ctx, db.UpdateAlbumOpts{
			ID:       albumID,
			Image:    id,
			ImageSrc: imgsrc,
		}); err != nil {
			l.Err(err).Msg("ReplaceAlbumImageHandler: Album image could not be updated")
			utils.WriteError(w, "album image could not be updated", http.StatusInternalServerError)
			return
		}

		if old := parseOldImage(album.Image.Small); old != nil {
			if err = imagecache.DeleteImage(*old); err != nil {
				l.Err(err).Msg("ReplaceAlbumImageHandler: Failed to delete old image file")
				utils.WriteError(w, "could not delete old image file", http.StatusInternalServerError)
				return
			}
		}

		utils.WriteJSON(w, http.StatusOK, ReplaceImageResponse{Success: true, Image: id.String()})
	}
}

// resolveImage caches an image uploaded in the request and returns the new
// image UUID and its source string. Only file uploads are accepted: fetching a
// user-supplied URL would let an authenticated user make the server issue
// requests to arbitrary (including internal) hosts.
func resolveImage(w http.ResponseWriter, r *http.Request) (uuid.UUID, string, error) {
	id, err := imagecache.SaveUpload(w, r, "image")
	if err != nil {
		return uuid.Nil, "", err
	}
	return id, catalog.ImageSourceUserUpload, nil
}

// parses the image id from /image/{uuid}/size.webp style links
func parseOldImage(link string) *uuid.UUID {
	ss := strings.Split(link, "/")
	if len(ss) < 4 {
		return nil
	}

	if parsed, err := uuid.Parse(ss[2]); err != nil {
		return nil
	} else {
		return &parsed
	}
}
