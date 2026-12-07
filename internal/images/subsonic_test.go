package images

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

			got, err := c.GetAlbumImage(context.Background(), nil, tc.artist, tc.album)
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
