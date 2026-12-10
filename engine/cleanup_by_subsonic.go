package engine

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/images"
)

// MusicServerLookup is what the cleanup needs from the music server: the names its
// search came back with. The comparison belongs here and not in the client, because
// how loose it is belongs to the command line — and it decides about a deletion.
type MusicServerLookup interface {
	ArtistNames(ctx context.Context, name string) ([]string, error)
	AlbumHits(ctx context.Context, name string) ([]images.SearchHit, error)
	SongHits(ctx context.Context, title string) ([]images.SearchHit, error)
}

const (
	// cleanupMaxErrors is how many failing requests in a row end the run. A server
	// that is down must not turn the whole library into deletion candidates.
	cleanupMaxErrors = 5
	// cleanupConfirmThreshold is where the confirmation word gets longer: up to ten
	// listens the run asks for DELETE, above that for DELETE_MORE_THAN_10. The
	// number of listens is the only measure of what a mistake would cost.
	cleanupConfirmThreshold = 10
	// cleanupDefaultKind is what the command cleans without -kind: the kind with the
	// most leftovers, and the one where a name is the strongest evidence.
	cleanupDefaultKind = "artist"
)

// cleanupKind is one kind the command can clean: how its candidates are read, how
// they are compared, and how one of them is deleted.
type cleanupKind struct {
	noun       string
	pluralNoun string
	// candidates reads the entries of this kind under the threshold.
	candidates func(ctx context.Context, store db.DB, maxListens int64) ([]db.CleanupCandidate, error)
	// known asks the music server and compares: an entry counts as known when one of
	// the hits carries its name and, for albums and tracks, its artist.
	known  func(ctx context.Context, lookup MusicServerLookup, c db.CleanupCandidate, loose int) (bool, error)
	column string
	line   func(c db.CleanupCandidate) string
	// del is the store call of the matching delete-… command, so a removal here
	// takes exactly what that command would.
	del     func(ctx context.Context, store db.DB, id int32) error
	delName string
}

var cleanupKinds = map[string]cleanupKind{
	"artist": {
		noun:       "artist",
		pluralNoun: "artists",
		candidates: func(ctx context.Context, store db.DB, maxListens int64) ([]db.CleanupCandidate, error) {
			return store.ArtistsWithAtMostListens(ctx, maxListens)
		},
		known: func(ctx context.Context, lookup MusicServerLookup, c db.CleanupCandidate, loose int) (bool, error) {
			names, err := lookup.ArtistNames(ctx, c.Name)
			if err != nil {
				return false, err
			}
			for _, name := range names {
				if fold(name, loose) == fold(c.Name, loose) {
					return true, nil
				}
			}
			return false, nil
		},
		column:  "ARTIST",
		line:    func(c db.CleanupCandidate) string { return fmt.Sprintf("%d\t%d\t%s", c.Listens, c.ID, c.Name) },
		del:     func(ctx context.Context, store db.DB, id int32) error { return store.DeleteArtist(ctx, id) },
		delName: "delete-artist",
	},
	"album": {
		noun:       "album",
		pluralNoun: "albums",
		candidates: func(ctx context.Context, store db.DB, maxListens int64) ([]db.CleanupCandidate, error) {
			return store.AlbumsWithAtMostListens(ctx, maxListens)
		},
		known: func(ctx context.Context, lookup MusicServerLookup, c db.CleanupCandidate, loose int) (bool, error) {
			hits, err := lookup.AlbumHits(ctx, c.Name)
			if err != nil {
				return false, err
			}
			for _, hit := range hits {
				if fold(hit.Title, loose) != fold(c.Name, loose) {
					continue
				}
				// A compilation is credited to its many artists here and to
				// "Various Artists" on the server, so comparing the artist would
				// mark every one of them unknown. The title decides alone — which
				// can only keep an album, never delete one.
				if c.Compilation || fold(hit.Artist, loose) == fold(c.Artist, loose) {
					return true, nil
				}
			}
			return false, nil
		},
		column: "ALBUM\tARTIST",
		line: func(c db.CleanupCandidate) string {
			return fmt.Sprintf("%d\t%d\t%s\t%s", c.Listens, c.ID, c.Name, c.Artist)
		},
		del:     func(ctx context.Context, store db.DB, id int32) error { return store.DeleteAlbum(ctx, id) },
		delName: "delete-album",
	},
	"track": {
		noun:       "track",
		pluralNoun: "tracks",
		candidates: func(ctx context.Context, store db.DB, maxListens int64) ([]db.CleanupCandidate, error) {
			return store.TracksWithAtMostListens(ctx, maxListens)
		},
		known: func(ctx context.Context, lookup MusicServerLookup, c db.CleanupCandidate, loose int) (bool, error) {
			hits, err := lookup.SongHits(ctx, c.Name)
			if err != nil {
				return false, err
			}
			for _, hit := range hits {
				if fold(hit.Title, loose) == fold(c.Name, loose) && fold(hit.Artist, loose) == fold(c.Artist, loose) {
					return true, nil
				}
			}
			return false, nil
		},
		column: "TRACK\tARTIST",
		line: func(c db.CleanupCandidate) string {
			return fmt.Sprintf("%d\t%d\t%s\t%s", c.Listens, c.ID, c.Name, c.Artist)
		},
		del:     func(ctx context.Context, store db.DB, id int32) error { return store.DeleteTrack(ctx, id) },
		delName: "delete-track",
	},
}

