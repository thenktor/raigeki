package engine

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/db"
)

// duplicateKinds are the kinds -kind accepts, in report order.
var duplicateKinds = []string{"artist", "album", "track"}

// fixMethods are the ways -fix-by can decide a merge on its own.
var fixMethods = []string{"mbid", "listens"}

// mergePlan is one merge the report decided on.
type mergePlan struct {
	kind           string
	keepID, dropID int32
}

// duplicateGroup is one group of entries that spell the same name, with the plan the
// report made for it.
type duplicateGroup struct {
	members []db.DuplicateItem
	keepID  int32
	drop    []int32
	// reason says why a group stays untouched; it is empty for a group that is merged.
	reason string
}

// duplicateMergeSets resolve a group by kind, using the same store calls the
// merge-artist/-album/-track commands use.
var duplicateMergeSets = map[string]mergeSet{
	"artist": artistMergeSet,
	"album":  albumMergeSet,
	"track":  trackMergeSet,
}

// FindDuplicates reports entries whose names differ only in spelling: capital
// letters, surrounding spaces. Those are candidates for a merge, not necessarily
// the same thing — "WIZO" and "Wizo" usually are, "Oomph!" and "OOMPH!" too, but a
// human has to look at every group.
func FindDuplicates(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit, kind string, loose int, fix string, force, showAll bool) error {
	if fix != "" && !isFixMethod(fix) {
		return fmt.Errorf("FindDuplicates: unknown fix method %q, use one of %s", fix, strings.Join(fixMethods, ", "))
	}
	if !isDuplicateKind(kind) {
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

	if err := findDuplicatesData(ctx, l, store, w, confirm, kind, loose, fix, force, showAll); err != nil {
		return fmt.Errorf("FindDuplicates: %w", err)
	}
	return nil
}

func isFixMethod(method string) bool {
	for _, m := range fixMethods {
		if m == method {
			return true
		}
	}
	return false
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
func findDuplicatesData(ctx context.Context, l *zerolog.Logger, store db.DB, w io.Writer, confirm io.Reader, kind string, loose int, fix string, force, showAll bool) error {
	if loose < looseNone || loose > looseDiacritics {
		return fmt.Errorf("unknown loose level %d, use one of %d, %d, %d", loose, looseNone, loosePunctuation, looseDiacritics)
	}
	// One kind per run: a merge resolves one kind, so a report about three of them
	// would ask for one word over three different commands.
	if !isDuplicateKind(kind) {
		return fmt.Errorf("unknown kind %q, use one of %s", kind, strings.Join(duplicateKinds, ", "))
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

	var planned []mergePlan
	found, skipped := 0, 0
	for _, loader := range loaders {
		if kind != loader.kind {
			continue
		}
		items, err := loader.load(ctx, store)
		if err != nil {
			return err
		}
		exact, variant := splitByCertainty(groupDuplicates(items, loose))
		for _, section := range []struct {
			what  string
			items [][]db.DuplicateItem
		}{{"same spelling", exact}, {"spelling differs", variant}} {
			if len(section.items) == 0 {
				continue
			}
			found += len(section.items)
			groups, groupSkipped := planDuplicateGroups(section.items, fix, showAll)
			skipped += groupSkipped
			if len(groups) == 0 {
				continue
			}
			writeDuplicateGroups(w, loader.kind, section.what, groups, fix, &planned)
		}
	}

	if found == 0 {
		fmt.Fprintln(w, "No entries differ only in spelling.")
		return nil
	}
	fmt.Fprintln(w, "\"same spelling\" is a duplicate for sure; \"spelling differs\" needs an eye.")
	fmt.Fprintf(w, "\n%s in total.\n", pluralGroups(found))
	if skipped > 0 && !showAll {
		// the list is short, say so and how to get the whole picture
		if skipped == 1 {
			fmt.Fprintln(w, "1 group is left alone and not listed; -show-all shows it.")
		} else {
			fmt.Fprintf(w, "%d groups are left alone and not listed; -show-all shows them.\n", skipped)
		}
	}

	if fix == "" {
		fmt.Fprintln(w, "The first line of a group has the most listens — that is the one to keep. When")
		fmt.Fprintln(w, "you are sure, merge the others into it, for artists:")
		fmt.Fprintln(w, "  raigeki merge-artist -into-id <keep> -from-id <remove>")
		return fmt.Errorf("%s, see above", pluralGroups(found))
	}

	if len(planned) == 0 {
		fmt.Fprintf(w, "Nothing to merge by %s; no group has a clear winner.\n", fix)
		return fmt.Errorf("%s, none of them by %s", pluralGroups(found), fix)
	}

	question := fmt.Sprintf("This applies %s by %s; groups without a clear winner stay untouched (%d).",
		pluralMerges(len(planned)), fix, skipped)
	// listens decides by a number that says nothing about the name: a group that only
	// shares the spelling loses its listens to the other entry. Say that before the
	// question, and louder when -loose made the comparison weaker still.
	if fix == "listens" {
		fmt.Fprintln(w, "ATTENTION: Fixing by listens is dangerous!")
		if loose > looseNone {
			fmt.Fprintln(w, "WARNING: Fixing by listens with -loose > 0 is very dangerous!")
		}
	}
	ok, err := confirmed(w, confirm, force, question, "MERGE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingChanged
	}

	done := 0
	for _, merge := range planned {
		set := duplicateMergeSets[merge.kind]
		if err := set.merge(ctx, store, merge.dropID, merge.keepID, false); err != nil {
			l.Err(err).Int32("from_id", merge.dropID).Int32("into_id", merge.keepID).
				Msg("FindDuplicates: merge failed")
			continue
		}
		done++
		l.Info().Int32("from_id", merge.dropID).Int32("into_id", merge.keepID).
			Msg("FindDuplicates: merged")
	}

	fmt.Fprintf(w, "\nMerged %s.\n", pluralMerges(done))
	if done < len(planned) {
		return fmt.Errorf("%d of %d merges failed", len(planned)-done, len(planned))
	}
	return nil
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

// planGroupFix decides how a group is resolved by the given method. It answers with a
// reason instead of a guess when the group does not decide itself.
func planGroupFix(members []db.DuplicateItem, method string) (keepID int32, drop []int32, reason string) {
	switch method {
	case "mbid":
		var with []db.DuplicateItem
		for _, item := range members {
			if item.HasMbz {
				with = append(with, item)
			}
		}
		switch len(with) {
		case 0:
			return 0, nil, "no member has a MusicBrainz ID"
		case 1:
			keepID = with[0].ID
		default:
			return 0, nil, fmt.Sprintf("%d members have a MusicBrainz ID", len(with))
		}
	case "listens":
		// members are sorted by listens already, the first one has the most
		keepID = members[0].ID
		if len(members) > 1 && members[0].Listens == members[1].Listens {
			return 0, nil, "the most listens are shared"
		}
	default:
		return 0, nil, fmt.Sprintf("unknown method %q", method)
	}

	for _, item := range members {
		if item.ID != keepID {
			drop = append(drop, item.ID)
		}
	}
	return keepID, drop, ""
}

// pluralMerges writes "1 merge" or "3 merges".
func pluralMerges(n int) string {
	if n == 1 {
		return "1 merge"
	}
	return fmt.Sprintf("%d merges", n)
}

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

// planDuplicateGroups annotates every group with what the run would do with it. The
// groups that stay untouched are left out unless showAll asks for the whole picture:
// the summary in front of the confirmation is what the run changes, not what it
// looked at. The number of groups that were left out is returned, because the
// question counts them.
func planDuplicateGroups(groups [][]db.DuplicateItem, fix string, showAll bool) (planned []duplicateGroup, skipped int) {
	for _, members := range groups {
		group := duplicateGroup{members: members}
		if fix != "" {
			group.keepID, group.drop, group.reason = planGroupFix(members, fix)
			if len(group.drop) == 0 {
				skipped++
				if !showAll {
					continue
				}
			}
		}
		planned = append(planned, group)
	}
	return planned, skipped
}

// writeDuplicateGroups prints one block per group, annotations for -fix included.
func writeDuplicateGroups(w io.Writer, kind, what string, groups []duplicateGroup, fix string, planned *[]mergePlan) {
	title := strings.ToUpper(kind[:1]) + kind[1:] + "s, " + what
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
	for _, group := range groups {
		for _, item := range group.members {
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
		if fix != "" {
			if len(group.drop) == 0 {
				fmt.Fprintf(table, "\t\t\tskipped: %s\n", group.reason)
			} else {
				fmt.Fprintf(table, "\t\t\tmerge %v into %d (%s)\n", group.drop, group.keepID, fix)
				for _, dropID := range group.drop {
					*planned = append(*planned, mergePlan{kind: kind, keepID: group.keepID, dropID: dropID})
				}
			}
		}
		// a blank line between groups, so they stay apart
		fmt.Fprintln(table, "\t\t\t\t")
	}
	table.Flush()
	fmt.Fprintln(w)
}

// pluralGroups writes "1 group" or "3 groups".
func pluralGroups(n int) string {
	if n == 1 {
		return "1 group"
	}
	return fmt.Sprintf("%d groups", n)
}
