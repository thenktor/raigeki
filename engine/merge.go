package engine

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
)

// mergeSet is one kind of merge: it keeps the item with the id and deletes the
// one with the from id, together with everything that hangs on it.
type mergeSet struct {
	noun string
	// label names an item for the question.
	label func(context.Context, db.DB, int32) (string, error)
	merge func(ctx context.Context, store db.DB, from, to int32, replaceImage bool) error
}

var (
	artistMergeSet = mergeSet{
		noun: "artist",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: id})
			if err != nil || artist == nil {
				return "", fmt.Errorf("no artist with id %d", id)
			}
			return artist.Name, nil
		},
		merge: func(ctx context.Context, store db.DB, from, to int32, replaceImage bool) error {
			return store.MergeArtists(ctx, from, to, replaceImage)
		},
	}
	albumMergeSet = mergeSet{
		noun: "album",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: id})
			if err != nil || album == nil {
				return "", fmt.Errorf("no album with id %d", id)
			}
			return album.Title, nil
		},
		merge: func(ctx context.Context, store db.DB, from, to int32, replaceImage bool) error {
			return store.MergeAlbums(ctx, from, to, replaceImage)
		},
	}
	trackMergeSet = mergeSet{
		noun: "track",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: id})
			if err != nil || track == nil {
				return "", fmt.Errorf("no track with id %d", id)
			}
			return track.Title, nil
		},
		merge: func(ctx context.Context, store db.DB, from, to int32, _ bool) error {
			return store.MergeTracks(ctx, from, to)
		},
	}
)

// MergeArtist moves everything of the artist with from into the artist with id
// and deletes the former.
func MergeArtist(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id, from int32, replaceImage, force bool) error {
	return mergeItem(getenv, w, confirm, version, commit, id, from, replaceImage, force, artistMergeSet)
}

// MergeAlbum moves the tracks of the album with from into the album with id and
// deletes the former.
func MergeAlbum(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id, from int32, replaceImage, force bool) error {
	return mergeItem(getenv, w, confirm, version, commit, id, from, replaceImage, force, albumMergeSet)
}

// MergeTrack moves the listens of the track with from to the track with id and
// deletes the former.
func MergeTrack(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id, from int32, force bool) error {
	return mergeItem(getenv, w, confirm, version, commit, id, from, false, force, trackMergeSet)
}

func mergeItem(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id, from int32, replaceImage, force bool, set mergeSet) error {
	name := "Merge" + strings.ToUpper(set.noun[:1]) + set.noun[1:]

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("mergeItem: %w", err)
	}
	defer store.Close(ctx)

	if err := mergeData(ctx, l, store, w, confirm, id, from, replaceImage, force, set); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// mergeData is the part that talks to the database, separated so a test can
// hand in its own store.
func mergeData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, id, from int32, replaceImage, force bool, set mergeSet) error {
	// Merging an item into itself deletes it: the store moves everything onto
	// itself and then removes "from". Refuse instead of losing it silently.
	if id == from {
		return fmt.Errorf("the %s cannot be merged into itself", set.noun)
	}

	toLabel, err := set.label(ctx, store, id)
	if err != nil {
		return err
	}
	fromLabel, err := set.label(ctx, store, from)
	if err != nil {
		return err
	}

	question := fmt.Sprintf("This merges the %s %q (%d) into the %s %q (%d). The %s %d is deleted afterwards, with its aliases; what hangs on it moves over.",
		set.noun, fromLabel, from, set.noun, toLabel, id, set.noun, from)
	if replaceImage {
		question += " Its artwork replaces the one of the target."
	}
	ok, err := confirmed(w, confirm, force, question, "MERGE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	if err := set.merge(ctx, store, from, id, replaceImage); err != nil {
		return fmt.Errorf("merge %s %d into %d: %w", set.noun, from, id, err)
	}
	l.Info().Msgf("Merged the %s %q (%d) into %q (%d) and deleted the former", set.noun, fromLabel, from, toLabel, id)
	return nil
}
