package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/thenktor/raigeki/internal/db"
)

// The list has to name the row, the album it belongs to and what hangs on it: that
// is what a reader decides with.
func TestOrphanRowsListsWhatTheCountsCount(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	if err != nil {
		t.Fatalf("NewInMemory: %v", err)
	}
	if err := store.Exec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Keep"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Album", ArtistIDs: []int32{artist.ID}})
	if err != nil {
		t.Fatalf("SaveAlbum: %v", err)
	}
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Lost Track", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
	if err != nil {
		t.Fatalf("SaveTrack: %v", err)
	}
	if err := store.SaveListen(ctx, db.SaveListenOpts{TrackID: track.ID, Time: time.Unix(1700000000, 0), UserID: 1}); err != nil {
		t.Fatalf("SaveListen: %v", err)
	}
	// the state a delete leaves behind: a track without an artist, a listen on it
	if err := store.Exec(`DELETE FROM artist_tracks WHERE track_id = ?`, track.ID); err != nil {
		t.Fatalf("remove artist link: %v", err)
	}
	// and an artist that never got a track
	if _, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Lonely"}); err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}

	rows, err := store.OrphanRows(ctx)
	if err != nil {
		t.Fatalf("OrphanRows: %v", err)
	}
	if len(rows.TracksWithoutArtists) != 1 {
		t.Fatalf("got %d tracks without an artist, want 1", len(rows.TracksWithoutArtists))
	}
	row := rows.TracksWithoutArtists[0]
	if row.ID != track.ID || row.Name != "Lost Track" || row.Group != "Album" || row.Count != 1 {
		t.Fatalf("row is %+v, want %d/Lost Track/Album/1", row, track.ID)
	}
	// the link is gone from the track, so the artist that kept it is without a track
	// as well; both names have to be there
	names := []string{}
	for _, a := range rows.ArtistsWithoutTracks {
		names = append(names, a.Name)
	}
	if len(names) != 2 || names[0] != "Keep" || names[1] != "Lonely" {
		t.Fatalf("artists without a track are %v, want [Keep Lonely]", names)
	}
	// the album still has its artist, so nothing is listed here
	if len(rows.AlbumsWithoutArtists) != 0 {
		t.Fatalf("got %d albums without an artist, want 0", len(rows.AlbumsWithoutArtists))
	}
	// the track has a listen, so the two lists cannot both hold it
	if len(rows.TracksWithoutListens) != 0 {
		t.Fatalf("got %d tracks without a listen, want 0", len(rows.TracksWithoutListens))
	}

	// the list and the count have to say the same thing, or the report is wrong
	counts, err := store.OrphanCounts(ctx)
	if err != nil {
		t.Fatalf("OrphanCounts: %v", err)
	}
	for _, pair := range []struct {
		name string
		rows int
		want int64
	}{
		{"tracks without an artist", len(rows.TracksWithoutArtists), counts.TracksWithoutArtists},
		{"albums without an artist", len(rows.AlbumsWithoutArtists), counts.AlbumsWithoutArtists},
		{"albums without a track", len(rows.AlbumsWithoutTracks), counts.AlbumsWithoutTracks},
		{"artists without a track", len(rows.ArtistsWithoutTracks), counts.ArtistsWithoutTracks},
		{"tracks without a listen", len(rows.TracksWithoutListens), counts.TracksWithoutListens},
	} {
		if int64(pair.rows) != pair.want {
			t.Fatalf("%s: %d rows against a count of %d", pair.name, pair.rows, pair.want)
		}
	}
}

// An album that a submission created and never filled is a leftover: the track it
// was made for ended up on another release. The row names the artist, because one
// empty album titled like a compilation looks like every other.
func TestOrphanRowsListAlbumsWithoutATrack(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	if err != nil {
		t.Fatalf("NewInMemory: %v", err)
	}
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Adam Faith"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{
		Title: "Rockin' Around the Christmas Tree", ArtistIDs: []int32{artist.ID},
	})
	if err != nil {
		t.Fatalf("SaveAlbum: %v", err)
	}

	counts, err := store.OrphanCounts(ctx)
	if err != nil {
		t.Fatalf("OrphanCounts: %v", err)
	}
	if counts.AlbumsWithoutTracks != 1 {
		t.Fatalf("got %d albums without a track, want 1", counts.AlbumsWithoutTracks)
	}

	rows, err := store.OrphanRows(ctx)
	if err != nil {
		t.Fatalf("OrphanRows: %v", err)
	}
	if len(rows.AlbumsWithoutTracks) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows.AlbumsWithoutTracks))
	}
	row := rows.AlbumsWithoutTracks[0]
	if row.ID != album.ID || row.Name != "Rockin' Around the Christmas Tree" || row.Group != "Adam Faith" {
		t.Fatalf("row is %+v, want %d/Rockin' Around the Christmas Tree/Adam Faith", row, album.ID)
	}
}
