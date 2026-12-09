package engine

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"text/tabwriter"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/db"
)

// duplicateKinds are the kinds -kind accepts, in report order.
var duplicateKinds = []string{"artist", "album", "track"}

// FindDuplicates reports entries whose names differ only in spelling: capital
// letters, surrounding spaces. Those are candidates for a merge, not necessarily
// the same thing — "WIZO" and "Wizo" usually are, "Oomph!" and "OOMPH!" too, but a
// human has to look at every group.
func FindDuplicates(getenv func(string) string, w io.Writer, version, commit, kind string, loose int) error {
	if kind != "" && !isDuplicateKind(kind) {
		return fmt.Errorf("FindDuplicates: unknown kind %q, use one of %s", kind, strings.Join(duplicateKinds, ", "))
	}

	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("FindDuplicates: %w", err)
	}
	defer l.Debug().Msg("FindDuplicates: done")

	store, err := connectDB(l)
	if err != nil {
		return fmt.Errorf("FindDuplicates: %w", err)
	}
	defer store.Close(ctx)

	if err := findDuplicatesData(ctx, l, store, w, kind, loose); err != nil {
		return fmt.Errorf("FindDuplicates: %w", err)
	}
	return nil
}

func isDuplicateKind(kind string) bool {
	for _, k := range duplicateKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// findDuplicatesData is the part that reads and groups, separated so a test can hand
// in its own store.
func findDuplicatesData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, kind string, loose int) error {
	if loose < looseNone || loose > looseDiacritics {
		return fmt.Errorf("unknown loose level %d, use one of %d, %d, %d", loose, looseNone, loosePunctuation, looseDiacritics)
	}
	fmt.Fprintf(w, "Comparing at loose level %d: %s\n\n", loose, looseDescription(loose))
	loaders := []struct {
		kind string
		load func(context.Context, db.DB) ([]db.DuplicateItem, error)
	}{
		{"artist", func(ctx context.Context, store db.DB) ([]db.DuplicateItem, error) {
			return store.DuplicateArtists(ctx)
		}},
		{"album", func(ctx context.Context, store db.DB) ([]db.DuplicateItem, error) {
			return store.DuplicateAlbums(ctx)
		}},
		{"track", func(ctx context.Context, store db.DB) ([]db.DuplicateItem, error) {
			return store.DuplicateTracks(ctx)
		}},
	}

	groups := 0
	for _, loader := range loaders {
		if kind != "" && kind != loader.kind {
			continue
		}
		items, err := loader.load(ctx, store)
		if err != nil {
			return err
		}
		exact, variant := splitByCertainty(groupDuplicates(items, loose))
		groups += writeDuplicateGroups(w, loader.kind, "same spelling", exact)
		groups += writeDuplicateGroups(w, loader.kind, "spelling differs", variant)
	}

	if groups == 0 {
		fmt.Fprintln(w, "No entries differ only in spelling.")
		return nil
	}
	fmt.Fprintln(w, "\"same spelling\" is a duplicate for sure; \"spelling differs\" needs an eye.")
	fmt.Fprintf(w, "\n%s in total. Nothing was changed.\n", pluralGroups(groups))
	fmt.Fprintln(w, "The first line of a group has the most listens — that is the one to keep. When")
	fmt.Fprintln(w, "you are sure, merge the others into it, for artists:")
	fmt.Fprintln(w, "  raigeki merge-artist -into-id <keep> -from-id <remove>")
	return fmt.Errorf("%s, see above", pluralGroups(groups))
}

// groupDuplicates collects the entries whose folded name and group match.
func groupDuplicates(items []db.DuplicateItem, loose int) [][]db.DuplicateItem {
	byKey := map[string][]db.DuplicateItem{}
	for _, item := range items {
		// artist, album and title together: the same title under another artist or
		// on another album is another track, not a duplicate
		key := fold(item.Artist, loose) + "\x00" + fold(item.Group, loose) + "\x00" + fold(item.Name, loose)
		byKey[key] = append(byKey[key], item)
	}

	var groups [][]db.DuplicateItem
	for _, members := range byKey {
		if len(members) < 2 {
			continue
		}
		// the one with the most listens first: that is the one to keep
		sort.Slice(members, func(i, j int) bool {
			if members[i].Listens != members[j].Listens {
				return members[i].Listens > members[j].Listens
			}
			return members[i].ID < members[j].ID
		})
		groups = append(groups, members)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i][0].Listens != groups[j][0].Listens {
			return groups[i][0].Listens > groups[j][0].Listens
		}
		return strings.ToLower(groups[i][0].Name) < strings.ToLower(groups[j][0].Name)
	})
	return groups
}

