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

// Removing an artist from an album takes the link from the album and from every
// track of it. What the removal leaves behind is cleaned up in the same
// transaction: the artist when no track credits them any more, a track when it
// has neither an artist nor a listen left.
func TestUpdateAlbumRemovesArtistFromAlbumAndTracks(t *testing.T) {
	ctx := context.Background()
	store, err := NewInMemory()
	if err != nil {
		t.Fatalf("NewInMemory: %v", err)
	}

	keep, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Keep"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	drop, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Drop"})
	if err != nil {
		t.Fatalf("SaveArtist: %v", err)
	}
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Album", ArtistIDs: []int32{keep.ID, drop.ID}})
	if err != nil {
		t.Fatalf("SaveAlbum: %v", err)
	}
	both, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Both", AlbumID: album.ID, ArtistIDs: []int32{keep.ID, drop.ID}})
	if err != nil {
		t.Fatalf("SaveTrack: %v", err)
	}
	// a track that credits only the artist that goes, as its first. The store
	// leaves primary links alone — that is the caller's business, and it refuses
	// such an album before it gets here.
	solo, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Solo", AlbumID: album.ID, ArtistIDs: []int32{drop.ID}})
	if err != nil {
		t.Fatalf("SaveTrack: %v", err)
	}

	if err := store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: album.ID, RemoveArtists: []int32{drop.ID}}); err != nil {
		t.Fatalf("UpdateAlbum: %v", err)
	}

	count, err := store.Count(`SELECT COUNT(*) FROM artist_releases WHERE release_id = $1 AND artist_id = $2`, album.ID, drop.ID)
	if err != nil {
		t.Fatalf("count album links: %v", err)
	}
	requireCount(t, count, 0, "the album still credits the removed artist")
	count, err = store.Count(`SELECT COUNT(*) FROM artist_tracks WHERE track_id = $1 AND artist_id = $2`, both.ID, drop.ID)
	if err != nil {
		t.Fatalf("count track links: %v", err)
	}
	requireCount(t, count, 0, "the track still credits the removed artist")
	count, err = store.Count(`SELECT COUNT(*) FROM artist_tracks WHERE track_id = $1 AND artist_id = $2`, solo.ID, drop.ID)
	if err != nil {
		t.Fatalf("count primary link: %v", err)
	}
	requireCount(t, count, 1, "the primary link of a track was removed")
	count, err = store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, drop.ID)
	if err != nil {
		t.Fatalf("count artist: %v", err)
	}
	requireCount(t, count, 1, "the artist that still has a track was deleted")

	count, err = store.Count(`SELECT COUNT(*) FROM artist_releases WHERE release_id = $1 AND artist_id = $2`, album.ID, keep.ID)
	if err != nil {
		t.Fatalf("count remaining album link: %v", err)
	}
	requireCount(t, count, 1, "the other artist lost the album")
	count, err = store.Count(`SELECT COUNT(*) FROM artist_tracks WHERE track_id = $1 AND artist_id = $2`, both.ID, keep.ID)
	if err != nil {
		t.Fatalf("count remaining track link: %v", err)
	}
	requireCount(t, count, 1, "the other artist lost the track")
}

// requireCount is the assertion the whole test is written in.
func requireCount(t *testing.T, got, want int, what string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %d, want %d", what, got, want)
	}
}
