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

// aliasSet is one kind of alias: how to name its owner, list its aliases, add or
// delete one of them and make one the display name.
type aliasSet struct {
	noun    string
	label   func(context.Context, db.DB, int32) (string, error)
	list    func(context.Context, db.DB, int32) ([]models.Alias, error)
	add     func(context.Context, db.DB, int32, string) error
	del     func(context.Context, db.DB, int32, string) error
	primary func(context.Context, db.DB, int32, string) error
}

var aliasSets = map[string]aliasSet{
	"artist": {
		noun: "artist",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: id})
			if err != nil || artist == nil {
				return "", fmt.Errorf("no artist with id %d", id)
			}
			return artist.Name, nil
		},
		list: func(ctx context.Context, store db.DB, id int32) ([]models.Alias, error) {
			return store.GetAllArtistAliases(ctx, id)
		},
		add: func(ctx context.Context, store db.DB, id int32, alias string) error {
			return store.SaveArtistAliases(ctx, id, []string{alias}, "Manual")
		},
		del: func(ctx context.Context, store db.DB, id int32, alias string) error {
			return store.DeleteArtistAlias(ctx, id, alias)
		},
		primary: func(ctx context.Context, store db.DB, id int32, alias string) error {
			return store.SetPrimaryArtistAlias(ctx, id, alias)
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
		list: func(ctx context.Context, store db.DB, id int32) ([]models.Alias, error) {
			return store.GetAllAlbumAliases(ctx, id)
		},
		add: func(ctx context.Context, store db.DB, id int32, alias string) error {
			return store.SaveAlbumAliases(ctx, id, []string{alias}, "Manual")
		},
		del: func(ctx context.Context, store db.DB, id int32, alias string) error {
			return store.DeleteAlbumAlias(ctx, id, alias)
		},
		primary: func(ctx context.Context, store db.DB, id int32, alias string) error {
			return store.SetPrimaryAlbumAlias(ctx, id, alias)
		},
	},
	"track": {
		noun: "track",
		label: func(ctx context.Context, store db.DB, id int32) (string, error) {
			track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: id})
			if err != nil || track == nil {
				return "", fmt.Errorf("no track with id %d", id)
			}
			return track.Title, nil
		},
		list: func(ctx context.Context, store db.DB, id int32) ([]models.Alias, error) {
			return store.GetAllTrackAliases(ctx, id)
		},
		add: func(ctx context.Context, store db.DB, id int32, alias string) error {
			return store.SaveTrackAliases(ctx, id, []string{alias}, "Manual")
		},
		del: func(ctx context.Context, store db.DB, id int32, alias string) error {
			return store.DeleteTrackAlias(ctx, id, alias)
		},
		primary: func(ctx context.Context, store db.DB, id int32, alias string) error {
			return store.SetPrimaryTrackAlias(ctx, id, alias)
		},
	},
}

