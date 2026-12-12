package engine

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
)

// deleteSet is one kind of item the binary can delete: how to look it up for the
// question, how to delete it and what goes with it.
type deleteSet struct {
	noun  string
	label func(context.Context, db.DB, int32) (string, error)
	del   func(context.Context, db.DB, int32) error
	// cascade names what else disappears, so the question is not just an id.
	cascade string
	// ignoreable marks the sets where -ignore makes sense: the scrobbles of an
	// artist come back the moment a client plays it again, which is what the rule
	// prevents. An album or a track is gone for good.
	ignoreable bool
}

var (
	artistDeleteSet = deleteSet{
		noun: "artist",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: id})
			if err != nil || artist == nil {
				return "", fmt.Errorf("no artist with id %d", id)
			}
			return artist.Name, nil
		},
		del: func(ctx context.Context, store db.DB, id int32) error {
			return store.DeleteArtist(ctx, id)
		},
		cascade:    "together with every album where it is the last artist, and with those their tracks and listens",
		ignoreable: true,
	}
	albumDeleteSet = deleteSet{
		noun: "album",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: id})
			if err != nil || album == nil {
				return "", fmt.Errorf("no album with id %d", id)
			}
			return album.Title, nil
		},
		del: func(ctx context.Context, store db.DB, id int32) error {
			return store.DeleteAlbum(ctx, id)
		},
		cascade: "together with its tracks and their listens",
	}
	trackDeleteSet = deleteSet{
		noun: "track",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: id})
			if err != nil || track == nil {
				return "", fmt.Errorf("no track with id %d", id)
			}
			return track.Title, nil
		},
		del: func(ctx context.Context, store db.DB, id int32) error {
			return store.DeleteTrack(ctx, id)
		},
		cascade: "together with its listens; if it is the last track of the album, the album goes with it",
	}
)

// DeleteArtist deletes an artist and everything that hangs on it, the same way
// the API used to.
func DeleteArtist(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id int32, force, ignore bool) error {
	return deleteItem(getenv, w, confirm, version, commit, id, force, ignore, artistDeleteSet)
}

// DeleteAlbum deletes an album with its tracks and their listens.
func DeleteAlbum(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id int32, force bool) error {
	return deleteItem(getenv, w, confirm, version, commit, id, force, false, albumDeleteSet)
}

// DeleteTrack deletes a track with its listens.
func DeleteTrack(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id int32, force bool) error {
	return deleteItem(getenv, w, confirm, version, commit, id, force, false, trackDeleteSet)
}

func deleteItem(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id int32, force, ignore bool, set deleteSet) error {
	name := "Delete" + strings.ToUpper(set.noun[:1]) + set.noun[1:]

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("deleteItem: %w", err)
	}
	defer store.Close(ctx)

	if err := deleteData(ctx, l, store, w, confirm, force, id, ignore, set); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// deleteData is the part that talks to the database, separated so a test can
// hand in its own store.
func deleteData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, force bool, id int32, ignore bool, set deleteSet) error {
	label, err := set.label(ctx, store, id)
	if err != nil {
		return err
	}

	question := fmt.Sprintf("This deletes the %s %q %s.", set.noun, label, set.cascade)
	if ignore && set.ignoreable {
		// The reader has to know what the rule costs: its scrobbles stop arriving.
		question += fmt.Sprintf(" A rule is added as well, so scrobbles of %q are dropped from now on.", label)
	}
	ok, err := confirmed(w, confirm, force, question, "DELETE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	if err := set.del(ctx, store, id); err != nil {
		return fmt.Errorf("delete %s %d: %w", set.noun, id, err)
	}
	l.Info().Msgf("Deleted the %s %q (%d) and everything that hung on it", set.noun, label, id)

	if ignore && set.ignoreable {
		rule, err := saveIgnoredArtist(ctx, store, label, "added by delete-artist")
		if err != nil {
			return fmt.Errorf("add the ignore rule: %w", err)
		}
		l.Info().Msgf("Ignored artist %q (%d): its scrobbles no longer create it again", rule.Name, rule.ID)
	}

	// A track that keeps listens but lost its only artist is left alone: deleting
	// it would throw listening data away that nobody asked to remove. Say that it
	// is there instead of claiming everything is gone.
	if orphans, err := store.OrphanCounts(ctx); err == nil && orphans.Broken() > 0 {
		l.Warn().Msgf("%d rows in the library have no artist any more; %q shows them",
			orphans.Broken(), "raigeki check")
	}
	return nil
}
