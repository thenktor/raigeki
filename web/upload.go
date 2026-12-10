package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/imagecache"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/metasrc"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
)

// imageUploadFormKey is the multipart field name of the artwork upload input.
const imageUploadFormKey = "image"

// uploadArtistImage is the target of the artwork upload form on artist pages.
func (s *Server) uploadArtistImage(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		s.errorPage(w, r, http.StatusBadRequest, "Invalid artist id")
		return
	}
	back := "/artist/" + itoa(id)

	imgID, err := s.saveUploadedImage(w, r)
	if err != nil {
		redirectWith(w, r, back, "err", err.Error())
		return
	}

	artist, err := s.store.GetArtist(r.Context(), db.GetArtistOpts{ID: id})
	if err != nil {
		s.errorPage(w, r, http.StatusNotFound, "Artist not found")
		return
	}
	if err := s.store.UpdateArtist(r.Context(), db.UpdateArtistOpts{
		ID:       id,
		Image:    imgID,
		ImageSrc: catalog.ImageSourceUserUpload,
	}); err != nil {
		logger.FromContext(r.Context()).Err(err).Msg("web: update artist image")
		redirectWith(w, r, back, "err", "Could not save the new artwork")
		return
	}
	deleteOldImage(artist.Image)
	redirectWith(w, r, back, "msg", "Artwork updated")
}

// uploadAlbumImage is the target of the artwork upload form on album pages.
func (s *Server) uploadAlbumImage(w http.ResponseWriter, r *http.Request) {
	id, ok := idParam(r, "id")
	if !ok {
		s.errorPage(w, r, http.StatusBadRequest, "Invalid album id")
		return
	}
	back := "/album/" + itoa(id)

	imgID, err := s.saveUploadedImage(w, r)
	if err != nil {
		redirectWith(w, r, back, "err", err.Error())
		return
	}

	album, err := s.store.GetAlbum(r.Context(), db.GetAlbumOpts{ID: id})
	if err != nil {
		s.errorPage(w, r, http.StatusNotFound, "Album not found")
		return
	}
	if err := s.store.UpdateAlbum(r.Context(), db.UpdateAlbumOpts{
		ID:       id,
		Image:    imgID,
		ImageSrc: catalog.ImageSourceUserUpload,
	}); err != nil {
		logger.FromContext(r.Context()).Err(err).Msg("web: update album image")
		redirectWith(w, r, back, "err", "Could not save the new artwork")
		return
	}
	deleteOldImage(album.Image)
	redirectWith(w, r, back, "msg", "Artwork updated")
}

// saveUploadedImage validates an uploaded file and stores it in the image cache.
// The size limit and image sniffing live in imagecache.SaveUpload.
func (s *Server) saveUploadedImage(w http.ResponseWriter, r *http.Request) (uuid.UUID, error) {
	return imagecache.SaveUpload(w, r, imageUploadFormKey)
}

// deleteOldImage removes the cached files of a replaced image. Errors are not
// surfaced: a leftover file is harmless and gets pruned on the next start.
func deleteOldImage(img models.ImageList) {
	if img.Small == "" {
		return
	}
	id, err := imageIDFromURL(img.Small)
	if err != nil {
		return
	}
	_ = imagecache.DeleteImage(id)
}

// imageIDFromURL extracts the image UUID from a /image/<uuid>/<size>.webp URL.
func imageIDFromURL(link string) (uuid.UUID, error) {
	parts := strings.Split(strings.TrimPrefix(link, "/"), "/")
	if len(parts) < 2 || parts[0] != "image" {
		return uuid.Nil, errors.New("not an image url")
	}
	return uuid.Parse(parts[1])
}

// resetArtistImage removes the current artwork and immediately tries to fetch a
// fresh one from the enabled image providers.
func (s *Server) resetArtistImage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)

	id, ok := idParam(r, "id")
	if !ok {
		s.errorPage(w, r, http.StatusBadRequest, "Invalid artist id")
		return
	}
	back := "/artist/" + itoa(id)

	artist, err := s.store.GetArtist(ctx, db.GetArtistOpts{ID: id})
	if err != nil || artist == nil {
		s.errorPage(w, r, http.StatusNotFound, "Artist not found")
		return
	}

	deleteOldImage(artist.Image)
	if err := s.store.UpdateArtist(ctx, db.UpdateArtistOpts{ID: id, ClearImage: true}); err != nil {
		l.Err(err).Msg("web: clear artist image")
		redirectWith(w, r, back, "err", "Could not remove the artwork")
		return
	}

	aliases := []string{artist.Name}
	if all, err := s.store.GetAllArtistAliases(ctx, id); err == nil && len(all) > 0 {
		aliases = utils.FlattenAliases(all)
	}

	imgURL, err := metasrc.GetArtistImage(ctx, metasrc.ArtistImageOpts{Aliases: aliases, MBID: artist.MbzID})
	if err != nil || imgURL == "" {
		l.Debug().AnErr("error", err).Msg("web: no new artist image found")
		redirectWith(w, r, back, "msg", "Artwork removed; no new image was found")
		return
	}

	if err := s.store.UpdateArtist(ctx, db.UpdateArtistOpts{ID: id, Image: uuid.New(), ImageSrc: imgURL}); err != nil {
		l.Err(err).Msg("web: save refreshed artist image")
		redirectWith(w, r, back, "err", "Could not save the new artwork")
		return
	}
	redirectWith(w, r, back, "msg", "Artwork refreshed")
}

// resetAlbumImage removes the current artwork and immediately tries to fetch a
// fresh one from the enabled image providers.
func (s *Server) resetAlbumImage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)

	id, ok := idParam(r, "id")
	if !ok {
		s.errorPage(w, r, http.StatusBadRequest, "Invalid album id")
		return
	}
	back := "/album/" + itoa(id)

	album, err := s.store.GetAlbum(ctx, db.GetAlbumOpts{ID: id})
	if err != nil || album == nil {
		s.errorPage(w, r, http.StatusNotFound, "Album not found")
		return
	}

	deleteOldImage(album.Image)
	if err := s.store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: id, ClearImage: true}); err != nil {
		l.Err(err).Msg("web: clear album image")
		redirectWith(w, r, back, "err", "Could not remove the artwork")
		return
	}

	artists := utils.FlattenSimpleArtistNames(album.Artists)
	if len(artists) == 0 {
		redirectWith(w, r, back, "msg", "Artwork removed; no new image was found")
		return
	}

	imgURL, err := metasrc.GetAlbumImage(ctx, metasrc.AlbumImageOpts{
		Artists:           artists,
		Album:             album.Title,
		ReleaseMbzID:      album.MbzID,
		ReleaseGroupMbzID: album.ReleaseGroupMbzID,
	})
	if err != nil || imgURL == "" {
		l.Debug().AnErr("error", err).Msg("web: no new album image found")
		redirectWith(w, r, back, "msg", "Artwork removed; no new image was found")
		return
	}

	if err := s.store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: id, Image: uuid.New(), ImageSrc: imgURL}); err != nil {
		l.Err(err).Msg("web: save refreshed album image")
		redirectWith(w, r, back, "err", "Could not save the new artwork")
		return
	}
	redirectWith(w, r, back, "msg", "Artwork refreshed")
}
