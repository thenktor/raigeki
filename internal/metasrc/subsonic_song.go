package metasrc

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/logger"
)

// Song is what a music server knows about one file of its library.
type Song struct {
	Artist   string `json:"artist"`
	Title    string `json:"title"`
	Album    string `json:"album"`
	Duration int32  `json:"duration"`
	MBID     string `json:"musicBrainzId"`
}

type subsonicSongResponse struct {
	SubsonicResponse struct {
		Status string `json:"status"`
		Error  struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		SearchResult3 struct {
			Song []Song `json:"song"`
		} `json:"searchResult3"`
	} `json:"subsonic-response"`
}

// subsonicSongSearchFmtStr asks for songs: songCount is what makes search3 return
// them at all, the image lookups in this package set it to 0 on purpose.
const subsonicSongSearchFmtStr = "/rest/search3?%s&f=json&v=1.16.1&c=raigeki&artistCount=0&albumCount=0&songCount=10&query=%s"

// SearchSongs runs a free-text search on the server and returns the songs it
// found. Navidrome matches the query against title, artist and album, and it
// matches a MusicBrainz ID exactly — which is what makes it usable for both.
func SearchSongs(ctx context.Context, query string) ([]Song, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("SearchSongs: empty query")
	}
	if !imgsrc.subsonicEnabled {
		return nil, fmt.Errorf("SearchSongs: subsonic is not configured")
	}
	l := logger.FromContext(ctx)
	resp := new(subsonicSongResponse)
	// the client carries the auth parameters of the instance
	endpoint := fmt.Sprintf(subsonicSongSearchFmtStr, imgsrc.subsonicC.authParams, url.QueryEscape(query))
	if err := imgsrc.subsonicC.getEntity(ctx, endpoint, resp); err != nil {
		return nil, fmt.Errorf("SearchSongs: %w", err)
	}
	// A failed status is an answer without songs, and it used to look like one: a
	// server whose search is switched off, or one that rejects the key, returned "no
	// hit" for every track of the library. A response without a status passes, which
	// is what a server that says nothing sends.
	if status := resp.SubsonicResponse.Status; status != "" && status != "ok" {
		return nil, fmt.Errorf("SearchSongs: the server answered %q (%d: %s)",
			status, resp.SubsonicResponse.Error.Code, resp.SubsonicResponse.Error.Message)
	}
	l.Debug().Str("query", query).Int("songs", len(resp.SubsonicResponse.SearchResult3.Song)).
		Msg("SearchSongs: got songs from the music server (Subsonic API)")
	return resp.SubsonicResponse.SearchResult3.Song, nil
}

// SongByMBID asks the server for the recording ID. The ID is matched exactly — a
// query with a wrong digit returns nothing — so a hit can be trusted without
// comparing titles.
func SongByMBID(ctx context.Context, mbid uuid.UUID) (Song, bool, error) {
	if mbid == uuid.Nil {
		return Song{}, false, nil
	}
	songs, err := SearchSongs(ctx, mbid.String())
	if err != nil {
		return Song{}, false, err
	}
	for _, s := range songs {
		if strings.EqualFold(strings.TrimSpace(s.MBID), mbid.String()) {
			return s, true, nil
		}
	}
	return Song{}, false, nil
}

// SongDurationByMBID is the same lookup for the length only.
func SongDurationByMBID(ctx context.Context, mbid uuid.UUID) (int32, bool, error) {
	song, ok, err := SongByMBID(ctx, mbid)
	if err != nil || !ok || song.Duration <= 0 {
		return 0, false, err
	}
	return song.Duration, true, nil
}

// SongDurationByTitle looks the track up by title and artist, with the album as
// the tie-breaker. It answers only when exactly one candidate is left:
//
//   - the title has to match exactly, otherwise a search for "Assassin" returns
//     the song of a band with that name instead of the one that was meant,
//   - the artist has to match exactly, for the same reason,
//   - several remain: the album decides,
//   - still several: none of them, rather than a guess.
func SongDurationByTitle(ctx context.Context, title, artist, album string) (int32, bool, error) {
	song, ok, err := SongByTitle(ctx, title, artist, album)
	if err != nil || !ok || song.Duration <= 0 {
		return 0, false, err
	}
	return song.Duration, true, nil
}

// SongByTitle is the lookup by title and artist, with the album as tie-breaker. It
// answers with the whole song, so the caller can take the name of its album as
// well as its length.
func SongByTitle(ctx context.Context, title, artist, album string) (Song, bool, error) {
	// An empty title is no query, not a failed one: SearchSongs rejects it with an
	// error, which the duration backfill counts against the server — ten of them
	// and a healthy server is dropped. Answer no hit here, the caller falls through.
	if strings.TrimSpace(title) == "" {
		return Song{}, false, nil
	}
	songs, err := SearchSongs(ctx, title)
	if err != nil {
		return Song{}, false, err
	}
	var candidates []Song
	for _, s := range songs {
		if sameName(s.Title, title) && sameName(s.Artist, artist) {
			candidates = append(candidates, s)
		}
	}
	if len(candidates) == 0 {
		return Song{}, false, nil
	}
	if len(candidates) > 1 && album != "" {
		var byAlbum []Song
		for _, s := range candidates {
			if sameName(s.Album, album) {
				byAlbum = append(byAlbum, s)
			}
		}
		if len(byAlbum) > 0 {
			candidates = byAlbum
		}
	}
	if len(candidates) > 1 {
		// A compilation and the album it came from often hold the same song.
		// Without a criterion left, several answers mean no answer.
		l := logger.FromContext(ctx)
		l.Debug().Str("title", title).Str("artist", artist).Str("album", album).
			Int("candidates", len(candidates)).
			Msg("SongByTitle: more than one song matches, skipping")
		return Song{}, false, nil
	}
	return candidates[0], true, nil
}
