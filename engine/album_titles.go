package engine

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/metasrc"
)

// songLookup is what the music server has to answer for one album: which album the
// file behind its track is on. metasrc.SongByMBID and metasrc.SongByTitle are the real
// thing — package functions over a client that is initialised once — so the command
// takes the lookup as a parameter and a test can hand in its own.
type songLookup interface {
	ByMBID(ctx context.Context, mbid uuid.UUID) (metasrc.Song, bool, error)
	ByTitle(ctx context.Context, title, artist, album string) (metasrc.Song, bool, error)
}

// imagesSongs is the lookup of the instance: the Subsonic client, reached through the
// package functions the image sources use as well.
type imagesSongs struct{}

func (imagesSongs) ByMBID(ctx context.Context, mbid uuid.UUID) (metasrc.Song, bool, error) {
	return metasrc.SongByMBID(ctx, mbid)
}

func (imagesSongs) ByTitle(ctx context.Context, title, artist, album string) (metasrc.Song, bool, error) {
	return metasrc.SongByTitle(ctx, title, artist, album)
}

// albumTitleMaxErrors stops the run when MusicBrainz keeps failing, the same
// threshold the backfills use.
const albumTitleMaxErrors = 10

// albumTitleOutcome says what the report found for one album.
type albumTitleOutcome string

const (
	// outcomeRename: MusicBrainz knows a different title.
	outcomeRename albumTitleOutcome = "rename"
	// outcomeSame: the album is named like its track because that is its name —
	// a single. Nothing to do.
	outcomeSame albumTitleOutcome = "same"
	// outcomeSuspicious: the release names other artists, so the ID on the album
	// may be wrong. Nothing is renamed on a guess.
	outcomeSuspicious albumTitleOutcome = "artist does not match"
	// outcomeTwin: an album of the same artist already has the correct title;
	// renaming would create two albums with one name.
	outcomeTwin albumTitleOutcome = "target exists"
	// outcomeFailed: the source did not answer.
	outcomeFailed albumTitleOutcome = "lookup failed"
	// outcomeNotFound: the music server does not know the track.
	outcomeNotFound albumTitleOutcome = "not in the library"
	// outcomeNoAlbumTag: the server knows the track, but its file carries no album
	// name — there is nothing to rename to.
	outcomeNoAlbumTag albumTitleOutcome = "no album tag"
)

// albumTitleSource names where the corrected name came from, and is what -source
// accepts: the flag and the note in the report cannot drift apart this way.
type albumTitleSource string

const (
	sourceMusicBrainz albumTitleSource = "musicbrainz"
	sourceSubsonic    albumTitleSource = "subsonic"
)

// AlbumTitleSources lists what -source accepts, for the help text.
func AlbumTitleSources() string {
	return string(sourceMusicBrainz) + ", " + string(sourceSubsonic)
}

// albumTitleSourceUse answers whether the source is the music server, and refuses a
// value that is neither of the two.
func albumTitleSourceUse(source string) (useSubsonic bool, err error) {
	switch albumTitleSource(source) {
	case sourceMusicBrainz:
		return false, nil
	case sourceSubsonic:
		return true, nil
	}
	return false, fmt.Errorf("unknown source %q, use one of %s", source, AlbumTitleSources())
}

// albumTitleCheck is one row of the report.
type albumTitleCheck struct {
	album   db.AlbumNamedAfterTrack
	found   string
	source  albumTitleSource
	outcome albumTitleOutcome
	twinID  int32
	err     error
}

