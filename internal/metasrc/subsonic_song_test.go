package metasrc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/queue"
)

// withSongs points the Subsonic client at a server that answers every search with
// the given songs, the way Navidrome answers search3.
func withSongs(t *testing.T, songs []Song) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"subsonic-response": map[string]any{
				"status": "ok",
				"searchResult3": map[string]any{
					"song": songs,
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(srv.Close)

	oldEnabled, oldC := imgsrc.subsonicEnabled, imgsrc.subsonicC
	imgsrc.subsonicEnabled = true
	imgsrc.subsonicC = &SubsonicClient{url: srv.URL, authParams: "u=test", requestQueue: queue.NewRequestQueue(5, 5)}
	t.Cleanup(func() {
		imgsrc.subsonicEnabled, imgsrc.subsonicC = oldEnabled, oldC
	})
}

func TestSongDurationByTitle(t *testing.T) {
	ctx := context.Background()

	t.Run("exact title and artist", func(t *testing.T) {
		withSongs(t, []Song{{Artist: "Gamma Ray", Title: "Somewhere Out In Space", Album: "Somewhere Out In Space", Duration: 327}})
		d, ok, err := SongDurationByTitle(ctx, "Somewhere Out In Space", "Gamma Ray", "Somewhere Out In Space")
		if err != nil || !ok || d != 327 {
			t.Fatalf("got %d, %v, %v", d, ok, err)
		}
	})

	// A search for a title alone returns songs of other bands that happen to use
	// the same title: 3 of 120 in a sample of the real listening history.
	t.Run("wrong artist is not a hit", func(t *testing.T) {
		withSongs(t, []Song{{Artist: "Assassin", Title: "Assassin", Album: "Assassin", Duration: 260}})
		if _, ok, _ := SongDurationByTitle(ctx, "Assassin", "Dawnrider", ""); ok {
			t.Fatal("a song of another artist was accepted")
		}
	})

	t.Run("album decides between two", func(t *testing.T) {
		withSongs(t, []Song{
			{Artist: "Gamma Ray", Title: "New World Order", Album: "No World Order", Duration: 300},
			{Artist: "Gamma Ray", Title: "New World Order", Album: "Skeletons in the Closet", Duration: 502},
		})
		d, ok, _ := SongDurationByTitle(ctx, "New World Order", "Gamma Ray", "No World Order")
		if !ok || d != 300 {
			t.Fatalf("got %d, %v, want 300", d, ok)
		}
	})

	t.Run("two without a criterion are skipped", func(t *testing.T) {
		withSongs(t, []Song{
			{Artist: "Gamma Ray", Title: "The Heart of the Unicorn", Album: "No World Order", Duration: 286},
			{Artist: "Gamma Ray", Title: "The Heart of the Unicorn", Album: "Live in Montreal", Duration: 287},
		})
		if _, ok, _ := SongDurationByTitle(ctx, "The Heart of the Unicorn", "Gamma Ray", "New World Order"); ok {
			t.Fatal("two candidates without a criterion: nothing may be picked")
		}
	})

	t.Run("case and spaces do not matter", func(t *testing.T) {
		withSongs(t, []Song{{Artist: " cage ", Title: "CAGE", Album: "x", Duration: 200}})
		if d, ok, _ := SongDurationByTitle(ctx, "cage", "Cage", ""); !ok || d != 200 {
			t.Fatalf("got %d, %v", d, ok)
		}
	})
}

func TestSongDurationByMBID(t *testing.T) {
	ctx := context.Background()
	mbid := uuid.MustParse("9051781b-b0b1-436e-af34-48585b67926a")

	t.Run("exact match", func(t *testing.T) {
		withSongs(t, []Song{{Artist: "Savatage", Title: "Watching You Fall", Duration: 246, MBID: mbid.String()}})
		d, ok, err := SongDurationByMBID(ctx, mbid)
		if err != nil || !ok || d != 246 {
			t.Fatalf("got %d, %v, %v", d, ok, err)
		}
	})

	t.Run("another recording is not a hit", func(t *testing.T) {
		withSongs(t, []Song{{Artist: "Savatage", Title: "Watching You Fall", Duration: 246, MBID: uuid.New().String()}})
		if _, ok, _ := SongDurationByMBID(ctx, mbid); ok {
			t.Fatal("a song with a different MBID was accepted")
		}
	})

	t.Run("no mbid asks nothing", func(t *testing.T) {
		if _, ok, err := SongDurationByMBID(ctx, uuid.Nil); ok || err != nil {
			t.Fatalf("got %v, %v", ok, err)
		}
	})
}

// The album name comes from the same lookup as the duration: the server knows which
// album its file belongs to, which is what saves an album that an import named after
// its track.
func TestSongByTitleReturnsTheAlbum(t *testing.T) {
	withSongs(t, []Song{{Artist: "Radiohead", Title: "Creep", Album: "Pablo Honey", Duration: 238}})
	song, ok, err := SongByTitle(context.Background(), "Creep", "Radiohead", "Creep")
	if err != nil || !ok {
		t.Fatalf("got %v, %v", ok, err)
	}
	if song.Album != "Pablo Honey" {
		t.Fatalf("album = %q, want Pablo Honey", song.Album)
	}
}

func TestSongByMBIDReturnsTheSong(t *testing.T) {
	mbid := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	withSongs(t, []Song{{Artist: "A", Title: "B", Album: "C", Duration: 100, MBID: mbid.String()}})
	song, ok, err := SongByMBID(context.Background(), mbid)
	if err != nil || !ok {
		t.Fatalf("got %v, %v", ok, err)
	}
	if song.Album != "C" || song.Duration != 100 {
		t.Fatalf("song = %+v", song)
	}
}

// A server that answers with a failed status is an error, not an empty result: its
// search can be switched off or its key rejected, and "no hit" for every track of the
// library is the wrong reading of that.
func TestSearchSongsReportsAFailedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"subsonic-response": map[string]any{
				"status": "failed",
				"error":  map[string]any{"code": 40, "message": "wrong username or password"},
			},
		})
	}))
	t.Cleanup(srv.Close)

	oldEnabled, oldC := imgsrc.subsonicEnabled, imgsrc.subsonicC
	imgsrc.subsonicEnabled = true
	imgsrc.subsonicC = &SubsonicClient{url: srv.URL, authParams: "u=test", requestQueue: queue.NewRequestQueue(5, 5)}
	t.Cleanup(func() {
		imgsrc.subsonicEnabled, imgsrc.subsonicC = oldEnabled, oldC
	})

	_, err := SearchSongs(context.Background(), "Creep")
	if err == nil {
		t.Fatal("a failed response was read as an answer without songs")
	}
	for _, want := range []string{`"failed"`, "40", "wrong username or password"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

// An empty title must not reach the server: SearchSongs rejects an empty query with
// an error, which the duration backfill counts as a server failure — after ten of
// them it drops a server that is perfectly healthy. No hit, no error, no request.
func TestSongByTitleWithEmptyTitleIsNoHit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the server was asked about an empty title")
	}))
	t.Cleanup(srv.Close)

	oldEnabled, oldC := imgsrc.subsonicEnabled, imgsrc.subsonicC
	imgsrc.subsonicEnabled = true
	imgsrc.subsonicC = &SubsonicClient{url: srv.URL, authParams: "u=test", requestQueue: queue.NewRequestQueue(5, 5)}
	t.Cleanup(func() {
		imgsrc.subsonicEnabled, imgsrc.subsonicC = oldEnabled, oldC
	})

	song, ok, err := SongByTitle(context.Background(), "  ", "Gamma Ray", "Somewhere Out In Space")
	if err != nil || ok || song != (Song{}) {
		t.Fatalf("got (%v, %v, %v), want no hit and no error", song, ok, err)
	}
}