// AliasKinds lists what -kind accepts, for messages.
func AliasKinds() string {
	kinds := make([]string, 0, len(aliasSets))
	for kind := range aliasSets {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return strings.Join(kinds, ", ")
}

// AddAlias adds a spelling to an artist, album or track, so that incoming listens
// under that name match this item instead of creating a new one. With primary the
// new spelling also becomes the name that is shown, which is the rename: the old
// spelling stays an alias, so a client that still sends it does not create a
// second item.
func AddAlias(getenv func(string) string, w io.Writer, version, commit, kind string, id int32, alias string, primary bool) error {
	set, ok := aliasSets[kind]
	if !ok {
		return fmt.Errorf("AddAlias: unknown kind %q, use one of %s", kind, AliasKinds())
	}
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return fmt.Errorf("AddAlias: the alias must not be blank")
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("AddAlias: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("AddAlias: %w", err)
	}
	defer store.Close(ctx)

	if err := addAliasData(ctx, l, store, id, alias, primary, set); err != nil {
		return fmt.Errorf("AddAlias: %w", err)
	}
	return nil
}

// addAliasData is the part that talks to the database, separated so a test can
// hand in its own store.
func addAliasData(ctx context.Context, l *zerolog.Logger, store db.DB, id int32, alias string, primary bool, set aliasSet) error {
	label, err := set.label(ctx, store, id)
	if err != nil {
		return err
	}

	// Adding an alias twice is not an error, but saying so is friendlier than
	// pretending something happened. With -primary the alias still has to become
	// the display name, so that case falls through instead of returning here.
	aliases, err := set.list(ctx, store, id)
	if err != nil {
		return fmt.Errorf("read the aliases of %s %d: %w", set.noun, id, err)
	}
	var known, isPrimary bool
	for _, a := range aliases {
		if a.Alias == alias {
			known, isPrimary = true, a.Primary
		}
	}

	switch {
	case known && !primary:
		l.Info().Msgf("The %s %q already has the alias %q", set.noun, label, alias)
		return nil
	case !known:
		if err := set.add(ctx, store, id, alias); err != nil {
			return fmt.Errorf("add the alias %q: %w", alias, err)
		}
		l.Info().Msgf("Added the alias %q to the %s %q (%d)", alias, set.noun, label, id)
	}

	if !primary {
		return nil
	}
	if isPrimary {
		l.Info().Msgf("%q is already the display name of the %s %q", alias, set.noun, label)
		return nil
	}

	// Two transactions, not one: the alias exists either way, so a failure here
	// leaves a spelling that can be made primary with a second call.
	if err := set.primary(ctx, store, id, alias); err != nil {
		return fmt.Errorf("make the alias %q primary: %w", alias, err)
	}
	l.Info().Msgf("The %s %q (%d) is shown as %q from now on, %q stays an alias",
		set.noun, label, id, alias, label)
	return nil
}

// SetPrimaryAlias makes one alias the display name of an artist, album or track.
// The alias has to exist already; nothing is created here.
func SetPrimaryAlias(getenv func(string) string, w io.Writer, version, commit, kind string, id int32, alias string) error {
	set, ok := aliasSets[kind]
	if !ok {
		return fmt.Errorf("SetPrimaryAlias: unknown kind %q, use one of %s", kind, AliasKinds())
	}
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return fmt.Errorf("SetPrimaryAlias: the alias must not be blank")
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("SetPrimaryAlias: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("SetPrimaryAlias: %w", err)
	}
	defer store.Close(ctx)

	if err := setPrimaryAliasData(ctx, l, store, id, alias, set); err != nil {
		return fmt.Errorf("SetPrimaryAlias: %w", err)
	}
	return nil
}

// setPrimaryAliasData is the part that talks to the database, separated so a test
// can hand in its own store.
func setPrimaryAliasData(ctx context.Context, l *zerolog.Logger, store db.DB, id int32, alias string, set aliasSet) error {
	label, err := set.label(ctx, store, id)
	if err != nil {
		return err
	}

	aliases, err := set.list(ctx, store, id)
	if err != nil {
		return fmt.Errorf("read the aliases of %s %d: %w", set.noun, id, err)
	}

	// The store refuses an unknown alias with "alias does not exist", which the
	// API turned into a 500. Name the item and what it can be instead.
	var found *models.Alias
	for i, a := range aliases {
		if a.Alias == alias {
			found = &aliases[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("the %s %q has no alias %q", set.noun, label, alias)
	}
	if found.Primary {
		l.Info().Msgf("%q is already the display name of the %s %q", alias, set.noun, label)
		return nil
	}

	if err := set.primary(ctx, store, id, alias); err != nil {
		return fmt.Errorf("make the alias %q primary: %w", alias, err)
	}
	l.Info().Msgf("The %s %q (%d) is shown as %q from now on", set.noun, label, id, alias)
	return nil
}

// DeleteAlias deletes one alias of an artist, album or track. The display name
// cannot be deleted, only replaced.
func DeleteAlias(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit, kind string, id int32, alias string, force bool) error {
	set, ok := aliasSets[kind]
	if !ok {
		return fmt.Errorf("DeleteAlias: unknown kind %q, use one of %s", kind, AliasKinds())
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("DeleteAlias: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("DeleteAlias: %w", err)
	}
	defer store.Close(ctx)

	if err := deleteAliasData(ctx, l, store, w, confirm, id, alias, force, set); err != nil {
		return fmt.Errorf("DeleteAlias: %w", err)
	}
	return nil
}

// deleteAliasData is the part that talks to the database, separated so a test
// can hand in its own store.
func deleteAliasData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, id int32, alias string, force bool, set aliasSet) error {
	label, err := set.label(ctx, store, id)
	if err != nil {
		return err
	}

	aliases, err := set.list(ctx, store, id)
	if err != nil {
		return fmt.Errorf("read the aliases of %s %d: %w", set.noun, id, err)
	}

	// The API answered 204 for all of this without doing anything; say what is
	// wrong instead of pretending.
	var found *models.Alias
	for i, a := range aliases {
		if a.Alias == alias {
			found = &aliases[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("the %s %q has no alias %q", set.noun, label, alias)
	}
	if found.Primary {
		return fmt.Errorf("%q is the display name of the %s %q, make another alias primary first", alias, set.noun, label)
	}

	question := fmt.Sprintf("This deletes the alias %q of the %s %q.", alias, set.noun, label)
	ok, err := confirmed(w, confirm, force, question, "DELETE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	if err := set.del(ctx, store, id, alias); err != nil {
		return fmt.Errorf("delete the alias %q: %w", alias, err)
	}
	l.Info().Msgf("Deleted the alias %q of the %s %q (%d)", alias, set.noun, label, id)
	return nil
}
