package images

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/thenktor/raigeki/queue"
)

// newSubsonicStub returns a client whose requests all end at a server that
// answers with the given search3 payload.
func newSubsonicStub(t *testing.T, payload string) *SubsonicClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"subsonic-response":{"status":"ok","searchResult3":{"album":`+payload+`}}}`)
	}))
	t.Cleanup(srv.Close)

	c := &SubsonicClient{
		url:          srv.URL,
		authParams:   "u=test&p=test",
		requestQueue: queue.NewRequestQueue(5, 5),
	}
	t.Cleanup(c.Shutdown)
	return c
}

// Navidrome answers with "Cage" while the listening history says "CAGE", and the
// comparison used to be case sensitive, so the cover was never requested.
// The title is checked as well since the ten hits can contain other albums of
// the same artist.
func TestSubsonicAlbumImageMatchesNameAndTitle(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		artist  string
		album   string
		want    string
	}{
		{
			name:    "artist differs in case",
			payload: `[{"name":"Darker Than Black","artist":"Cage","coverArt":"cover-match"}]`,
			artist:  "CAGE",
			album:   "Darker Than Black",
			want:    "cover-match",
		},
		{
			name: "title wins over the first artist hit",
			payload: `[{"name":"Something Else","artist":"Cage","coverArt":"cover-wrong"},` +
				`{"name":"Darker Than Black","artist":"Cage","coverArt":"cover-right"}]`,
			artist: "CAGE",
			album:  "Darker Than Black",
			want:   "cover-right",
		},
		{
			name:    "artist match without a title match is still used",
			payload: `[{"name":"Darker Than Black (Remastered)","artist":"Cage","coverArt":"cover-only"}]`,
			artist:  "CAGE",
			album:   "Darker Than Black",
			want:    "cover-only",
		},
		{
			name:    "other artists are ignored",
			payload: `[{"name":"Darker Than Black","artist":"Someone Else","coverArt":"cover-other"}]`,
			artist:  "CAGE",
			album:   "Darker Than Black",
			want:    "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			initProviders(t)
			c := newSubsonicStub(t, tc.payload)

			got, err := c.GetAlbumImage(context.Background(), nil, nil, tc.artist, tc.album)
			if err != nil {
				if tc.want == "" {
					return
				}
				t.Fatalf("GetAlbumImage: %v", err)
			}
			if tc.want == "" {
				t.Fatalf("cover art = %q, want no match", got)
			}
			if !strings.Contains(got, "id="+tc.want) {
				t.Fatalf("cover art = %q, want the id %q", got, tc.want)
			}
		})
	}
}

// Without a hit for the release ID the client retries with the release group:
// a music server often holds a different release of the same album.
func TestSubsonicAlbumImageFallsBackToReleaseGroup(t *testing.T) {
	initProviders(t)

	releaseID := "11111111-1111-1111-1111-111111111111"
	groupID := "22222222-2222-2222-2222-222222222222"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") == groupID {
			io.WriteString(w, `{"subsonic-response":{"status":"ok","searchResult3":{"album":[`+
				`{"name":"Darker Than Black","artist":"Cage","coverArt":"cover-from-group"}]}}}`)
			return
		}
		io.WriteString(w, `{"subsonic-response":{"status":"ok","searchResult3":{"album":[]}}}`)
	}))
	defer srv.Close()

	c := &SubsonicClient{
		url:          srv.URL,
		authParams:   "apiKey=test",
		requestQueue: queue.NewRequestQueue(5, 5),
	}
	defer c.Shutdown()

	release := uuid.MustParse(releaseID)
	group := uuid.MustParse(groupID)
	got, err := c.GetAlbumImage(context.Background(), &release, &group, "CAGE", "Darker Than Black")
	if err != nil {
		t.Fatalf("GetAlbumImage: %v", err)
	}
	if !strings.Contains(got, "id=cover-from-group") {
		t.Fatalf("cover art = %q, want the cover of the release group hit", got)
	}
}

// newSubsonicArtistStub answers every search with the given artist list.
func newSubsonicArtistStub(t *testing.T, payload string) *SubsonicClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"subsonic-response":{"status":"ok","searchResult3":{"artist":`+payload+`}}}`)
	}))
	t.Cleanup(srv.Close)

	c := &SubsonicClient{
		url:          srv.URL,
		authParams:   "u=test&p=test",
		requestQueue: queue.NewRequestQueue(5, 5),
	}
	t.Cleanup(c.Shutdown)
	return c
}

// The search matches loosely — a query for "Nirvana" also finds "Nirvana UK" — so
// the answer is compared instead of trusted: a neighbouring band must not keep an
// artist alive that the server does not have.
func TestSubsonicKnowsArtistComparesNames(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    bool
	}{
		{"exact", `[{"name":"Nirvana"}]`, true},
		{"other case", `[{"name":"NIRVANA"}]`, true},
		{"surrounding space", `[{"name":" Nirvana "}]`, true},
		{"another band", `[{"name":"Nirvana UK"}]`, false},
		{"only a prefix", `[{"name":"Nirvan"}]`, false},
		{"nothing", `[]`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newSubsonicArtistStub(t, tc.payload)
			got, err := c.KnowsArtist(context.Background(), "Nirvana")
			if err != nil {
				t.Fatalf("KnowsArtist: %v", err)
			}
			if got != tc.want {
				t.Fatalf("KnowsArtist = %v, want %v", got, tc.want)
			}
		})
	}
}
