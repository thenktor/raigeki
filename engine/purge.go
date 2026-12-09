package engine

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/internal/db"
)

// errNothingDeleted is returned when the user did not confirm; nothing has been
// touched at that point.
var errNothingDeleted = errors.New("nothing was deleted")

// errNothingChanged is the same for a command that overwrites instead of
// deleting; what it would have changed is untouched.
var errNothingChanged = errors.New("nothing was changed")

// PurgeDatabase deletes all listening data: the listens and with them every
// track, album and artist. Users, API keys and settings stay.
func PurgeDatabase(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("PurgeDatabase: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("PurgeDatabase: %w", err)
	}
	defer store.Close(ctx)

	if err := purgeData(ctx, l, store, w, confirm, force); err != nil {
		return fmt.Errorf("PurgeDatabase: %w", err)
	}
	return nil
}

// purgeData is the part that talks to the database, separated so a test can
// hand in its own store.
func purgeData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, force bool) error {
	// TimeframeToTimeRange needs a range; FromUnix 1 covers everything a listen
	// can have.
	all := db.Timeframe{FromUnix: 1, ToUnix: time.Now().Unix()}
	listens, err := store.CountListens(ctx, all)
	if err != nil {
		return fmt.Errorf("count listens: %w", err)
	}
	if listens == 0 {
		l.Info().Msg("There is no listening data to purge")
		return nil
	}

	question := fmt.Sprintf("This deletes %d listens and with them every track, album and artist.", listens)
	ok, err := confirmed(w, confirm, force, question, "PURGE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	if err := store.PurgeAllData(ctx); err != nil {
		return fmt.Errorf("purge: %w", err)
	}
	l.Info().Msgf("Deleted %d listens and with them every track, album and artist", listens)
	return nil
}

// confirmed asks for the given word unless force is set. An empty answer, a
// closed input or anything else means no. The caller phrases the question, so
// a delete and a merge can ask in their own words.
func confirmed(w io.Writer, confirm io.Reader, force bool, question, word string) (bool, error) {
	if force {
		return true, nil
	}

	fmt.Fprintln(w, question)
	fmt.Fprintf(w, "Type %s to continue: ", word)

	answer, err := bufio.NewReader(confirm).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read confirmation: %w", err)
	}
	return strings.TrimSpace(answer) == word, nil
}
