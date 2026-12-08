package engine

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// ListApiKeys prints the API keys with their id, so one can be deleted by id.
// The keys themselves are printed in full: the settings page shows them as well,
// and they are what a scrobbler has to be configured with.
func ListApiKeys(getenv func(string) string, w io.Writer, version, commit string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("ListApiKeys: %w", err)
	}

	store := connectDB(l)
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

// DeleteApiKey deletes one API key by its id.
func DeleteApiKey(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id int32, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("DeleteApiKey: %w", err)
	}

	store := connectDB(l)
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