// FixAlbumTitles looks up the albums that an import named after their only track
// and corrects the name from MusicBrainz. Without fixIt it only reports.
func FixAlbumTitles(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, fixIt, merge bool, source string, force, showAll bool, limit int32) error {
	useSubsonic, err := albumTitleSourceUse(source)
	if err != nil {
		return fmt.Errorf("FixAlbumTitles: %w", err)
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("FixAlbumTitles: %w", err)
	}

	if useSubsonic {
		// The server initialises the image sources at startup; a command has to do
		// it itself before it can ask the music server anything.
		metasrc.Initialize(metasrc.ImageSourceOpts{
			UserAgent:      cfg.UserAgent(),
			EnableSubsonic: cfg.SubsonicEnabled(),
		})
		if !metasrc.SubsonicConfigured() {
			return fmt.Errorf("FixAlbumTitles: no music server is configured, %s and %s are needed", cfg.SUBSONIC_URL_ENV, cfg.SUBSONIC_PARAMS_ENV)
		}
	}
	if !useSubsonic && cfg.MusicBrainzDisabled() {
		return fmt.Errorf("FixAlbumTitles: MusicBrainz is disabled with %s", cfg.DISABLE_MUSICBRAINZ_ENV)
	}

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("FixAlbumTitles: %w", err)
	}
	defer store.Close(ctx)

	if err := fixAlbumTitlesData(ctx, l, store, w, confirm, mbz.NewMusicBrainzClient(), imagesSongs{}, fixIt, merge, source, force, showAll, limit); err != nil {
		return fmt.Errorf("FixAlbumTitles: %w", err)
	}
	return nil
}

// FixAlbumTitlesData exposes the deciding part for tests that need the file
// database, where MergeAlbums can do its work.
func FixAlbumTitlesData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, mbzc mbz.MusicBrainzCaller, fixIt, merge bool) error {
	return fixAlbumTitlesData(ctx, l, store, w, confirm, mbzc, imagesSongs{}, fixIt, merge, string(sourceMusicBrainz), false, false, 0)
}

// writeAlbumTitleConfig prints what the run uses before it starts. The credentials
// of the music server are masked: the line ends up in logs and tickets, and the
// parameters are the instance's key.
func writeAlbumTitleConfig(w io.Writer, useSubsonic bool) {
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if useSubsonic {
		fmt.Fprintf(table, "Source\tmusic server (Subsonic API)\n")
		fmt.Fprintf(table, "%s\t%s\n", cfg.SUBSONIC_URL_ENV, cfg.SubsonicUrl())
		fmt.Fprintf(table, "%s\t%s\n", cfg.SUBSONIC_PARAMS_ENV, maskParams(cfg.SubsonicParams()))
		fmt.Fprintf(table, "%s\t%g/s\n", cfg.SUBSONIC_RATE_LIMIT_ENV, cfg.SubsonicRateLimit())
	} else {
		fmt.Fprintf(table, "Source\tMusicBrainz\n")
		fmt.Fprintf(table, "%s\t%g/s\n", cfg.MUSICBRAINZ_RATE_LIMIT_ENV, cfg.MusicBrainzRateLimit())
	}
	table.Flush()
	fmt.Fprintln(w)
}

// maskParams keeps the names of the authentication parameters and hides their
// values: "apiKey=nds_…" instead of the key.
func maskParams(params string) string {
	if strings.TrimSpace(params) == "" {
		return "(not set)"
	}
	parts := strings.Split(params, "&")
	for i, part := range parts {
		key, value, found := strings.Cut(part, "=")
		if !found {
			parts[i] = key + "=…"
			continue
		}
		parts[i] = key + "=" + firstRunes(value, 4) + "…"
	}
	return strings.Join(parts, "&")
}

// firstRunes returns at most n runes, for a masked value.
func firstRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

