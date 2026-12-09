package sqlite

import (
	"context"
	"testing"

	"github.com/thenktor/raigeki/internal/db"
)

// An album whose name is only the name of its single track has no cover to find:
// the import had no release name and Raigeki used the track title. Without a
// MusicBrainz ID nothing can verify it, and every provider can only return the
// artwork of some other release with that name.
func TestAlbumsWithoutImagesSkipsUnnamedReleases(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	if err != nil {
		t.Fatalf("NewInMemory: %v", err)
	}

	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Probe"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	// an album named after its only track: the case that must be skipped
	synth, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Only Track", ArtistIDs: []int32{artist.ID}})
	if err != nil {
		t.Fatalf("SaveAlbum: %v", err)
	}
	if _, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Only Track", AlbumID: synth.ID, ArtistIDs: []int32{artist.ID}}); err != nil {
		t.Fatalf("SaveTrack: %v", err)
	}

	// a real album: several tracks, one of which is the title track
	real, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Real Album", ArtistIDs: []int32{artist.ID}})
	if err != nil {
		t.Fatalf("SaveAlbum: %v", err)
	}
	for _, title := range []string{"Real Album", "Second", "Third"} {
		if _, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: title, AlbumID: real.ID, ArtistIDs: []int32{artist.ID}}); err != nil {
			t.Fatalf("SaveTrack %s: %v", title, err)
		}
	}

	albums, err := store.AlbumsWithoutImages(ctx, 0)
	if err != nil {
		t.Fatalf("AlbumsWithoutImages: %v", err)
	}
	var titles []string
	for _, a := range albums {
		titles = append(titles, a.Title)
	}
	if len(titles) != 1 || titles[0] != "Real Album" {
		t.Fatalf("albums = %v, want only the real album", titles)
	}
}
