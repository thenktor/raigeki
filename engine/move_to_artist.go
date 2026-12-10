package engine

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// MoveToArtist makes one artist the only credit of a track or an album. The
// artist is linked if it was not yet, takes the primary place, and every other
// artist link of the item goes. With withTracks an album takes its tracks along;
// -not-tracks turns that off. An artist that the move leaves without a track is
// deleted with the link, like the cleanup after a merge.
func MoveToArtist(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit, kind string, id, artistID int32, withTracks bool, force bool) error {
	if _, ok := primaryArtistKinds[kind]; !ok {
		return fmt.Errorf("MoveToArtist: unknown kind %q, use one of %s", kind, primaryArtistKinds.String())
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("MoveToArtist: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("MoveToArtist: %w", err)
	}
	defer store.Close(ctx)

	if err := moveToArtistData(ctx, l, store, w, confirm, kind, id, artistID, withTracks, force); err != nil {
		return fmt.Errorf("MoveToArtist: %w", err)
	}
	return nil
}

// moveToArtistData is the part that talks to the database, separated so a test
// can hand in its own store.
func moveToArtistData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, kind string, id, artistID int32, withTracks bool, force bool) error {
	set := primaryArtistKinds[kind]

	label, err := set.label(ctx, store, id)
	if err != nil {
		return err
	}
	artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: artistID})
	if err != nil || artist == nil {
		return fmt.Errorf("no artist with id %d", artistID)
	}

	linked, err := set.artists(ctx, store, id)
	if err != nil {
		return fmt.Errorf("read the artists of %s %d: %w", set.noun, id, err)
	}
	var target *models.Artist
	var removed []*models.Artist
	seen := map[int32]struct{}{}
	for _, a := range linked {
		if a.ID == artistID {
			target = a
			continue
		}
		seen[a.ID] = struct{}{}
		removed = append(removed, a)
	}
	// An album that takes its tracks along also removes the artists that only
	// a track credits. The question has to name them: they lose their link too.
	if kind == "album" && withTracks {
		trackArtists, err := store.GetArtistsForAlbumTracks(ctx, id)
		if err != nil {
			return fmt.Errorf("read the track artists of album %d: %w", id, err)
		}
		for _, a := range trackArtists {
			if a.ID == artistID {
				continue
			}
			if _, ok := seen[a.ID]; ok {
				continue
			}
			seen[a.ID] = struct{}{}
			removed = append(removed, a)
		}
	}

	// Asking for the credit that is already there is not a failure, and there is
	// nothing to ask the user about.
	if target != nil && target.IsPrimary && len(removed) == 0 {
		l.Info().Msgf("%q is already the only artist credited on the %s %q", artist.Name, set.noun, label)
		return nil
	}

	// Only a move that takes another artist off the item is destructive. Linking
	// the artist or making it primary alone deletes nothing.
	if len(removed) > 0 {
		question := fmt.Sprintf("This moves the %s %q (%d) to %q and removes the other artists %s from %s. %s",
			set.noun, label, id, artist.Name, quotedArtists(removed), movePlace(kind, withTracks), moveCaveat(kind, withTracks))
		ok, err := confirmed(w, confirm, force, question, "DELETE")
		if err != nil {
			return err
		}
		if !ok {
			return errNothingDeleted
		}
	}

	if err := set.move(ctx, store, id, artistID, withTracks); err != nil {
		return fmt.Errorf("move the %s %d to artist %d: %w", set.noun, id, artistID, err)
	}

	if len(removed) > 0 {
		if kind == "album" && withTracks {
			l.Info().Msgf("Moved the album %q (%d) and its tracks to %q; removed %s from them",
				label, id, artist.Name, quotedArtists(removed))
			return nil
		}
		l.Info().Msgf("Moved the %s %q (%d) to %q; removed %s from it",
			set.noun, label, id, artist.Name, quotedArtists(removed))
		return nil
	}
	l.Info().Msgf("The %s %q (%d) is credited to %q only now", set.noun, label, id, artist.Name)
	return nil
}

// movePlace names where the removed links were, so the question does not say
// "from the album" when the tracks lose their artists as well.
func movePlace(kind string, withTracks bool) string {
	if kind == "album" && withTracks {
		return "the album and its tracks"
	}
	return "it"
}

// moveCaveat says what the move does beyond the item itself, so the question
// before it does not promise a smaller change than it makes.
func moveCaveat(kind string, withTracks bool) string {
	if kind == "track" {
		return "The artist is linked to the album too; an artist without another track is deleted with the link."
	}
	if withTracks {
		return "Every track of the album gets the artist too; an artist without another track is deleted with the link."
	}
	return "The tracks keep their own artists; an artist without another track is deleted with the link."
}

// quotedArtists lists the names for a question or a log line.
func quotedArtists(artists []*models.Artist) string {
	names := make([]string, len(artists))
	for i, a := range artists {
		names[i] = a.Name
	}
	return strings.Join(quoteAll(names), ", ")
}
