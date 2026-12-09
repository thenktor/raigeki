package images

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/queue"
)

type SubsonicClient struct {
	url          string
	userAgent    string
	authParams   string
	requestQueue *queue.RequestQueue
}

type SubsonicAlbumResponse struct {
	SubsonicResponse struct {
		Status        string `json:"status"`
		SearchResult3 struct {
			Album []struct {
				CoverArt string `json:"coverArt"`
				Name     string `json:"name"`
				Artist   string `json:"artist"`
				MBID     string `json:"musicBrainzId"`
			} `json:"album"`
		} `json:"searchResult3"`
	} `json:"subsonic-response"`
}

type SubsonicArtistResponse struct {
	SubsonicResponse struct {
		Status        string `json:"status"`
		SearchResult3 struct {
			Artist []struct {
				ArtistImageUrl string `json:"artistImageUrl"`
			} `json:"artist"`
		} `json:"searchResult3"`
	} `json:"subsonic-response"`
}

// SubsonicArtistListResponse is the answer to a search that asks for artist names
// only, which is what KnowsArtist needs.
type SubsonicArtistListResponse struct {
	SubsonicResponse struct {
		Status        string `json:"status"`
		SearchResult3 struct {
			Artist []struct {
				Name string `json:"name"`
			} `json:"artist"`
		} `json:"searchResult3"`
	} `json:"subsonic-response"`
}

const (
	subsonicAlbumSearchFmtStr  = "/rest/search3?%s&f=json&query=%s&v=1.13.0&c=raigeki&artistCount=0&songCount=0&albumCount=10"
	subsonicArtistSearchFmtStr = "/rest/search3?%s&f=json&query=%s&v=1.13.0&c=raigeki&artistCount=1&songCount=0&albumCount=0"
	// A name search asks for more than one artist: the server matches loosely, so
	// the answer has to be compared, not trusted.
	subsonicArtistListFmtStr = "/rest/search3?%s&f=json&query=%s&v=1.13.0&c=raigeki&artistCount=20&songCount=0&albumCount=0"
	subsonicCoverArtFmtStr   = "/rest/getCoverArt?%s&id=%s&v=1.13.0&c=raigeki"
)

// Shutdown stops the client's request queue. It is safe to call on a client
// that was never initialised.
func (c *SubsonicClient) Shutdown() {
	if c == nil || c.requestQueue == nil {
		return
	}
	c.requestQueue.Shutdown()
}

func NewSubsonicClient() *SubsonicClient {
	ret := new(SubsonicClient)
	ret.url = cfg.SubsonicUrl()
	ret.userAgent = cfg.UserAgent()
	ret.authParams = cfg.SubsonicParams()
	// The music server is the instance owner's own machine: the default is 25
	// requests per second, configurable, and the queue is shared by artwork and
	// duration lookups.
	rps := cfg.SubsonicRateLimit()
	ret.requestQueue = queue.NewRequestQueue(rps, int(math.Ceil(rps)))
	return ret
}

// KnowsArtist asks the music server whether it has an artist under exactly that
// name. The search matches loosely — a query for "Nirvana" also finds "Nirvana
// UK" — so the names in the answer are compared before the artist counts as
// known: a wrong hit must not keep an artist alive.
func (c *SubsonicClient) KnowsArtist(ctx context.Context, name string) (bool, error) {
	resp := new(SubsonicArtistListResponse)
	if err := c.getEntity(ctx, fmt.Sprintf(subsonicArtistListFmtStr, c.authParams, url.QueryEscape(name)), resp); err != nil {
		return false, err
	}
	if resp.SubsonicResponse.Status != "ok" {
		return false, fmt.Errorf("KnowsArtist: the music server answered %q", resp.SubsonicResponse.Status)
	}
	want := strings.TrimSpace(name)
	for _, a := range resp.SubsonicResponse.SearchResult3.Artist {
		if strings.EqualFold(strings.TrimSpace(a.Name), want) {
			return true, nil
		}
	}
	return false, nil
}

func (c *SubsonicClient) queue(ctx context.Context, req *http.Request) ([]byte, error) {
	l := logger.FromContext(ctx)
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resultChan := c.requestQueue.Enqueue(func(client *http.Client, done chan<- queue.RequestResult) {
		resp, err := client.Do(req)
		if err != nil {
			l.Debug().Err(err).Str("url", req.RequestURI).Msg("Failed to contact ImageSrc")
			done <- queue.RequestResult{Err: err}
			return
		} else if resp.StatusCode >= 300 || resp.StatusCode < 200 {
			err = fmt.Errorf("received non-ok status from Subsonic: %s", resp.Status)
			done <- queue.RequestResult{Body: nil, Err: err}
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(resp.Body)
		done <- queue.RequestResult{Body: body, Err: err}
	})

	result := <-resultChan
	return result.Body, result.Err
}

func (c *SubsonicClient) getEntity(ctx context.Context, endpoint string, result any) error {
	l := logger.FromContext(ctx)
	url := c.url + endpoint
	l.Debug().Msgf("Sending request to ImageSrc: GET %s", url)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("getEntity: %w", err)
	}
	l.Debug().Msg("Adding ImageSrc request to queue")
	body, err := c.queue(ctx, req)
	if err != nil {
		l.Err(err).Msg("Subsonic request failed")
		return fmt.Errorf("getEntity: %w", err)
	}

	err = json.Unmarshal(body, result)
	if err != nil {
		l.Err(err).Msg("Failed to unmarshal Subsonic response")
		return fmt.Errorf("getEntity: %w", err)
	}

	return nil
}

