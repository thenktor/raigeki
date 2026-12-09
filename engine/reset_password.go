package engine

import (
	"errors"
	"fmt"
	"io"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/utils"
)

func ResetPassword(getenv func(string) string, w io.Writer, version, commit string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("ResetPassword: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("ResetPassword: %w", err)
	}
	defer store.Close(ctx)

	user, err := store.GetAdminUser(ctx)
	if err != nil {
		return fmt.Errorf("ResetPassword: failed to get admin user: %w", err)
	}
	if user == nil {
		return errors.New("ResetPassword: no admin user found")
	}

	newPassword, err := utils.GenerateRandomString(16)
	if err != nil {
		return fmt.Errorf("ResetPassword: failed to generate password: %w", err)
	}

	if err := store.UpdateUser(ctx, db.UpdateUserOpts{
		ID:       user.ID,
		Password: newPassword,
	}); err != nil {
		return fmt.Errorf("ResetPassword: failed to update password: %w", err)
	}
	// A reset is what you do when you lost control of the account, so every
	// existing session has to go.
	if err := store.DeleteUserSessions(ctx, user.ID, uuid.Nil); err != nil {
		return fmt.Errorf("ResetPassword: failed to invalidate sessions: %w", err)
	}

	l.Info().Msgf("Password for '%s' has been reset. New password: %s", user.Username, newPassword)
	return nil
}
