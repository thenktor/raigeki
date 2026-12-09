package engine

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// SetVariousArtists sets the flag that marks an album as a compilation, the one
// thing PATCH /album/{id} could change.
func SetVariousArtists(getenv func(string) string, w io.Writer, version, commit string, albumID int32, value bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("SetVariousArtists: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("SetVariousArtists: %w", err)
	}
	defer store.Close(ctx)

	if err := setVariousArtistsData(ctx, l, store, albumID, value); err != nil {
		return fmt.Errorf("SetVariousArtists: %w", err)
	}
	return nil
}

// setVariousArtistsData is the part that talks to the database, separated so a
// test can hand in its own store.
func setVariousArtistsData(ctx context.Context, l *zerolog.Logger, store db.DB, albumID int32, value bool) error {
	album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: albumID})
	if err != nil || album == nil {
		return fmt.Errorf("no album with id %d", albumID)
	}
	// Asking for the state that is already there is not a failure.
	if album.VariousArtists == value {
		l.Info().Msgf("The album %q is already %s a various artists release", album.Title, markedLabel(value))
		return nil
	}

	if err := store.UpdateAlbum(ctx, db.UpdateAlbumOpts{
		ID:                   albumID,
		VariousArtistsUpdate: true,
		VariousArtistsValue:  value,
	}); err != nil {
		return fmt.Errorf("update the album: %w", err)
	}

	l.Info().Msgf("The album %q (%d) %s a various artists release", album.Title, albumID, nowLabel(value))
	return nil
}

// SetPrimaryArtist makes one artist the first of a track or an album, or takes
// that place away with value false. The artist has to be linked already.
func SetPrimaryArtist(getenv func(string) string, w io.Writer, version, commit, kind string, id, artistID int32, value bool) error {
	if _, ok := primaryArtistKinds[kind]; !ok {
		return fmt.Errorf("SetPrimaryArtist: unknown kind %q, use one of %s", kind, primaryArtistKinds.String())
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("SetPrimaryArtist: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("SetPrimaryArtist: %w", err)
	}
	defer store.Close(ctx)

	if err := setPrimaryArtistData(ctx, l, store, kind, id, artistID, value); err != nil {
		return fmt.Errorf("SetPrimaryArtist: %w", err)
	}
	return nil
}

// setPrimaryArtistData is the part that talks to the database, separated so a
// test can hand in its own store.
func setPrimaryArtistData(ctx context.Context, l *zerolog.Logger, store db.DB, kind string, id, artistID int32, value bool) error {
	set := primaryArtistKinds[kind]

	label, err := set.label(ctx, store, id)
	if err != nil {
		return err
	}
	artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: artistID})
	if err != nil || artist == nil {
		return fmt.Errorf("no artist with id %d", artistID)
	}

	// The store updates one row and answers nothing if there was no row to
	// update, which the API reported as success.
	linked, err := set.artists(ctx, store, id)
	if err != nil {
		return fmt.Errorf("read the artists of %s %d: %w", set.noun, id, err)
	}
	var onItem *models.Artist
	for _, a := range linked {
		if a.ID == artistID {
			onItem = a
			break
		}
	}
	if onItem == nil {
		return fmt.Errorf("the %s %q has no artist %q", set.noun, label, artist.Name)
	}
	if onItem.IsPrimary == value {
		l.Info().Msgf("%q is already %s the primary artist of the %s %q", artist.Name, markedLabel(value), set.noun, label)
		return nil
	}

	if err := set.primary(ctx, store, id, artistID, value); err != nil {
		return fmt.Errorf("set the primary artist: %w", err)
	}

	if value {
		l.Info().Msgf("The %s %q (%d) is credited to %q first from now on", set.noun, label, id, artist.Name)
	} else {
		l.Info().Msgf("The %s %q (%d) has no primary artist among the ones left", set.noun, label, id)
	}
	return nil
}

type primaryArtistSet struct {
	noun    string
	label   func(context.Context, db.DB, int32) (string, error)
	artists func(context.Context, db.DB, int32) ([]*models.Artist, error)
	primary func(context.Context, db.DB, int32, int32, bool) error
}

var primaryArtistKinds = primaryArtistSetMap{
	"track": {
		noun: "track",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: id})
			if err != nil || track == nil {
				return "", fmt.Errorf("no track with id %d", id)
			}
			return track.Title, nil
		},
		artists: func(ctx context.Context, store db.DB, id int32) ([]*models.Artist, error) {
			return store.GetArtistsForTrack(ctx, id)
		},
		primary: func(ctx context.Context, store db.DB, id, artistID int32, value bool) error {
			return store.SetPrimaryTrackArtist(ctx, id, artistID, value)
		},
	},
	"album": {
		noun: "album",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: id})
			if err != nil || album == nil {
				return "", fmt.Errorf("no album with id %d", id)
			}
			return album.Title, nil
		},
		artists: func(ctx context.Context, store db.DB, id int32) ([]*models.Artist, error) {
			return store.GetArtistsForAlbum(ctx, id)
		},
		primary: func(ctx context.Context, store db.DB, id, artistID int32, value bool) error {
			return store.SetPrimaryAlbumArtist(ctx, id, artistID, value)
		},
	},
}

// primaryArtistSetMap is the lookup table for -kind, with its own String so a
// message can list what is accepted.
type primaryArtistSetMap map[string]primaryArtistSet

func (m primaryArtistSetMap) String() string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// PrimaryArtistKinds lists what -kind accepts for set-primary-artist.
func PrimaryArtistKinds() string { return primaryArtistKinds.String() }

// markedLabel and nowLabel keep the messages in one place, so "is already marked"
// and "is marked" do not drift apart.
func markedLabel(value bool) string {
	if value {
		return ""
	}
	return "not "
}

func nowLabel(value bool) string {
	if value {
		return "is now"
	}
	return "is no longer"
}
