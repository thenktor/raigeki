package web

import (
	"net/http"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
)

type metaPair struct {
	Label string
	Value string
	// URL turns the value into a link (e.g. the MusicBrainz entity page).
	URL string
	// Mono shows the value in the monospace face: an ID, a duration, a count.
	Mono bool
	// Title is the hover text of the link. A shortened ID lives here in full,
	// so the value on the page can stay short without hiding the ID.
	Title string
}

type mediaPage struct {
	base
	Kind  string
	ID    int32
	Title string
	// Artists is the subtitle under the title, each name linked to its page.
	Artists      []artistLink
	Image        string
	Placeholder  string
	ListenCount  int64
	TimeListened int64
	FirstListen  int64
	AllTimeRank  int64
	Aliases      []models.Alias
	Meta         []metaPair
	TopAlbums    *itemList
	TopTracks    *itemList
	LastPlayed   *listenList

	// album/track specific; on a track page the album is the second line of
	// the header, linked and marked with the disc icon
	AlbumID    int32
	AlbumTitle string

	// CanEdit enables the artwork forms; UploadURL/ResetURL are their actions.
	CanEdit   bool
	UploadURL string
	ResetURL  string
	Message   string
	Error     string
}

func (s *Server) artistPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	loc := tz(r)

	id, ok := idParam(r, "id")
	if !ok {
		s.errorPage(w, r, http.StatusBadRequest, "Invalid artist id")
		return
	}
	artist, err := s.store.GetArtist(ctx, db.GetArtistOpts{ID: id})
	if err != nil || artist == nil {
		l.Err(err).Msg("web: get artist")
		s.errorPage(w, r, http.StatusNotFound, "Artist not found")
		return
	}

	page := mediaPage{
		base:         s.newBase(r, artist.Name+" - Raigeki", "home"),
		CanEdit:      canEdit(r),
		UploadURL:    "/private/artist/" + itoa(id) + "/image",
		ResetURL:     "/private/artist/" + itoa(id) + "/image/reset",
		Message:      r.URL.Query().Get("msg"),
		Error:        r.URL.Query().Get("err"),
		Kind:         "artist",
		ID:           artist.ID,
		Title:        artist.Name,
		Image:        imageURL(artist.Image),
		Placeholder:  "artist",
		ListenCount:  artist.ListenCount,
		TimeListened: artist.TimeListened,
		FirstListen:  artist.FirstListen,
		AllTimeRank:  artist.AllTimeRank,
	}
	if al, err := s.store.GetAllArtistAliases(ctx, id); err == nil {
		page.Aliases = al
	}
	if artist.MbzID != nil {
		page.Meta = append(page.Meta, metaPair{
			Label: "MusicBrainz",
			Value: fmtShortID(artist.MbzID.String()),
			Title: artist.MbzID.String(),
			Mono:  true,
			URL:   "https://musicbrainz.org/artist/" + artist.MbzID.String(),
		})
	}

	tf := db.Timeframe{Period: db.PeriodAllTime, Timezone: loc}
	page.TopAlbums = newItemList("artist-albums", "Top Albums", "")
	if res, err := s.store.GetTopAlbumsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: tf, ArtistID: int(id)}); err == nil {
		page.TopAlbums.Items = albumRows(res.Items)
	}
	page.TopAlbums.finish()
	page.TopTracks = newItemList("artist-tracks", "Top Tracks", "")
	if res, err := s.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: tf, ArtistID: int(id)}); err == nil {
		page.TopTracks.Items = trackRows(res.Items)
	}
	page.TopTracks.finish()
	lastPage := pageFromQuery(r)
	lastList, lastTotal := s.lastPlayed(ctx, loc, db.GetItemsOpts{
		Page: lastPage, Limit: itemsPerPage, Timeframe: tf, ArtistID: int(id),
	})
	lastList.Pager = newPager(r, lastPage, itemsPerPage, lastTotal)
	page.LastPlayed = lastList

	s.renderPage(w, r, "media", "mediaBody", page)
}

