package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
)

// ListApiKeys prints the API keys with their id, so one can be deleted by id.
// The keys themselves are printed in full: the settings page shows them as well,
// and they are what a scrobbler has to be configured with.
func ListApiKeys(getenv func(string) string, w io.Writer, version, commit string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("ListApiKeys: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("ListApiKeys: %w", err)
	}
	defer store.Close(ctx)

	keys, err := store.GetAllApiKeys(ctx)
	if err != nil {
		return fmt.Errorf("ListApiKeys: %w", err)
	}
	if len(keys) == 0 {
		fmt.Fprintln(w, "There is no API key.")
		return nil
	}
	return writeApiKeys(w, keys)
}

// writeApiKeys renders the table; separated from the database so a test can hand
// in its own keys.
func writeApiKeys(w io.Writer, keys []models.ApiKey) error {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "ID\tLABEL\tUSER\tCREATED (UTC)\tKEY")
	for _, k := range keys {
		fmt.Fprintf(table, "%d\t%s\t%d\t%s\t%s\n",
			k.ID, k.Label, k.UserID, k.CreatedAt.UTC().Format("2006-01-02 15:04:05"), k.Key)
	}
	return table.Flush()
}

// AddApiKey creates an API key for the admin user and prints it. The key is only
// shown once — this output is what to copy into a client.
func AddApiKey(getenv func(string) string, w io.Writer, version, commit, label string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("AddApiKey: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("AddApiKey: %w", err)
	}
	defer store.Close(ctx)

	if err := addApiKeyData(ctx, l, store, w, label); err != nil {
		return fmt.Errorf("AddApiKey: %w", err)
	}
	return nil
}

// addApiKeyData is the part that talks to the database, separated so a test can
// hand in its own store.
func addApiKeyData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, label string) error {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "API key"
	}

	// There is no session here, so the key belongs to the admin of the instance —
	// the only user whose keys the commands list and delete.
	user, err := store.GetAdminUser(ctx)
	if err != nil {
		return fmt.Errorf("read the admin user: %w", err)
	}
	if user == nil {
		return fmt.Errorf("no admin user found, start the server once to create it")
	}

	key, err := utils.GenerateRandomString(48)
	if err != nil {
		return fmt.Errorf("generate the key: %w", err)
	}

	saved, err := store.SaveApiKey(ctx, db.SaveApiKeyOpts{UserID: user.ID, Key: key, Label: label})
	if err != nil {
		return fmt.Errorf("save the key: %w", err)
	}

	l.Info().Msgf("Created the api key %q (%d) for user %q", saved.Label, saved.ID, user.Username)
	return writeApiKeys(w, []models.ApiKey{*saved})
}

// RenameApiKey changes the label of an API key, which is what the commands and
// the web interface show instead of the secret.
func RenameApiKey(getenv func(string) string, w io.Writer, version, commit string, id int32, label string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("RenameApiKey: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("RenameApiKey: %w", err)
	}
	defer store.Close(ctx)

	if err := renameApiKeyData(ctx, l, store, id, label); err != nil {
		return fmt.Errorf("RenameApiKey: %w", err)
	}
	return nil
}

// renameApiKeyData is the part that talks to the database, separated so a test
// can hand in its own store.
func renameApiKeyData(ctx context.Context, l *zerolog.Logger, store db.DB, id int32, label string) error {
	label = strings.TrimSpace(label)
	if label == "" {
		return errors.New("the label must not be blank")
	}

	// The store scopes the update to a user id, and there is no session here, so
	// take the owner from the key itself. Without that the update would touch no
	// row and report success.
	keys, err := store.GetAllApiKeys(ctx)
	if err != nil {
		return fmt.Errorf("read the api keys: %w", err)
	}
	var key *models.ApiKey
	for i := range keys {
		if keys[i].ID == id {
			key = &keys[i]
			break
		}
	}
	if key == nil {
		return fmt.Errorf("no api key with id %d, see list-apikeys", id)
	}

	if key.Label == label {
		l.Info().Msgf("The api key %d is already called %q", id, label)
		return nil
	}

	if err := store.UpdateApiKeyLabel(ctx, db.UpdateApiKeyLabelOpts{
		UserID: key.UserID,
		ID:     id,
		Label:  label,
	}); err != nil {
		return fmt.Errorf("rename the api key %d: %w", id, err)
	}

	l.Info().Msgf("Renamed the api key %d from %q to %q", id, key.Label, label)
	return nil
}

// DeleteApiKey deletes one API key by its id.
func DeleteApiKey(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id int32, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("DeleteApiKey: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("DeleteApiKey: %w", err)
	}
	defer store.Close(ctx)

	if err := deleteApiKeyData(ctx, l, store, w, confirm, id, force); err != nil {
		return fmt.Errorf("DeleteApiKey: %w", err)
	}
	return nil
}

// deleteApiKeyData is the part that talks to the database, separated so a test
// can hand in its own store.
func deleteApiKeyData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, id int32, force bool) error {
	keys, err := store.GetAllApiKeys(ctx)
	if err != nil {
		return fmt.Errorf("read the api keys: %w", err)
	}

	var found *models.ApiKey
	for i := range keys {
		if keys[i].ID == id {
			found = &keys[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("no api key with id %d, %q lists them", id, "raigeki list-apikeys")
	}

	question := fmt.Sprintf("This deletes the api key %q (%d). A client that uses it stops working.", found.Label, found.ID)
	ok, err := confirmed(w, confirm, force, question, "DELETE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	if err := store.DeleteApiKey(ctx, id); err != nil {
		return fmt.Errorf("delete api key %d: %w", id, err)
	}
	l.Info().Msgf("Deleted the api key %q (%d)", found.Label, found.ID)
	return nil
}
