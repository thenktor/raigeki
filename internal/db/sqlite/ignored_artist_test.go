package sqlite

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/db"
)

func ignoreStore(t *testing.T) *Sqlite {
	t.Helper()
	store, err := NewInMemory()
	require.NoError(t, err)
	return store
}

func TestSaveIgnoredArtistKeepsTheNameAsEntered(t *testing.T) {
	store := ignoreStore(t)
	ctx := context.Background()

	rule, err := store.SaveIgnoredArtist(ctx, db.SaveIgnoredArtistOpts{Name: "Die drei ??? Kids", Note: "Werbung"})
	require.NoError(t, err)
	assert.NotZero(t, rule.ID)
	assert.Equal(t, "Die drei ??? Kids", rule.Name)
	assert.Equal(t, "Werbung", rule.Note)
	assert.NotZero(t, rule.CreatedAt)
}

// Spaces the reader types or pastes are not part of the name.
func TestSaveIgnoredArtistTrimsTheName(t *testing.T) {
	store := ignoreStore(t)
	rule, err := store.SaveIgnoredArtist(context.Background(), db.SaveIgnoredArtistOpts{Name: "  Foo  "})
	require.NoError(t, err)
	assert.Equal(t, "Foo", rule.Name)
}

// Adding the same artist twice must not produce a second rule, whatever its
// capitalisation.
func TestSaveIgnoredArtistIsIdempotent(t *testing.T) {
	store := ignoreStore(t)
	ctx := context.Background()

	first, err := store.SaveIgnoredArtist(ctx, db.SaveIgnoredArtistOpts{Name: "Spotify Ads"})
	require.NoError(t, err)
	second, err := store.SaveIgnoredArtist(ctx, db.SaveIgnoredArtistOpts{Name: "spotify ads"})
	require.NoError(t, err)

	assert.Equal(t, first.ID, second.ID, "the existing rule is returned instead of a copy")
	assert.Equal(t, "Spotify Ads", second.Name, "the spelling that was there first stays")

	all, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 1)
}

func TestSaveIgnoredArtistRejectsAnEmptyName(t *testing.T) {
	_, err := ignoreStore(t).SaveIgnoredArtist(context.Background(), db.SaveIgnoredArtistOpts{Name: "   "})
	require.Error(t, err)
}

func TestDeleteIgnoredArtistReturnsWhatItRemoved(t *testing.T) {
	store := ignoreStore(t)
	ctx := context.Background()

	rule, err := store.SaveIgnoredArtist(ctx, db.SaveIgnoredArtistOpts{Name: "Foo"})
	require.NoError(t, err)

	removed, err := store.DeleteIgnoredArtist(ctx, rule.ID)
	require.NoError(t, err)
	require.NotNil(t, removed)
	assert.Equal(t, "Foo", removed.Name)

	all, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	assert.Empty(t, all)
}

func TestDeleteIgnoredArtistReportsAMissingRule(t *testing.T) {
	removed, err := ignoreStore(t).DeleteIgnoredArtist(context.Background(), 42)
	require.NoError(t, err)
	assert.Nil(t, removed, "a missing rule is not an error, it is nothing to remove")
}

// A rule is a decision about future scrobbles, not a row of the library — the same
// reason it has no foreign key. Emptying the library leaves it in place.
func TestPurgeAllDataKeepsTheIgnoreRules(t *testing.T) {
	store := ignoreStore(t)
	ctx := context.Background()

	rule, err := store.SaveIgnoredArtist(ctx, db.SaveIgnoredArtistOpts{Name: "Spotify Ads"})
	require.NoError(t, err)

	require.NoError(t, store.PurgeAllData(ctx))

	rules, err := store.ListIgnoredArtists(ctx)
	require.NoError(t, err)
	require.Len(t, rules, 1, "the purge empties the library, not the decisions about it")
	assert.Equal(t, rule.Name, rules[0].Name)
}