func (s *Server) albumPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	loc := tz(r)

	id, ok := idParam(r, "id")
	if !ok {
		s.errorPage(w, r, http.StatusBadRequest, "Invalid album id")
		return
	}
	album, err := s.store.GetAlbum(ctx, db.GetAlbumOpts{ID: id})
	if err != nil || album == nil {
		l.Err(err).Msg("web: get album")
		s.errorPage(w, r, http.StatusNotFound, "Album not found")
		return
	}

	page := mediaPage{
		base:         s.newBase(r, album.Title+" - Raigeki", "home"),
		CanEdit:      canEdit(r),
		UploadURL:    "/private/album/" + itoa(id) + "/image",
		ResetURL:     "/private/album/" + itoa(id) + "/image/reset",
		Message:      r.URL.Query().Get("msg"),
		Error:        r.URL.Query().Get("err"),
		Kind:         "album",
		ID:           album.ID,
		Title:        album.Title,
		Artists:      artistLinks(album.Artists),
		Image:        imageURL(album.Image),
		Placeholder:  "disc",
		ListenCount:  album.ListenCount,
		TimeListened: album.TimeListened,
		FirstListen:  album.FirstListen,
		AllTimeRank:  album.AllTimeRank,
	}
	if album.MbzID != nil {
		page.Meta = append(page.Meta, metaPair{
			Label: "MusicBrainz release",
			Value: fmtShortID(album.MbzID.String()),
			Title: album.MbzID.String(),
			Mono:  true,
			URL:   "https://musicbrainz.org/release/" + album.MbzID.String(),
		})
	}
	if album.ReleaseGroupMbzID != nil {
		page.Meta = append(page.Meta, metaPair{
			Label: "MusicBrainz release group",
			Value: fmtShortID(album.ReleaseGroupMbzID.String()),
			Title: album.ReleaseGroupMbzID.String(),
			Mono:  true,
			URL:   "https://musicbrainz.org/release-group/" + album.ReleaseGroupMbzID.String(),
		})
	}
	if album.VariousArtists {
		page.Meta = append(page.Meta, metaPair{Label: "Various artists", Value: "Yes"})
	}
	if al, err := s.store.GetAllAlbumAliases(ctx, id); err == nil {
		page.Aliases = al
	}

	tf := db.Timeframe{Period: db.PeriodAllTime, Timezone: loc}
	page.TopTracks = newItemList("album-tracks", "Tracks", "")
	if res, err := s.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 25, Timeframe: tf, AlbumID: int(id)}); err == nil {
		page.TopTracks.Items = trackRows(res.Items)
	}
	page.TopTracks.finish()
	lastPage := pageFromQuery(r)
	lastList, lastTotal := s.lastPlayed(ctx, loc, db.GetItemsOpts{
		Page: lastPage, Limit: itemsPerPage, Timeframe: tf, AlbumID: int(id),
	})
	lastList.Pager = newPager(r, lastPage, itemsPerPage, lastTotal)
	page.LastPlayed = lastList

	s.renderPage(w, r, "media", "mediaBody", page)
}

func (s *Server) trackPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	loc := tz(r)

	id, ok := idParam(r, "id")
	if !ok {
		s.errorPage(w, r, http.StatusBadRequest, "Invalid track id")
		return
	}
	track, err := s.store.GetTrack(ctx, db.GetTrackOpts{ID: id})
	if err != nil || track == nil {
		l.Err(err).Msg("web: get track")
		s.errorPage(w, r, http.StatusNotFound, "Track not found")
		return
	}

	page := mediaPage{
		base:         s.newBase(r, track.Title+" - Raigeki", "home"),
		Kind:         "track",
		ID:           track.ID,
		Title:        track.Title,
		Artists:      artistLinks(track.Artists),
		Image:        imageURL(track.Image),
		Placeholder:  "disc",
		ListenCount:  track.ListenCount,
		TimeListened: track.TimeListened,
		FirstListen:  track.FirstListen,
		AllTimeRank:  track.AllTimeRank,
		AlbumID:      track.AlbumID,
	}
	if track.MbzID != nil {
		page.Meta = append(page.Meta, metaPair{
			Label: "MusicBrainz",
			Value: fmtShortID(track.MbzID.String()),
			Title: track.MbzID.String(),
			Mono:  true,
			URL:   "https://musicbrainz.org/recording/" + track.MbzID.String(),
		})
	}
	if track.Duration > 0 {
		page.Meta = append(page.Meta, metaPair{Label: "Duration", Value: fmtTrackLength(int64(track.Duration)), Mono: true})
	}
	if al, err := s.store.GetAllTrackAliases(ctx, id); err == nil {
		page.Aliases = al
	}
	if track.AlbumID > 0 {
		if album, err := s.store.GetAlbum(ctx, db.GetAlbumOpts{ID: track.AlbumID}); err == nil && album != nil {
			page.AlbumTitle = album.Title
		}
	}

	tf := db.Timeframe{Period: db.PeriodAllTime, Timezone: loc}
	lastPage := pageFromQuery(r)
	lastList, lastTotal := s.lastPlayed(ctx, loc, db.GetItemsOpts{
		Page: lastPage, Limit: itemsPerPage, Timeframe: tf, TrackID: int(id),
	})
	lastList.Pager = newPager(r, lastPage, itemsPerPage, lastTotal)
	page.LastPlayed = lastList

	s.renderPage(w, r, "media", "mediaBody", page)
}