// fixAlbumTitlesData is the part that decides and writes, separated so a test can
// hand in its own store and caller.
func fixAlbumTitlesData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, mbzc mbz.MusicBrainzCaller, songs songLookup, fixIt, merge bool, source string, force, showAll bool, limit int32) error {
	useSubsonic, err := albumTitleSourceUse(source)
	if err != nil {
		return err
	}

	albums, err := store.AlbumsNamedAfterTheirTrack(ctx, limit, !useSubsonic)
	if err != nil {
		return err
	}
	if len(albums) == 0 {
		fmt.Fprintln(w, "No album is named after its only track.")
		return nil
	}

	writeAlbumTitleConfig(w, useSubsonic)

	checks := make([]albumTitleCheck, 0, len(albums))
	consecutiveErrs := 0
	started, lastLog := time.Now(), time.Now()
	for i, album := range albums {
		// A run over a thousand albums takes a minute; say where it is instead of
		// leaving the terminal empty.
		if time.Since(lastLog) >= 5*time.Second {
			l.Info().Msgf("FixAlbumTitles: %d of %d checked (%s)", i, len(albums), time.Since(started).Round(time.Second))
			lastLog = time.Now()
		}
		if consecutiveErrs >= albumTitleMaxErrors {
			l.Warn().Msg("FixAlbumTitles: MusicBrainz keeps failing, stopping; run it again later")
			break
		}

		if useSubsonic {
			check := musicServerAlbumCheck(ctx, l, store, album, songs)
			if check.outcome == outcomeFailed {
				consecutiveErrs++
				if consecutiveErrs >= albumTitleMaxErrors {
					checks = append(checks, check)
					l.Warn().Msg("FixAlbumTitles: the music server keeps failing, stopping; run it again later")
					break
				}
			} else {
				consecutiveErrs = 0
			}
			checks = append(checks, check)
			continue
		}

		check := albumTitleCheck{album: album}
		release, err := mbzc.GetRelease(ctx, album.MbzID)
		switch {
		case err != nil:
			consecutiveErrs++
			l.Err(err).Int32("album_id", album.ID).Str("title", album.Title).
				Msg("FixAlbumTitles: MusicBrainz did not answer")
			check.outcome, check.err = outcomeFailed, err
		default:
			consecutiveErrs = 0
			check.found, check.source = release.Title, sourceMusicBrainz
			check.outcome = classifyFoundAlbum(ctx, store, album, release.Title, titleArtistFits(album.Artist, release))
			check.twinID = twinIDOf(ctx, store, album, check.outcome, release.Title)
		}
		checks = append(checks, check)
	}

	// The report in front of the FIX question is what the run will change: the
	// skipped rows and, without -merge, the rows with an existing target are left out
	// unless -show-all asks for them. Without -fix-it the report is the whole point,
	// so nothing is held back; the summary line counts every outcome either way.
	writeAlbumTitleReport(w, checks, showAll || !fixIt, showAll || !fixIt || merge)

	changes := 0
	for _, c := range checks {
		if c.outcome == outcomeRename || (merge && c.outcome == outcomeTwin) {
			changes++
		}
	}
	if changes == 0 {
		return nil
	}
	if !fixIt {
		return fmt.Errorf("%s to fix, run again with -fix-it", pluralChanges(changes))
	}

	question := fmt.Sprintf("This renames %s from what MusicBrainz knows", pluralAlbums(changes))
	if merge {
		question += " and merges the albums whose target already exists"
	}
	question += "."
	ok, err := confirmed(w, confirm, force, question, "FIX")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingChanged
	}

	var renamed, merged int
	for _, c := range checks {
		if c.outcome == outcomeRename {
			if err := renameAlbumTo(ctx, store, c.album.ID, c.found, c.source); err != nil {
				l.Err(err).Int32("album_id", c.album.ID).Msg("FixAlbumTitles: failed to rename")
				continue
			}
			renamed++
			l.Info().Int32("album_id", c.album.ID).Str("from", c.album.Title).Str("to", c.found).
				Msg("FixAlbumTitles: renamed the album")
			continue
		}
		if merge && c.outcome == outcomeTwin {
			// the album that is named after its track goes, the real one stays
			if err := store.MergeAlbums(ctx, c.album.ID, c.twinID, false); err != nil {
				l.Err(err).Int32("album_id", c.album.ID).Int32("target_id", c.twinID).
					Msg("FixAlbumTitles: failed to merge")
				continue
			}
			merged++
			l.Info().Int32("album_id", c.album.ID).Int32("target_id", c.twinID).
				Msg("FixAlbumTitles: merged the album into the one that already had the name")
		}
	}

	fmt.Fprintf(w, "\nRenamed %d, merged %d.\n", renamed, merged)
	return nil
}

