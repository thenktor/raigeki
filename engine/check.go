package engine

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/db"
)

// Check reports what the cleanup after a merge or a delete is supposed to have
// removed, plus whether the per-track listen counters still agree with the
// listens table. It changes nothing; the exit code says whether something needs
// attention.
func Check(getenv func(string) string, w io.Writer, version, commit string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("Check: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("Check: %w", err)
	}
	defer store.Close(ctx)

	if err := checkData(ctx, l, store, w); err != nil {
		return fmt.Errorf("Check: %w", err)
	}
	return nil
}

// checkData is the part that talks to the database, separated so a test can hand
// in its own store.
func checkData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer) error {
	orphans, err := store.OrphanCounts(ctx)
	if err != nil {
		return err
	}
	counted, total, err := store.ListenCountTotals(ctx)
	if err != nil {
		return fmt.Errorf("compare the listen counters: %w", err)
	}

	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "ORPHANS")
	fmt.Fprintf(table, "tracks without an artist\t%d\n", orphans.TracksWithoutArtists)
	fmt.Fprintf(table, "releases without an artist\t%d\n", orphans.ReleasesWithoutArtists)
	fmt.Fprintf(table, "artists without a track\t%d\n", orphans.ArtistsWithoutTracks)
	fmt.Fprintf(table, "tracks without a listen\t%d\n", orphans.TracksWithoutListens)
	fmt.Fprintln(table, "\nLISTEN COUNTERS")
	fmt.Fprintf(table, "sum of tracks.listen_count\t%d\n", counted)
	fmt.Fprintf(table, "listens in the table\t%d\n", total)
	if err := table.Flush(); err != nil {
		return err
	}

	// A track without a listen is not broken: it is waiting for one, or a merge
	// has yet to remove it.
	if orphans.Broken() == 0 && counted == total {
		l.Info().Msg("Check: nothing to report")
		fmt.Fprintln(w, "\nNothing to report.")
		return nil
	}

	if orphans.Broken() > 0 {
		fmt.Fprintf(w, "\n%d rows have no place in the library any more; nothing removes them on its own.\n", orphans.Broken())
	}
	if counted != total {
		fmt.Fprintf(w, "The counters are off by %d; the server repairs them on start and every hour.\n", counted-total)
	}
	return fmt.Errorf("%d orphaned rows, %d listens counted against %d stored", orphans.Broken(), counted, total)
}
