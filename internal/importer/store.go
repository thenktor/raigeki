package importer

import "github.com/thenktor/raigeki/internal/db"

// importStore is the minimal interface required by all importer functions.
type importStore interface {
	db.ArtistStore
	db.AlbumStore
	db.TrackStore
	db.ListenStore
}