// musicServerAlbumCheck asks the configured music server which album the album's
// single track is on. The recording ID is the strongest key and is matched exactly;
// without one the track is looked up by title and artist, and only a single
// unambiguous hit is taken.
func musicServerAlbumCheck(ctx context.Context, l *zerolog.Logger, store db.DB, album db.AlbumNamedAfterTrack, songs songLookup) albumTitleCheck {
	check := albumTitleCheck{album: album, source: sourceSubsonic}

	var song metasrc.Song
	var ok bool
	var err error
	if album.TrackMbzID != nil && *album.TrackMbzID != uuid.Nil {
		song, ok, err = songs.ByMBID(ctx, *album.TrackMbzID)
	} else {
		song, ok, err = songs.ByTitle(ctx, album.TrackTitle, album.Artist, album.Title)
	}
	switch {
	case err != nil:
		l.Err(err).Int32("album_id", album.ID).Str("title", album.Title).
			Msg("FixAlbumTitles: the music server did not answer")
		check.outcome, check.err = outcomeFailed, err
		return check
	case !ok:
		check.outcome = outcomeNotFound
		return check
	}

	check.found = strings.TrimSpace(song.Album)
	check.outcome = classifyFoundAlbum(ctx, store, album, check.found, true)
	if check.outcome == outcomeNoAlbumTag {
		check.found = ""
	}
	check.twinID = twinIDOf(ctx, store, album, check.outcome, check.found)
	return check
}

// classifyFoundAlbum decides what to do with a name another source reports. The
// artistFits flag is false when the source described a different artist, which
// means the ID on the album is probably wrong.
func classifyFoundAlbum(ctx context.Context, store db.DB, album db.AlbumNamedAfterTrack, found string, artistFits bool) albumTitleOutcome {
	// Some servers name the album of an untagged file "[Unknown Album]".
	if found == "" || strings.EqualFold(found, "[unknown album]") {
		return outcomeNoAlbumTag
	}
	if sameTitle(album.Title, found) {
		return outcomeSame
	}
	if !artistFits {
		return outcomeSuspicious
	}
	twin, err := store.GetAlbum(ctx, db.GetAlbumOpts{Title: found, ArtistID: album.ArtistID})
	if err == nil && twin != nil && twin.ID != album.ID {
		return outcomeTwin
	}
	return outcomeRename
}

// twinIDOf resolves the album that already carries the name, for the report.
func twinIDOf(ctx context.Context, store db.DB, album db.AlbumNamedAfterTrack, outcome albumTitleOutcome, found string) int32 {
	if outcome != outcomeTwin {
		return 0
	}
	twin, err := store.GetAlbum(ctx, db.GetAlbumOpts{Title: found, ArtistID: album.ArtistID})
	if err != nil || twin == nil {
		return 0
	}
	return twin.ID
}

// renameAlbumTo makes title the name that is shown, and keeps the old one as an
// alias so a client that still sends it matches this album instead of creating a
// second one. The alias records where the name came from, so a row says whether a
// human should look at it: MusicBrainz is a release, a music server is one file's tag.
func renameAlbumTo(ctx context.Context, store db.DB, albumID int32, title string, source albumTitleSource) error {
	if err := store.SaveAlbumAliases(ctx, albumID, []string{title}, aliasSourceOf(source)); err != nil {
		return err
	}
	return store.SetPrimaryAlbumAlias(ctx, albumID, title)
}

// aliasSourceOf spells the source the way the album aliases carry it: the report says
// "musicbrainz" and "subsonic", the catalogue has always written "MusicBrainz" for the
// first, and the rows an earlier run wrote keep that spelling.
func aliasSourceOf(source albumTitleSource) string {
	if source == sourceSubsonic {
		return string(sourceSubsonic)
	}
	return "MusicBrainz"
}

