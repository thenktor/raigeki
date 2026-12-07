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

// The name-based album lookup walks the search hits until the artist matches.
// It used to return the cover of the first hit, so a query with several albums
// could cache the artwork of a different release.
func TestSubsonicAlbumImageUsesTheMatchingHit(t *testing.T) {
	initProviders(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"subsonic-response":{"status":"ok","searchResult3":{"album":[`+
			`{"coverArt":"cover-other","artist":"Someone Else"},`+
			`{"coverArt":"cover-match","artist":"Drifter"}]}}}`)
	}))
	defer srv.Close()

	c := &SubsonicClient{
		url:          srv.URL,
		authParams:   "u=test&p=test",
		requestQueue: queue.NewRequestQueue(5, 5),
	}
	defer c.Shutdown()

	got, err := c.GetAlbumImage(context.Background(), nil, "Drifter", "Fate Is Calling")
	if err != nil {
		t.Fatalf("GetAlbumImage: %v", err)
	}
	if !strings.Contains(got, "id=cover-match") {
		t.Fatalf("cover art = %q, want the id of the matching hit (cover-match)", got)
	}
	if strings.Contains(got, "cover-other") {
		t.Fatalf("cover art = %q, used the cover of the first hit", got)
	}
}
