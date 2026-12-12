package engine

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
)

// IgnoreArtist adds an artist to the list of artists the server drops scrobbles
// of. The name is stored as entered and compared case-insensitively, otherwise
// exactly.
func IgnoreArtist(getenv func(string) string, w io.Writer, version, commit, name, note string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("IgnoreArtist: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("IgnoreArtist: %w", err)
	}
	defer store.Close(ctx)

	return ignoreArtistData(ctx, l, store, w, name, note)
}

// ignoreArtistData is the part that talks to the database, separated so a test can
// hand in its own store.
func ignoreArtistData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, name, note string) error {
	rule, err := saveIgnoredArtist(ctx, store, name, note)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "Ignored artist %q (%d): listens of that artist are dropped from now on.\n", rule.Name, rule.ID)
	return nil
}

// saveIgnoredArtist stores a rule and says when it was already there, so a command
// that adds one as a side effect does not claim it created something.
func saveIgnoredArtist(ctx context.Context, store db.DB, name, note string) (*models.IgnoredArtist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, fmt.Errorf("the name of the artist is missing")
	}

	rule, err := store.SaveIgnoredArtist(ctx, db.SaveIgnoredArtistOpts{Name: name, Note: strings.TrimSpace(note)})
	if err != nil {
		return nil, fmt.Errorf("save the rule: %w", err)
	}
	return rule, nil
}

// ListIgnoredArtists prints the rules with their id.
func ListIgnoredArtists(getenv func(string) string, w io.Writer, version, commit string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("ListIgnoredArtists: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("ListIgnoredArtists: %w", err)
	}
	defer store.Close(ctx)

	rules, err := store.ListIgnoredArtists(ctx)
	if err != nil {
		return fmt.Errorf("ListIgnoredArtists: %w", err)
	}
	return writeIgnoredArtists(w, rules)
}

// writeIgnoredArtists renders the table; separated from the database so a test can
// hand in its own rules.
func writeIgnoredArtists(w io.Writer, rules []models.IgnoredArtist) error {
	if len(rules) == 0 {
		fmt.Fprintln(w, "No artist is ignored.")
		return nil
	}
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "ID\tARTIST\tCREATED (UTC)\tNOTE")
	for _, r := range rules {
		fmt.Fprintf(table, "%d\t%s\t%s\t%s\n",
			r.ID, r.Name, time.Unix(r.CreatedAt, 0).UTC().Format("2006-01-02 15:04:05"), r.Note)
	}
	return table.Flush()
}

// UnignoreArtist removes a rule, so listens of that artist are stored again. The
// listen history was never touched by the rule, only the future was.
func UnignoreArtist(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, id int32, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("UnignoreArtist: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("UnignoreArtist: %w", err)
	}
	defer store.Close(ctx)

	return unignoreArtistData(ctx, l, store, w, confirm, id, force)
}

// unignoreArtistData is the part that talks to the database, separated so a test
// can hand in its own store.
func unignoreArtistData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, id int32, force bool) error {
	rules, err := store.ListIgnoredArtists(ctx)
	if err != nil {
		return fmt.Errorf("read the ignore list: %w", err)
	}
	var found *models.IgnoredArtist
	for i := range rules {
		if rules[i].ID == id {
			found = &rules[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("no ignored artist with id %d, %q lists them", id, "raigeki list-ignored-artists")
	}

	question := fmt.Sprintf("This removes the rule for %q (%d): listens of that artist are stored again.", found.Name, found.ID)
	ok, err := confirmed(w, confirm, force, question, "UNIGNORE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	removed, err := store.DeleteIgnoredArtist(ctx, id)
	if err != nil {
		return fmt.Errorf("remove the rule %d: %w", id, err)
	}
	if removed == nil {
		return errNothingDeleted
	}
	logger.Get().Info().Msgf("Removed the rule for %q (%d)", removed.Name, removed.ID)
	return nil
}
