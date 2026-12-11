package web

import (
	"net/http"
	"strings"

	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/logger"
)

type searchResult struct {
	Kind        string
	Title       string
	Subtitle    string
	Image       string
	Placeholder string
	URL         string
}

// nowPlayingFragment refreshes the card on the home page. Playback can start
// and end between two page loads, so the card is asked for again every few
// seconds instead of being frozen into the page.
func (s *Server) nowPlayingFragment(w http.ResponseWriter, r *http.Request) {
	track, playing := catalog.NowPlaying(r.Context(), s.store)
	if !playing {
		s.renderFragment(w, "nowPlayingCard", nil)
		return
	}
	s.renderFragment(w, "nowPlayingCard", newNowPlayingView(track))
}

// searchFragment powers the sidebar search box.
func (s *Server) searchFragment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 {
		return
	}

	results := make([]searchResult, 0, 15)

	if artists, err := s.store.SearchArtists(ctx, q); err == nil {
		for _, a := range artists {
			results = append(results, searchResult{Kind: "Artist", Title: a.Name, Image: imageURL(a.Image), Placeholder: "artist", URL: "/artist/" + itoa(a.ID)})
		}
	} else {
		l.Err(err).Msg("web: search artists")
	}
	if albums, err := s.store.SearchAlbums(ctx, q); err == nil {
		for _, a := range albums {
			results = append(results, searchResult{Kind: "Album", Title: a.Title, Subtitle: artistNames(a.Artists), Image: imageURL(a.Image), Placeholder: "disc", URL: "/album/" + itoa(a.ID)})
		}
	} else {
		l.Err(err).Msg("web: search albums")
	}
	if tracks, err := s.store.SearchTracks(ctx, q); err == nil {
		for _, t := range tracks {
			results = append(results, searchResult{Kind: "Track", Title: t.Title, Subtitle: artistNames(t.Artists), Image: imageURL(t.Image), Placeholder: "disc", URL: "/track/" + itoa(t.ID)})
		}
	} else {
		l.Err(err).Msg("web: search tracks")
	}

	if len(results) > 15 {
		results = results[:15]
	}

	s.renderFragment(w, "searchResults", struct {
		Query   string
		Results []searchResult
	}{q, results})
}
