package engine

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/imagecache"
	"github.com/thenktor/raigeki/internal/db"
)

// imageSet describes one kind of stored picture: how to list it and how to
// forget it.
type imageSet struct {
	noun  string
	ids   func(context.Context, db.DB) ([]uuid.UUID, error)
	clear func(context.Context, db.DB) (int64, error)
}

var (
	artistImageSet = imageSet{
		noun:  "artist",
		ids:   func(ctx context.Context, store db.DB) ([]uuid.UUID, error) { return store.GetArtistImageIDs(ctx) },
		clear: func(ctx context.Context, store db.DB) (int64, error) { return store.ClearArtistImages(ctx) },
	}
	albumImageSet = imageSet{
		noun:  "album",
		ids:   func(ctx context.Context, store db.DB) ([]uuid.UUID, error) { return store.GetAlbumImageIDs(ctx) },
		clear: func(ctx context.Context, store db.DB) (int64, error) { return store.ClearAlbumImages(ctx) },
	}
)

// PurgeArtistImages forgets every stored artist picture: the database column and
// the file in the cache. The next visit looks the picture up again.
func PurgeArtistImages(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, force bool) error {
	return purgeImages(getenv, w, confirm, version, commit, force, artistImageSet)
}

// PurgeAlbumImages does the same for the album covers.
func PurgeAlbumImages(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, force bool) error {
	return purgeImages(getenv, w, confirm, version, commit, force, albumImageSet)
}

func purgeImages(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, force bool, set imageSet) error {
	name := "Purge" + strings.ToUpper(set.noun[:1]) + set.noun[1:] + "Images"

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("purgeImages: %w", err)
	}
	defer store.Close(ctx)

	if err := purgeImageSet(ctx, l, store, w, confirm, force, set, imagecache.DeleteImage); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// purgeImageSet is the part that talks to the database and the cache,
// separated so a test can hand in its own store and file remover.
func purgeImageSet(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, force bool, set imageSet, remove func(uuid.UUID) error) error {
	ids, err := set.ids(ctx, store)
	if err != nil {
		return fmt.Errorf("collect %s images: %w", set.noun, err)
	}
	if len(ids) == 0 {
		l.Info().Msgf("There is no %s image to remove", set.noun)
		return nil
	}

	question := fmt.Sprintf("This deletes the stored images of %d %ss and their files from the cache.", len(ids), set.noun)
	ok, err := confirmed(w, confirm, force, question, "PURGE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	cleared, err := set.clear(ctx, store)
	if err != nil {
		return fmt.Errorf("clear %s images: %w", set.noun, err)
	}
	// A leftover cache file is harmless (nothing points at it), and the database
	// is clean at this point, so a failed removal is a warning, not an error.
	for _, id := range ids {
		if err := remove(id); err != nil {
			l.Warn().Err(err).Msgf("Could not delete the cached file of %s %s", set.noun, id)
		}
	}
	l.Info().Msgf("Removed the stored images of %d %ss (%d rows), they are looked up again on the next visit", len(ids), set.noun, cleared)
	return nil
}
