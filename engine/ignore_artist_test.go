package engine

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
)

func ignoreTestLogger() *zerolog.Logger {
	l := zerolog.Nop()
	return &l
}

// Adding a rule names the artist it ignores, and the list shows it.
func TestIgnoreArtistAddsAndLists(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	l := ignoreTestLogger()

	var out bytes.Buffer
	require.NoError(t, ignoreArtistData(ctx, l, store, &out, "  Spotify Ads  ", "Werbung"))
	assert.Contains(t, out.String(), `"Spotify Ads"`, "the rule is stored trimmed")

	rules, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	assert.Equal(t, "Werbung", rules[0].Note, "the note is kept for whoever wonders later")

	out.Reset()
	require.NoError(t, writeIgnoredArtists(&out, rules))
	assert.Contains(t, out.String(), "ARTIST", "the listing has a header")
	assert.Contains(t, out.String(), "CREATED (UTC)")
	assert.Contains(t, out.String(), "Spotify Ads")
}

// A second rule for the same artist, spelled differently, changes nothing.
func TestIgnoreArtistTwiceStoresOneRule(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	l := ignoreTestLogger()

	var out bytes.Buffer
	require.NoError(t, ignoreArtistData(ctx, l, store, &out, "Spotify Ads", ""))
	require.NoError(t, ignoreArtistData(ctx, l, store, &out, "spotify ads", ""))

	rules, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	assert.Len(t, rules, 1)
}

func TestIgnoreArtistNeedsAName(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	var out bytes.Buffer
	require.Error(t, ignoreArtistData(ctx, ignoreTestLogger(), store, &out, "   ", ""))
}

func TestListIgnoredArtistsSaysWhenTheListIsEmpty(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, writeIgnoredArtists(&out, nil))
	assert.Contains(t, out.String(), "No artist is ignored.")
}

// Removing a rule asks first and names the artist, not just its id.
func TestUnignoreArtistAsksAndRemoves(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	rule, err := store.SaveIgnoredArtist(ctx, db.SaveIgnoredArtistOpts{Name: "Spotify Ads"})
	require.NoError(t, err)

	var out bytes.Buffer
	err = unignoreArtistData(ctx, ignoreTestLogger(), store, &out, strings.NewReader("UNIGNORE\n"), rule.ID, false)
	require.NoError(t, err)

	assert.Contains(t, out.String(), `"Spotify Ads"`, "the question says which artist")
	assert.Contains(t, out.String(), "Type UNIGNORE to continue:")

	rules, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	assert.Empty(t, rules)
}

func TestUnignoreArtistWithoutTheWordRemovesNothing(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	rule, err := store.SaveIgnoredArtist(ctx, db.SaveIgnoredArtistOpts{Name: "Spotify Ads"})
	require.NoError(t, err)

	var out bytes.Buffer
	err = unignoreArtistData(ctx, ignoreTestLogger(), store, &out, strings.NewReader("yes\n"), rule.ID, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nothing was deleted")

	rules, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	assert.Len(t, rules, 1, "the rule is still there")
}

func TestUnignoreArtistReportsAnUnknownID(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	var out bytes.Buffer
	err = unignoreArtistData(ctx, ignoreTestLogger(), store, &out, strings.NewReader("UNIGNORE\n"), 4711, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no ignored artist with id 4711")
}

// delete-artist -ignore is the reason the rules live in the database: the command
// can add one while it deletes the artist it is about.
func TestDeleteArtistWithIgnoreAddsTheRule(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Spotify Ads"})
	require.NoError(t, err)

	var out bytes.Buffer
	err = deleteData(ctx, ignoreTestLogger(), store, &out, strings.NewReader(""), true, artist.ID, true, artistDeleteSet)
	require.NoError(t, err)

	// what the command says about the rule goes through the logger, which writes to
	// the same stream in a real run; the test asserts the rule itself
	rules, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	require.Len(t, rules, 1)
	assert.Equal(t, "Spotify Ads", rules[0].Name)
	assert.Equal(t, "added by delete-artist", rules[0].Note)
}

// The question has to name the rule: dropping future scrobbles is a second change
// next to the delete.
func TestDeleteArtistWithIgnoreSaysSoInTheQuestion(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Spotify Ads"})
	require.NoError(t, err)

	var out bytes.Buffer
	err = deleteData(ctx, ignoreTestLogger(), store, &out, strings.NewReader("no\n"), false, artist.ID, true, artistDeleteSet)
	require.Error(t, err, "the answer was not the word")
	assert.Contains(t, out.String(), "dropped from now on")

	rules, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	assert.Empty(t, rules, "a refused delete adds no rule")
}

// Without the flag nothing is added: deleting an artist is not a statement about
// the future.
func TestDeleteArtistWithoutTheFlagAddsNoRule(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Spotify Ads"})
	require.NoError(t, err)

	var out bytes.Buffer
	err = deleteData(ctx, ignoreTestLogger(), store, &out, strings.NewReader(""), true, artist.ID, false, artistDeleteSet)
	require.NoError(t, err)

	rules, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	assert.Empty(t, rules)
}
