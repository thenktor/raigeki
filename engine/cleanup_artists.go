package engine

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/images"
)

// ArtistLookup is what the cleanup needs from the music server: does it know an
// artist under that name? The server is the instance owner's own library, so the
// one place that can tell whether a name is real.
type ArtistLookup interface {
	KnowsArtist(ctx context.Context, name string) (bool, error)
}

const (
	// cleanupMaxErrors is how many failing requests in a row end the run. A server
	// that is down must not turn the whole library into deletion candidates.
	cleanupMaxErrors = 5
	// cleanupConfirmThreshold is where the confirmation word gets longer: up to ten
	// listens the run asks for DELETE, above that for DELETE_MORE_THAN_10. The
	// number of listens is the only measure of what a mistake would cost.
	cleanupConfirmThreshold = 10
)

// CleanupArtists deletes the artists that have hardly any listens and that the
// music server does not know: the leftovers of a wrong scrobble, or of an import
// that brought names the library never had.
func CleanupArtists(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, maxListens int64, force bool) error {
	if maxListens < 0 {
		return fmt.Errorf("CleanupArtists: a negative number of listens is no threshold")
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("CleanupArtists: %w", err)
	}

	// The server initialises the image sources at startup; a command has to do it
	// itself before it can ask the music server anything.
	images.Initialize(images.ImageSourceOpts{
		UserAgent:      cfg.UserAgent(),
		EnableSubsonic: cfg.SubsonicEnabled(),
	})
	if !images.SubsonicConfigured() {
		return fmt.Errorf("CleanupArtists: no music server is configured, %s and %s are needed", cfg.SUBSONIC_URL_ENV, cfg.SUBSONIC_PARAMS_ENV)
	}
	client := images.NewSubsonicClient()
	defer client.Shutdown()

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("CleanupArtists: %w", err)
	}
	defer store.Close(ctx)

	if err := cleanupArtistsData(ctx, l, store, w, confirm, client, maxListens, force); err != nil {
		return fmt.Errorf("CleanupArtists: %w", err)
	}
	return nil
}

// cleanupArtistsData is the part that asks and deletes, separated so a test can
// hand in its own store and its own music server.
func cleanupArtistsData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, lookup ArtistLookup, maxListens int64, force bool) error {
	artists, err := store.ArtistsWithAtMostListens(ctx, maxListens)
	if err != nil {
		return err
	}
	if len(artists) == 0 {
		fmt.Fprintf(w, "No artist has %s or fewer.\n", pluralListens(maxListens))
		return nil
	}

	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(table, "Music server\t%s\n", cfg.SubsonicUrl())
	fmt.Fprintf(table, "%s\t%s\n", cfg.SUBSONIC_PARAMS_ENV, maskParams(cfg.SubsonicParams()))
	fmt.Fprintf(table, "Threshold\tat most %s\n", pluralListens(maxListens))
	if err := table.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(w, "\nAsking the music server about %s.\n\n", pluralArtists(len(artists)))

	unknown, err := unknownArtists(ctx, l, lookup, artists)
	if err != nil {
		return err
	}
	if len(unknown) == 0 {
		fmt.Fprintf(w, "The music server knows all %s.\n", pluralArtists(len(artists)))
		return nil
	}

	writeCleanupCandidates(w, unknown)

	fmt.Fprintf(w, "\n%d of %s are unknown to the music server.\n", len(unknown), pluralArtists(len(artists)))

	word := "DELETE"
	if maxListens > cleanupConfirmThreshold {
		word = "DELETE_MORE_THAN_10"
	}
	// "only they carry" and not a listen count: an album where another artist
	// remains survives, so the listens on it stay as well.
	question := fmt.Sprintf("This deletes %s the music server does not know, together with the albums, tracks and listens that only they carry.",
		pluralArtists(len(unknown)))
	ok, err := confirmed(w, confirm, force, question, word)
	if err != nil {
		return err
	}
	if !ok {
		return errNothingDeleted
	}

	done := 0
	for _, a := range unknown {
		if err := store.DeleteArtist(ctx, a.ID); err != nil {
			l.Err(err).Int32("artist_id", a.ID).Str("artist", a.Name).Msg("CleanupArtists: delete failed")
			continue
		}
		done++
		l.Info().Int32("artist_id", a.ID).Str("artist", a.Name).Int64("listens", a.Listens).
			Msg("CleanupArtists: deleted")
	}

	fmt.Fprintf(w, "\nDeleted %s.\n", pluralArtists(done))
	if done < len(unknown) {
		return fmt.Errorf("%d of %d deletes failed", len(unknown)-done, len(unknown))
	}
	return nil
}

// unknownArtists asks the music server about every name and returns the ones it
// does not have. A run of failures ends the whole thing: after a broken server
// every remaining artist would look unknown.
func unknownArtists(ctx context.Context, l *zerolog.Logger, lookup ArtistLookup, artists []db.ArtistListens) ([]db.ArtistListens, error) {
	var unknown []db.ArtistListens
	consecutiveErrs := 0
	started, lastLog := time.Now(), time.Now()
	for i, a := range artists {
		// Several hundred requests take a while; say where the run is instead of
		// leaving the terminal empty.
		if time.Since(lastLog) >= 5*time.Second {
			l.Info().Msgf("CleanupArtists: %d of %d checked (%s)", i, len(artists), time.Since(started).Round(time.Second))
			lastLog = time.Now()
		}

		known, err := lookup.KnowsArtist(ctx, a.Name)
		if err != nil {
			consecutiveErrs++
			l.Err(err).Str("artist", a.Name).Msg("CleanupArtists: the music server did not answer")
			if consecutiveErrs >= cleanupMaxErrors {
				return nil, fmt.Errorf("the music server keeps failing, stopped after %d of %d artists and deleted nothing: %w",
					i+1, len(artists), err)
			}
			continue
		}
		consecutiveErrs = 0
		if !known {
			unknown = append(unknown, a)
		}
	}
	return unknown, nil
}

// writeCleanupCandidates prints what the run is about to delete, with the number
// that decided: the listens it would take with it.
func writeCleanupCandidates(w io.Writer, artists []db.ArtistListens) {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(table, "LISTENS\tID\tARTIST\n")
	for _, a := range artists {
		fmt.Fprintf(table, "%d\t%d\t%s\n", a.Listens, a.ID, a.Name)
	}
	table.Flush()
}

func pluralArtists(n int) string {
	if n == 1 {
		return "1 artist"
	}
	return fmt.Sprintf("%d artists", n)
}

func pluralListens(n int64) string {
	if n == 1 {
		return "1 listen"
	}
	return fmt.Sprintf("%d listens", n)
}
