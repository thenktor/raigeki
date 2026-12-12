package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/thenktor/raigeki/internal/models"
)

func rules(names ...string) []models.IgnoredArtist {
	out := make([]models.IgnoredArtist, len(names))
	for i, n := range names {
		out[i] = models.IgnoredArtist{ID: int32(i + 1), Name: n}
	}
	return out
}

// The comparison ignores capitalisation and nothing else.
func TestIgnoredArtistMatchesCaseInsensitively(t *testing.T) {
	rule, ok := IgnoredArtist(rules("Spotify Ads"), []string{"spotify ads"})
	assert.True(t, ok)
	assert.Equal(t, "Spotify Ads", rule.Name)
}

// Every artist the listen names is looked at, not only the first.
func TestIgnoredArtistLooksAtEveryName(t *testing.T) {
	_, ok := IgnoredArtist(rules("Some Guest"), []string{"Main Artist", "Some Guest"})
	assert.True(t, ok)
}

func TestIgnoredArtistIgnoresSurroundingSpaces(t *testing.T) {
	_, ok := IgnoredArtist(rules("  Foo  "), []string{"foo"})
	assert.True(t, ok, "spaces at the edges come from the payload, not from the name")
}

// The point of not folding punctuation: a rule says what it matches.
func TestIgnoredArtistKeepsPunctuationApart(t *testing.T) {
	all := rules("Die drei ??? Kids")

	_, ok := IgnoredArtist(all, []string{"Die drei ??? Kids"})
	assert.True(t, ok)

	for _, other := range []string{"Die drei Kids", "Die drei ???", "Die drei Kids !!!"} {
		_, ok := IgnoredArtist(all, []string{other})
		assert.False(t, ok, "%q is another name and must not be dropped", other)
	}
}

// Diacritics are letters, not decoration.
func TestIgnoredArtistKeepsDiacriticsApart(t *testing.T) {
	_, ok := IgnoredArtist(rules("Motörhead"), []string{"Motorhead"})
	assert.False(t, ok)
}

func TestIgnoredArtistWithoutRulesMatchesNothing(t *testing.T) {
	_, ok := IgnoredArtist(nil, []string{"Anything"})
	assert.False(t, ok)
}

// A listen names its artist in up to three places and any of them counts.
func TestIgnoredArtistNames(t *testing.T) {
	names := IgnoredArtistNames("Combined", []string{"Second"}, []string{"Credit"})
	assert.Equal(t, []string{"Combined", "Second", "Credit"}, names)
}

func TestIgnoredArtistNamesSkipsEmpties(t *testing.T) {
	names := IgnoredArtistNames("", []string{" ", "Second"}, nil)
	assert.Equal(t, []string{"Second"}, names)
}
