package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// The threshold is about listens: an artist without any track has none and has to
// show up, an artist above the threshold must not.
func TestArtistsWithAtMostListens(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	if err != nil {
		t.Fatalf("NewInMemory: %v", err)
	}
	if err := store.Exec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	few, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Few"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	if _, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "None"}); err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	many, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Many"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}

	// one listen for "Few", two for "Many", nothing at all for "None"
	for _, tc := range []struct {
		artist  *models.Artist
		listens int
	}{{few, 1}, {many, 2}} {
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: tc.artist.Name + " Album", ArtistIDs: []int32{tc.artist.ID}})
		if err != nil {
			t.Fatalf("SaveAlbum: %v", err)
		}
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: tc.artist.Name + " Track", AlbumID: album.ID, ArtistIDs: []int32{tc.artist.ID}})
		if err != nil {
			t.Fatalf("SaveTrack: %v", err)
		}
		for i := 0; i < tc.listens; i++ {
			if err := store.SaveListen(ctx, db.SaveListenOpts{TrackID: track.ID, Time: time.Unix(int64(1700000000+i), 0), UserID: 1}); err != nil {
				t.Fatalf("SaveListen: %v", err)
			}
		}
	}

	got, err := store.ArtistsWithAtMostListens(ctx, 1)
	if err != nil {
		t.Fatalf("ArtistsWithAtMostListens: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d artists, want 2: %+v", len(got), got)
	}
	// fewest listens first, then by name
	if got[0].Name != "None" || got[0].Listens != 0 {
		t.Fatalf("first entry is %+v, want None with 0 listens", got[0])
	}
	if got[1].Name != "Few" || got[1].Listens != 1 {
		t.Fatalf("second entry is %+v, want Few with 1 listen", got[1])
	}
}
