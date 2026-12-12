package catalog

import (
	"strings"

	"github.com/thenktor/raigeki/internal/models"
)

// IgnoredArtist returns the rule that covers one of the artist names a client sent.
//
// The comparison is case-insensitive and otherwise exact: no punctuation is folded
// away, no diacritics are dropped, no words are reordered. A rule for "Die drei ???
// Kids" is about that name and not about "Die drei Kids", and a rule that matches
// more than it says would silently drop listens nobody would ever miss.
func IgnoredArtist(rules []models.IgnoredArtist, names []string) (models.IgnoredArtist, bool) {
	for _, rule := range rules {
		for _, name := range names {
			if strings.EqualFold(strings.TrimSpace(rule.Name), strings.TrimSpace(name)) {
				return rule, true
			}
		}
	}
	return models.IgnoredArtist{}, false
}

// IgnoredArtistNames collects the artist names a listen carries: the combined
// artist_name, the list a client sends next to it, and the credit names of the
// MusicBrainz mapping. A client that names an artist in any of them is naming it.
func IgnoredArtistNames(artist string, artistNames []string, mappingCredits []string) []string {
	names := make([]string, 0, len(artistNames)+len(mappingCredits)+1)
	if artist != "" {
		names = append(names, artist)
	}
	for _, n := range append(append([]string{}, artistNames...), mappingCredits...) {
		if strings.TrimSpace(n) != "" {
			names = append(names, n)
		}
	}
	return names
}