// GetAlbumImage looks for the cover of an album. It first searches by the
// MusicBrainz release ID, then by the release group: a server often knows a
// different release of the same album (remaster, other pressing), and Navidrome
// resolves release group IDs as well. Without any ID, or when both searches
// come up empty, it falls back to the album title and artist name.
func (c *SubsonicClient) GetAlbumImage(ctx context.Context, mbid, rgMbzID *uuid.UUID, artist, album string) (string, error) {
	l := logger.FromContext(ctx)
	resp := new(SubsonicAlbumResponse)
	l.Debug().Msgf("Finding album image for %s from artist %s", album, artist)
	// first try the release mbid, then the release group, because the server may
	// hold another release of the same album
	for _, id := range []*uuid.UUID{mbid, rgMbzID} {
		if id == nil || *id == uuid.Nil {
			continue
		}
		l.Debug().Str("mbid", id.String()).Msg("Searching album image by MBID")
		resp = new(SubsonicAlbumResponse)
		err := c.getEntity(ctx, fmt.Sprintf(subsonicAlbumSearchFmtStr, c.authParams, url.QueryEscape(id.String())), resp)
		if err != nil {
			return "", fmt.Errorf("GetAlbumImage: %v", err)
		}
		l.Debug().Any("subsonic_response", resp).Msg("")
		if len(resp.SubsonicResponse.SearchResult3.Album) >= 1 {
			return c.coverArtURL(resp.SubsonicResponse.SearchResult3.Album[0].CoverArt), nil
		}
	}
	// else do artist match
	l.Debug().Str("title", album).Str("artist", artist).Msg("Searching album image by title and artist")
	err := c.getEntity(ctx, fmt.Sprintf(subsonicAlbumSearchFmtStr, c.authParams, url.QueryEscape(album)), resp)
	if err != nil {
		return "", fmt.Errorf("GetAlbumImage: %v", err)
	}
	l.Debug().Any("subsonic_response", resp).Msg("")
	if len(resp.SubsonicResponse.SearchResult3.Album) < 1 {
		return "", fmt.Errorf("GetAlbumImage: failed to get album art from subsonic")
	}
	// Prefer a hit that matches the title as well, because the ten results can
	// contain other albums of the same artist. A pure artist match is still
	// accepted as a fallback, the titles on both sides are spelled differently
	// often enough.
	fallback := ""
	for _, hit := range resp.SubsonicResponse.SearchResult3.Album {
		if !sameName(hit.Artist, artist) || hit.CoverArt == "" {
			continue
		}
		if sameName(hit.Name, album) {
			return c.coverArtURL(hit.CoverArt), nil
		}
		if fallback == "" {
			fallback = hit.CoverArt
		}
	}
	if fallback != "" {
		return c.coverArtURL(fallback), nil
	}
	return "", fmt.Errorf("GetAlbumImage: failed to get album art from subsonic")
}

// coverArtURL builds the download URL of a cover art id, including the auth
// parameters of this client.
func (c *SubsonicClient) coverArtURL(id string) string {
	return cfg.SubsonicUrl() + fmt.Sprintf(subsonicCoverArtFmtStr, c.authParams, url.QueryEscape(id))
}

// sameName compares two names the way a music server reports them. Surrounding
// whitespace and case differences are common ("Cage" versus "CAGE" in the
// listening history) and must not decide whether an image is found.
func sameName(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	return a != "" && b != "" && strings.EqualFold(a, b)
}

func (c *SubsonicClient) GetArtistImage(ctx context.Context, mbid *uuid.UUID, artist string) (string, error) {
	l := logger.FromContext(ctx)
	resp := new(SubsonicArtistResponse)
	l.Debug().Msgf("Finding artist image for %s", artist)
	// first try mbid search
	if mbid != nil {
		l.Debug().Str("mbid", mbid.String()).Msg("Searching artist image by MBID")
		err := c.getEntity(ctx, fmt.Sprintf(subsonicArtistSearchFmtStr, c.authParams, url.QueryEscape(mbid.String())), resp)
		if err != nil {
			return "", fmt.Errorf("GetArtistImage: %v", err)
		}
		l.Debug().Any("subsonic_response", resp).Msg("")
		if len(resp.SubsonicResponse.SearchResult3.Artist) < 1 || resp.SubsonicResponse.SearchResult3.Artist[0].ArtistImageUrl == "" {
			return "", fmt.Errorf("GetArtistImage: failed to get artist art")
		}
		// Subsonic seems to have a tendency to return an artist image even though the url is a 404
		if err = ValidateImageURL(resp.SubsonicResponse.SearchResult3.Artist[0].ArtistImageUrl); err != nil {
			return "", fmt.Errorf("GetArtistImage: failed to get validate image url")
		}
	}
	l.Debug().Str("artist", artist).Msg("Searching artist image by name")
	err := c.getEntity(ctx, fmt.Sprintf(subsonicArtistSearchFmtStr, c.authParams, url.QueryEscape(artist)), resp)
	if err != nil {
		return "", fmt.Errorf("GetArtistImage: %v", err)
	}
	l.Debug().Any("subsonic_response", resp).Msg("")
	if len(resp.SubsonicResponse.SearchResult3.Artist) < 1 || resp.SubsonicResponse.SearchResult3.Artist[0].ArtistImageUrl == "" {
		return "", fmt.Errorf("GetArtistImage: failed to get artist art")
	}
	// Subsonic seems to have a tendency to return an artist image even though the url is a 404
	if err = ValidateImageURL(resp.SubsonicResponse.SearchResult3.Artist[0].ArtistImageUrl); err != nil {
		return "", fmt.Errorf("GetArtistImage: failed to get validate image url")
	}
	return resp.SubsonicResponse.SearchResult3.Artist[0].ArtistImageUrl, nil
}