// CleanupKinds lists what -kind accepts for cleanup-by-subsonic.
func CleanupKinds() string {
	keys := make([]string, 0, len(cleanupKinds))
	for k := range cleanupKinds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

// CleanupBySubsonic deletes the entries that have hardly any listens and that the
// music server does not know: the leftovers of a wrong scrobble, or of an import
// that brought names the library never had.
func CleanupBySubsonic(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit, kind string, maxListens int64, loose int, limit int32, force, showAll bool) error {
	if maxListens < 0 {
		return fmt.Errorf("CleanupBySubsonic: a negative number of listens is no threshold")
	}
	if limit < 0 {
		return fmt.Errorf("CleanupBySubsonic: a negative limit is no number of entries")
	}
	if kind == "" {
		kind = cleanupDefaultKind
	}
	set, ok := cleanupKinds[kind]
	if !ok {
		return fmt.Errorf("CleanupBySubsonic: unknown kind %q, use one of %s", kind, CleanupKinds())
	}
	if loose < looseNone || loose > looseDiacritics {
		return fmt.Errorf("CleanupBySubsonic: unknown loose level %d, use one of %d, %d, %d", loose, looseNone, loosePunctuation, looseDiacritics)
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("CleanupBySubsonic: %w", err)
	}

	// The server initialises the image sources at startup; a command has to do it
	// itself before it can ask the music server anything.
	images.Initialize(images.ImageSourceOpts{
		UserAgent:      cfg.UserAgent(),
		EnableSubsonic: cfg.SubsonicEnabled(),
	})
	if !images.SubsonicConfigured() {
		return fmt.Errorf("CleanupBySubsonic: no music server is configured, %s and %s are needed", cfg.SUBSONIC_URL_ENV, cfg.SUBSONIC_PARAMS_ENV)
	}
	client := images.NewSubsonicClient()
	defer client.Shutdown()

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("CleanupBySubsonic: %w", err)
	}
	defer store.Close(ctx)

	if err := cleanupBySubsonicData(ctx, l, store, w, confirm, client, kind, set, maxListens, loose, limit, force, showAll); err != nil {
		return fmt.Errorf("CleanupBySubsonic: %w", err)
	}
	return nil
}

// cleanupBySubsonicData is the part that asks and deletes, separated so a test can
// hand in its own store and its own music server.
func cleanupBySubsonicData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, lookup MusicServerLookup, kind string, set cleanupKind, maxListens int64, loose int, limit int32, force, showAll bool) error {
	candidates, err := set.candidates(ctx, store, maxListens)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		fmt.Fprintf(w, "No %s has %s or fewer.\n", set.noun, pluralListens(maxListens))
		return nil
	}

	// -limit bounds what one run asks the music server about, so a library with
	// thousands of leftovers can be looked at in pieces. The candidates come
	// ordered by listens and name, so the first ones are the likeliest leftovers.
	total := len(candidates)
	if limit > 0 && int(limit) < total {
		candidates = candidates[:limit]
	}

	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(table, "Music server\t%s\n", cfg.SubsonicUrl())
	fmt.Fprintf(table, "%s\t%s\n", cfg.SUBSONIC_PARAMS_ENV, maskParams(cfg.SubsonicParams()))
	fmt.Fprintf(table, "Kind\t%s\n", kind)
	fmt.Fprintf(table, "Threshold\tat most %s\n", pluralListens(maxListens))
	fmt.Fprintf(table, "Limit\t%s\n", limitDescription(limit, set))
	fmt.Fprintf(table, "Comparison\t%s\n", looseDescription(loose))
	if err := table.Flush(); err != nil {
		return err
	}
	if len(candidates) < total {
		fmt.Fprintf(w, "\nAsking the music server about the first %s of %s.\n\n",
			counted(len(candidates), set.noun, set.pluralNoun), counted(total, set.noun, set.pluralNoun))
	} else {
		fmt.Fprintf(w, "\nAsking the music server about %s.\n\n", counted(len(candidates), set.noun, set.pluralNoun))
	}

	decisions, err := checkCandidates(ctx, l, lookup, set, candidates, loose)
	if err != nil {
		return err
	}
	var unknown []db.CleanupCandidate
	for _, d := range decisions {
		if !d.known {
			unknown = append(unknown, d.candidate)
		}
	}
	if len(unknown) == 0 {
		fmt.Fprintf(w, "The music server knows all of them (%s).\n", counted(len(candidates), set.noun, set.pluralNoun))
		writeNotChecked(w, set, total, len(candidates))
		return nil
	}

	writeCleanupCandidates(w, set, decisions, showAll)

	fmt.Fprintf(w, "\n%d of %s %s unknown to the music server.\n",
		len(unknown), counted(len(candidates), set.noun, set.pluralNoun), isAre(len(unknown)))

	word := "DELETE"
	if maxListens > cleanupConfirmThreshold {
		word = "DELETE_MORE_THAN_10"
	}
	// "only they carry" and not a listen count: an album where another artist
	// remains survives, so the listens on it stay as well.
	question := fmt.Sprintf("This deletes %s the music server does not know, together with the albums, tracks and listens that only they carry.",
		counted(len(unknown), set.noun, set.pluralNoun))
	ok, err := confirmed(w, confirm, force, question, word)
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	done := 0
	for _, c := range unknown {
		if err := set.del(ctx, store, c.ID); err != nil {
			l.Err(err).Int32(kind+"_id", c.ID).Str(kind, c.Name).Msg("CleanupBySubsonic: delete failed")
			continue
		}
		done++
		l.Info().Int32(kind+"_id", c.ID).Str(kind, c.Name).Int64("listens", c.Listens).
			Msg("CleanupBySubsonic: deleted")
	}

	fmt.Fprintf(w, "\nDeleted %s.\n", counted(done, set.noun, set.pluralNoun))
	writeNotChecked(w, set, total, len(candidates))
	if done < len(unknown) {
		return fmt.Errorf("%d of %d deletes failed", len(unknown)-done, len(unknown))
	}
	return nil
}

