package engine

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/db"
)

// Check reports what the cleanup after a merge or a delete is supposed to have
// removed, plus whether the per-track listen counters still agree with the
// listens table. It changes nothing; the exit code says whether something needs
// attention. With verbose it lists the rows the counts are made of, so a reader
// does not have to query the database to find out which ones they are.
func Check(getenv func(string) string, w io.Writer, version, commit string, verbose bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("Check: %w", err)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("Check: %w", err)
	}
	defer store.Close(ctx)

	if err := checkData(ctx, l, store, w, verbose); err != nil {
		return fmt.Errorf("Check: %w", err)
	}
	return nil
}

// checkData is the part that talks to the database, separated so a test can hand
// in its own store.
func checkData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, verbose bool) error {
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
	fmt.Fprintf(table, "albums without an artist\t%d\n", orphans.AlbumsWithoutArtists)
	fmt.Fprintf(table, "albums without a track\t%d\n", orphans.AlbumsWithoutTracks)
	fmt.Fprintf(table, "artists without a track\t%d\n", orphans.ArtistsWithoutTracks)
	fmt.Fprintf(table, "tracks without a listen\t%d\n", orphans.TracksWithoutListens)
	fmt.Fprintln(table, "\nLISTEN COUNTERS")
	fmt.Fprintf(table, "sum of tracks.listen_count\t%d\n", counted)
	fmt.Fprintf(table, "listens in the table\t%d\n", total)
	if err := table.Flush(); err != nil {
		return err
	}
	if verbose {
		if err := writeOrphanRows(ctx, store, w); err != nil {
			return err
		}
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

// writeOrphanRows prints the rows behind the counts, one table per kind and none
// for a kind that is empty: the lists are there to act on, not to fill the output.
func writeOrphanRows(ctx context.Context, store db.DB, w io.Writer) error {
	rows, err := store.OrphanRows(ctx)
	if err != nil {
		return fmt.Errorf("list the rows behind the counts: %w", err)
	}

	var blocks []string
	add := func(title, header string, rows []db.OrphanRow, line func(db.OrphanRow) string) {
		if len(rows) == 0 {
			return
		}
		blocks = append(blocks, orphanTable(title, header, rows, line))
	}
	add("TRACKS WITHOUT AN ARTIST", "LISTENS\tID\tTRACK\tALBUM", rows.TracksWithoutArtists,
		func(r db.OrphanRow) string { return fmt.Sprintf("%d\t%d\t%s\t%s", r.Count, r.ID, r.Name, r.Group) })
	add("ALBUMS WITHOUT AN ARTIST", "TRACKS\tID\tALBUM", rows.AlbumsWithoutArtists,
		func(r db.OrphanRow) string { return fmt.Sprintf("%d\t%d\t%s", r.Count, r.ID, r.Name) })
	add("ALBUMS WITHOUT A TRACK", "ID\tALBUM\tARTIST", rows.AlbumsWithoutTracks,
		func(r db.OrphanRow) string { return fmt.Sprintf("%d\t%s\t%s", r.ID, r.Name, r.Group) })
	add("ARTISTS WITHOUT A TRACK", "ID\tARTIST", rows.ArtistsWithoutTracks,
		func(r db.OrphanRow) string { return fmt.Sprintf("%d\t%s", r.ID, r.Name) })
	add("TRACKS WITHOUT A LISTEN", "ID\tTRACK\tALBUM", rows.TracksWithoutListens,
		func(r db.OrphanRow) string { return fmt.Sprintf("%d\t%s\t%s", r.ID, r.Name, r.Group) })
	// nothing to list is not worth a line
	if len(blocks) == 0 {
		return nil
	}
	_, err = fmt.Fprint(w, "\n"+strings.Join(blocks, "\n"))
	return err
}

// orphanTable is one of those tables, aligned by tabwriter.
func orphanTable(title, header string, rows []db.OrphanRow, line func(db.OrphanRow) string) string {
	var out strings.Builder
	table := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, title)
	fmt.Fprintln(table, header)
	for _, r := range rows {
		fmt.Fprintln(table, line(r))
	}
	table.Flush()
	return out.String()
}
