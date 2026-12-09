package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
)

// mbidSet is one kind of item whose MusicBrainz ID can be set.
type mbidSet struct {
	noun string
	// current returns the name and the MBID the item has now.
	current func(context.Context, db.DB, int32) (string, *uuid.UUID, error)
	// holder returns id and name of another item that already carries the MBID,
	// or 0 when no other item has it.
	holder func(context.Context, db.DB, uuid.UUID) (int32, string, error)
	// set writes the MBID.
	set func(context.Context, db.DB, int32, uuid.UUID) error
}

var mbidSets = map[string]mbidSet{
	"artist": {
		noun: "artist",
		current: func(ctx context.Context, store db.DB, id int32) (string, *uuid.UUID, error) {
			artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: id})
			if err != nil || artist == nil {
				return "", nil, fmt.Errorf("no artist with id %d", id)
			}
			return artist.Name, artist.MbzID, nil
		},
		holder: func(ctx context.Context, store db.DB, mbid uuid.UUID) (int32, string, error) {
			artist, err := store.GetArtist(ctx, db.GetArtistOpts{MusicBrainzID: mbid})
			if errors.Is(err, db.ErrNotFound) || artist == nil {
				return 0, "", nil
			}
			if err != nil {
				return 0, "", err
			}
			return artist.ID, artist.Name, nil
		},
		set: func(ctx context.Context, store db.DB, id int32, mbid uuid.UUID) error {
			return store.UpdateArtist(ctx, db.UpdateArtistOpts{ID: id, MusicBrainzID: mbid})
		},
	},
	"album": {
		noun: "album",
		current: func(ctx context.Context, store db.DB, id int32) (string, *uuid.UUID, error) {
			album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: id})
			if err != nil || album == nil {
				return "", nil, fmt.Errorf("no album with id %d", id)
			}
			return album.Title, album.MbzID, nil
		},
		holder: func(ctx context.Context, store db.DB, mbid uuid.UUID) (int32, string, error) {
			album, err := store.GetAlbum(ctx, db.GetAlbumOpts{MusicBrainzID: mbid})
			if errors.Is(err, db.ErrNotFound) || album == nil {
				return 0, "", nil
			}
			if err != nil {
				return 0, "", err
			}
			return album.ID, album.Title, nil
		},
		set: func(ctx context.Context, store db.DB, id int32, mbid uuid.UUID) error {
			return store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: id, MusicBrainzID: mbid})
		},
	},
	"track": {
		noun: "track",
		current: func(ctx context.Context, store db.DB, id int32) (string, *uuid.UUID, error) {
			track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: id})
			if err != nil || track == nil {
				return "", nil, fmt.Errorf("no track with id %d", id)
			}
			return track.Title, track.MbzID, nil
		},
		holder: func(ctx context.Context, store db.DB, mbid uuid.UUID) (int32, string, error) {
			track, err := store.GetTrack(ctx, db.GetTrackOpts{MusicBrainzID: mbid})
			if errors.Is(err, db.ErrNotFound) || track == nil {
				return 0, "", nil
			}
			if err != nil {
				return 0, "", err
			}
			return track.ID, track.Title, nil
		},
		set: func(ctx context.Context, store db.DB, id int32, mbid uuid.UUID) error {
			return store.UpdateTrack(ctx, db.UpdateTrackOpts{ID: id, MusicBrainzID: mbid})
		},
	},
}

// MbidKinds lists what -kind accepts, for messages.
func MbidKinds() string {
	kinds := make([]string, 0, len(mbidSets))
	for kind := range mbidSets {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return strings.Join(kinds, ", ")
}

// SetMBID sets the MusicBrainz ID of an artist, album or track. An album loses
// its release group with it, because that group belonged to the old release.
func SetMBID(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit, kind string, id int32, mbid string, force bool) error {
	set, ok := mbidSets[kind]
	if !ok {
		return fmt.Errorf("SetMBID: unknown kind %q, use one of %s", kind, MbidKinds())
	}
	parsed, err := uuid.Parse(mbid)
	if err != nil {
		return fmt.Errorf("SetMBID: %q is not a MusicBrainz ID", mbid)
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("SetMBID: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("SetMBID: %w", err)
	}
	defer store.Close(ctx)

	if err := setMbidData(ctx, l, store, w, confirm, id, parsed, force, set); err != nil {
		return fmt.Errorf("SetMBID: %w", err)
	}
	return nil
}

// setMbidData is the part that talks to the database, separated so a test can
// hand in its own store.
func setMbidData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, id int32, mbid uuid.UUID, force bool, set mbidSet) error {
	label, current, err := set.current(ctx, store, id)
	if err != nil {
		return err
	}
	if current != nil && *current == mbid {
		return fmt.Errorf("the %s %q already has this MusicBrainz ID", set.noun, label)
	}

	holder, holderName, err := set.holder(ctx, store, mbid)
	if err != nil {
		return fmt.Errorf("look the id up: %w", err)
	}
	if holder != 0 && holder != id {
		return fmt.Errorf("the %s %q (%d) already has this MusicBrainz ID", set.noun, holderName, holder)
	}

	question := fmt.Sprintf("This sets the MusicBrainz ID of the %s %q (%d) from %s to %s.",
		set.noun, label, id, mbzIDString(current), mbid)
	if set.noun == "album" {
		question += " The stored release group is dropped and looked up again by the backfill."
	}

	ok, err := confirmed(w, confirm, force, question, "SET")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingChanged
	}

	if err := set.set(ctx, store, id, mbid); err != nil {
		return fmt.Errorf("set the MusicBrainz ID: %w", err)
	}
	l.Info().Msgf("Set the MusicBrainz ID of the %s %q (%d) to %s", set.noun, label, id, mbid)
	return nil
}

// mbzIDString renders an optional MBID for a message.
func mbzIDString(id *uuid.UUID) string {
	if id == nil || *id == uuid.Nil {
		return "none"
	}
	return id.String()
}