// limitDescription says what -limit did, so the header of the run does not leave the
// reader wondering why only part of the candidates is listed.
func limitDescription(limit int32, set cleanupKind) string {
	if limit <= 0 {
		return "no limit, all of them"
	}
	return "at most " + counted(int(limit), set.noun, set.pluralNoun)
}

// writeNotChecked counts what -limit left for another run. The entries are still
// candidates afterwards, so running the command again continues where this one stopped.
func writeNotChecked(w io.Writer, set cleanupKind, total, checked int) {
	if total <= checked {
		return
	}
	fmt.Fprintf(w, "%s not checked, -limit; run the command again for them.\n",
		counted(total-checked, set.noun, set.pluralNoun))
}

// cleanupDecision is one candidate and what the music server said about it.
type cleanupDecision struct {
	candidate db.CleanupCandidate
	known     bool
}

// checkCandidates asks the music server about every entry and returns what it said,
// in the order it was asked. A run of failures ends the whole thing: after a broken
// server every remaining entry would look unknown.
func checkCandidates(ctx context.Context, l *zerolog.Logger, lookup MusicServerLookup, set cleanupKind, candidates []db.CleanupCandidate, loose int) ([]cleanupDecision, error) {
	var decisions []cleanupDecision
	consecutiveErrs := 0
	started, lastLog := time.Now(), time.Now()
	for i, c := range candidates {
		// Several hundred requests take a while; say where the run is instead of
		// leaving the terminal empty.
		if time.Since(lastLog) >= 5*time.Second {
			l.Info().Msgf("CleanupBySubsonic: %d of %d checked (%s)", i, len(candidates), time.Since(started).Round(time.Second))
			lastLog = time.Now()
		}

		known, err := set.known(ctx, lookup, c, loose)
		if err != nil {
			consecutiveErrs++
			l.Err(err).Str(set.noun, c.Name).Msg("CleanupBySubsonic: the music server did not answer")
			if consecutiveErrs >= cleanupMaxErrors {
				return nil, fmt.Errorf("the music server keeps failing, stopped after %d of %d entries and deleted nothing: %w",
					i+1, len(candidates), err)
			}
			continue
		}
		consecutiveErrs = 0
		decisions = append(decisions, cleanupDecision{candidate: c, known: known})
	}
	return decisions, nil
}

// writeCleanupCandidates prints what the run is about to delete, with the number that
// decided: the listens it would take with it. With showAll it lists every candidate
// and says which of them stay, so the reader can see what the server answered for the
// ones that are kept.
func writeCleanupCandidates(w io.Writer, set cleanupKind, decisions []cleanupDecision, showAll bool) {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(table, "LISTENS\tID\t%s", set.column)
	if showAll {
		fmt.Fprint(table, "\tSTATE")
	}
	fmt.Fprintln(table)
	for _, d := range decisions {
		if !showAll && d.known {
			continue
		}
		fmt.Fprint(table, set.line(d.candidate))
		if showAll {
			state := "delete"
			if d.known {
				state = "kept, the music server knows it"
			}
			fmt.Fprintf(table, "\t%s", state)
		}
		fmt.Fprintln(table)
	}
	table.Flush()
}

// counted writes "1 artist" or "2 artists".
func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// isAre is the verb for a count, so "1 of 2 artists is unknown" reads right.
func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func pluralListens(n int64) string {
	if n == 1 {
		return "1 listen"
	}
	return fmt.Sprintf("%d listens", n)
}