// writeAlbumTitleReport prints one line per album, or a note that a group of them is
// not listed.
func writeAlbumTitleReport(w io.Writer, checks []albumTitleCheck, showSkipped, showMerge bool) {
	var rename, merge, skipped []albumTitleCheck
	summary := map[albumTitleOutcome]int{}
	for _, c := range checks {
		summary[c.outcome]++
		switch c.outcome {
		case outcomeRename:
			rename = append(rename, c)
		case outcomeTwin:
			merge = append(merge, c)
		default:
			skipped = append(skipped, c)
		}
	}

	writeCheckTable(w, "Rename", rename)
	writeHiddenCheckTable(w, "Merge (needs -merge)", merge, showMerge)
	writeHiddenCheckTable(w, "Skipped", skipped, showSkipped)

	fmt.Fprintf(w, "\n%d checked: %d to rename, %d already correct, %d with an existing target, %d suspicious, %d without an album name, %d not found, %d failed\n",
		len(checks), summary[outcomeRename], summary[outcomeSame], summary[outcomeTwin],
		summary[outcomeSuspicious], summary[outcomeNoAlbumTag], summary[outcomeNotFound], summary[outcomeFailed])
}

// writeHiddenCheckTable prints the count of one group and says it is not listed, so
// the reader still sees that the run looked at those albums.
func writeHiddenCheckTable(w io.Writer, title string, checks []albumTitleCheck, show bool) {
	if show {
		writeCheckTable(w, title, checks)
		return
	}
	fmt.Fprintf(w, "%s (%d)\n", title, len(checks))
	if len(checks) == 0 {
		fmt.Fprintln(w, "  none")
	} else {
		fmt.Fprintln(w, "  not listed, -show-all shows them")
	}
	fmt.Fprintln(w)
}

// writeCheckTable prints one group of the report, so the three outcomes do not have
// to be picked apart from a single list.
func writeCheckTable(w io.Writer, title string, checks []albumTitleCheck) {
	fmt.Fprintf(w, "%s (%d)\n", title, len(checks))
	if len(checks) == 0 {
		fmt.Fprintln(w, "  none")
		fmt.Fprintln(w)
		return
	}
	table := tabwriter.NewWriter(w, 2, 0, 2, ' ', 0)
	fmt.Fprintln(table, "\tID\tNOW\tFOUND\tARTIST\tLISTENS\tNOTE")
	for _, c := range checks {
		note := ""
		switch c.outcome {
		case outcomeTwin:
			note = fmt.Sprintf("into id %d", c.twinID)
		case outcomeSame:
			note = "single, nothing to do"
		case outcomeNoAlbumTag:
			note = "the source has no album for the track"
		case outcomeSuspicious:
			note = "another artist, not renamed"
		case outcomeFailed:
			note = "lookup failed"
		case outcomeNotFound:
			note = "the source does not know the track"
		}
		fmt.Fprintf(table, "\t%d\t%s\t%s\t%s\t%d\t%s\n",
			c.album.ID, truncate(c.album.Title, 34), truncate(c.found, 30),
			truncate(c.album.Artist, 20), c.album.Listens, note)
	}
	table.Flush()
	fmt.Fprintln(w)
}

// sameTitle compares two titles the way a database does: case and surrounding
// spaces are not a difference worth renaming for.
func sameTitle(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// titleArtistFits reports whether the release MusicBrainz returned names the same
// artist as the album. A miss means the MusicBrainz ID on the album probably points
// at a different release, so renaming would be a guess.
func titleArtistFits(artist string, release *mbz.MusicBrainzRelease) bool {
	if len(release.ArtistCredit) == 0 {
		return true
	}
	for _, credit := range release.ArtistCredit {
		if sameTitle(credit.Name, artist) {
			return true
		}
	}
	return false
}

// truncate keeps a column readable in the report.
func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

func pluralAlbums(n int) string {
	if n == 1 {
		return "1 album"
	}
	return fmt.Sprintf("%d albums", n)
}

func pluralChanges(n int) string {
	if n == 1 {
		return "1 album"
	}
	return fmt.Sprintf("%d albums", n)
}