// splitByCertainty separates groups whose members are spelled identically from
// those that differ only in case or spaces: the first kind is a duplicate for sure,
// the second one needs an eye.
func splitByCertainty(groups [][]db.DuplicateItem) (exact, variant [][]db.DuplicateItem) {
	for _, members := range groups {
		// the whole name has to be identical, not only the title: two albums whose
		// artist is spelled differently are a variant group as well
		same := true
		for _, item := range members[1:] {
			if item.Name != members[0].Name || item.Artist != members[0].Artist || item.Group != members[0].Group {
				same = false
				break
			}
		}
		if same {
			exact = append(exact, members)
		} else {
			variant = append(variant, members)
		}
	}
	return exact, variant
}

// The loose levels say how much of a spelling is ignored.
const (
	// looseNone ignores case and surrounding spaces — what two names may differ in
	// and still be the same for a reader.
	looseNone = 0
	// loosePunctuation ignores punctuation as well: "Oomph!" and "Oomph", "Dew‐
	// Scented" and "Dew-Scented", "Paul Di’Anno" and "Paul Di'anno". A space inside
	// is not punctuation — "Test band" and "Testband" stay apart.
	loosePunctuation = 1
	// looseDiacritics ignores diacritics as well: "Motörhead" and "Motorhead".
	// This one folds meaning away — in German an umlaut is a letter, not decoration
	// — which is why it is not the default.
	looseDiacritics = 2
)

// fold is what makes two spellings comparable.
func fold(s string, loose int) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if loose >= loosePunctuation {
		s = dropPunctuation(s)
	}
	if loose >= looseDiacritics {
		s = dropDiacritics(s)
	}
	return s
}

// dropPunctuation keeps letters and digits, turns everything else into a space and
// collapses the spaces: "Vanity / Nemesis" and "Vanity/Nemesis" become one key.
func dropPunctuation(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		b.WriteRune(' ')
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// dropDiacritics removes combining marks: "Motörhead" becomes "motorhead". ß and
// other letters that are not a base letter with a mark stay as they are.
func dropDiacritics(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(r)
	}
	return norm.NFC.String(b.String())
}

// looseDescription names what a level ignores, for the report header.
func looseDescription(loose int) string {
	switch loose {
	case looseNone:
		return "case and surrounding spaces"
	case loosePunctuation:
		return "case, surrounding spaces and punctuation"
	default:
		return "case, surrounding spaces, punctuation and diacritics"
	}
}

// writeDuplicateGroups prints one block per group and answers how many it wrote.
func writeDuplicateGroups(w io.Writer, kind, what string, groups [][]db.DuplicateItem) int {
	title := strings.ToUpper(kind[:1]) + kind[1:] + "s, " + what
	if len(groups) == 0 {
		return 0
	}
	fmt.Fprintf(w, "%s (%s)\n", title, pluralGroups(len(groups)))

	// albums are compared by artist, tracks by artist and album; an artist has
	// neither
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprint(table, "ID\tNAME\t")
	if kind == "track" {
		fmt.Fprint(table, "ALBUM\t")
	}
	if kind == "track" || kind == "album" {
		fmt.Fprint(table, "ARTIST\t")
	}
	fmt.Fprintln(table, "MBID\tLISTENS")
	for _, members := range groups {
		for _, item := range members {
			mbz := "-"
			if item.HasMbz {
				mbz = "yes"
			}
			fmt.Fprintf(table, "%d\t%s\t", item.ID, item.Name)
			if kind == "track" {
				fmt.Fprintf(table, "%s\t", item.Group)
			}
			if kind == "track" || kind == "album" {
				fmt.Fprintf(table, "%s\t", item.Artist)
			}
			fmt.Fprintf(table, "%s\t%d\n", mbz, item.Listens)
		}
		// a blank line between groups, so they stay apart
		fmt.Fprintln(table, "\t\t\t\t")
	}
	table.Flush()
	fmt.Fprintln(w)
	return len(groups)
}

// pluralGroups writes "1 group" or "3 groups".
func pluralGroups(n int) string {
	if n == 1 {
		return "1 group"
	}
	return fmt.Sprintf("%d groups", n)
}
