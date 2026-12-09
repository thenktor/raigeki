package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/db"
)

// RenameUser changes the name of the admin user. The password is not part of
// this: reset-password generates a new one and the web interface sets one.
func RenameUser(getenv func(string) string, w io.Writer, version, commit, name string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("RenameUser: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("RenameUser: %w", err)
	}
	defer store.Close(ctx)

	if err := renameUserData(ctx, l, store, name); err != nil {
		return fmt.Errorf("RenameUser: %w", err)
	}
	return nil
}

// renameUserData is the part that talks to the database, separated so a test can
// hand in its own store.
func renameUserData(ctx context.Context, l *zerolog.Logger, store db.DB, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("the new name must not be blank")
	}

	// Without a session the only account these commands know is the admin.
	user, err := store.GetAdminUser(ctx)
	if err != nil {
		return fmt.Errorf("read the admin user: %w", err)
	}
	if user == nil {
		return errors.New("no admin user found, start the server once to create it")
	}

	if strings.EqualFold(user.Username, name) {
		return fmt.Errorf("the user is already called %q", user.Username)
	}

	taken, err := store.GetUserByUsername(ctx, strings.ToLower(name))
	if err != nil {
		return fmt.Errorf("look up %q: %w", name, err)
	}
	if taken != nil {
		return fmt.Errorf("a user named %q already exists", taken.Username)
	}

	if err := store.UpdateUser(ctx, db.UpdateUserOpts{ID: user.ID, Username: name}); err != nil {
		return fmt.Errorf("rename the user: %w", err)
	}

	// Names are stored in lower case, so read back what is actually there.
	renamed, err := store.GetUserByUsername(ctx, strings.ToLower(name))
	if err != nil || renamed == nil {
		return fmt.Errorf("read the renamed user back: %w", err)
	}

	l.Info().Msgf("Renamed the user %q to %q", user.Username, renamed.Username)
	return nil
}
