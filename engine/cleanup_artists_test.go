package engine

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
)

// lookupStub answers KnowsArtist from a set of names, remembers what it was asked
// and fails from the nth request on.
type lookupStub struct {
	known  map[string]bool
	failAt int
	asked  []string
}

func (s *lookupStub) KnowsArtist(ctx context.Context, name string) (bool, error) {
	s.asked = append(s.asked, name)
	if s.failAt > 0 && len(s.asked) >= s.failAt {
		return false, errors.New("the music server is down")
	}
	return s.known[name], nil
}

// cleanupStore is a store with the user a listen needs.
func cleanupStore(t *testing.T, names ...string) (*sqlite.Sqlite, []*models.Artist) {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	require.NoError(t, store.Exec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`))

	artists := make([]*models.Artist, 0, len(names))
	for i, name := range names {
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: name})
		require.NoError(t, err)
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: name + " Album", ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: name + " Track", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{
			TrackID: track.ID,
			Time:    time.Unix(int64(1700000000+i), 0),
			UserID:  1,
		}))
		artists = append(artists, artist)
	}
	return store, artists
}

// The artists the music server does not know are deleted, with the listens that
// hang on them; the ones it knows stay.
func TestCleanupArtistsDeletesWhatTheServerDoesNotKnow(t *testing.T) {
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)
	store, artists := cleanupStore(t, "Known", "Unknown")
	known, unknown := artists[0], artists[1]

	var out bytes.Buffer
	lookup := &lookupStub{known: map[string]bool{"Known": true}}
	require.NoError(t, cleanupArtistsData(logCtx, &l, store, &out, strings.NewReader("DELETE\n"), lookup, 1, false))

	assert.Contains(t, out.String(), "LISTENS")
	assert.Contains(t, out.String(), "Unknown")
	assert.Contains(t, out.String(), "1 of 2 artists are unknown")
	assert.Contains(t, out.String(), "Deleted 1 artist.")
	assert.ElementsMatch(t, []string{"Known", "Unknown"}, lookup.asked, "the run did not ask about every artist")

	count, err := store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, unknown.ID)
	require.NoError(t, err)
	assert.Zero(t, count, "the unknown artist was kept")
	count, err = store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, known.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "the known artist was deleted")
	count, err = store.Count(`SELECT COUNT(*) FROM listens`)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "the listen of the unknown artist survived")
	count, err = store.Count(`SELECT COUNT(*) FROM tracks`)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "the track of the unknown artist survived")
}

// Above ten listens the word gets longer: the same DELETE is no longer enough for
// what a mistake would take.
func TestCleanupArtistsAsksForALongerWordAboveTenListens(t *testing.T) {
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)
	store, artists := cleanupStore(t, "Unknown")

	var out bytes.Buffer
	lookup := &lookupStub{}
	// the short word does not do it at this threshold
	err := cleanupArtistsData(logCtx, &l, store, &out, strings.NewReader("DELETE\n"), lookup, 11, false)
	require.ErrorContains(t, err, "nothing was deleted")
	assert.Contains(t, out.String(), "Type DELETE_MORE_THAN_10 to continue")
	count, err := store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, artists[0].ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "the artist was deleted without the word")

	out.Reset()
	require.NoError(t, cleanupArtistsData(logCtx, &l, store, &out, strings.NewReader("DELETE_MORE_THAN_10\n"), lookup, 11, false))
	assert.Contains(t, out.String(), "Deleted 1 artist.")
}

// A server that stops answering ends the run before anything is deleted: after a
// broken server every remaining artist would look unknown.
func TestCleanupArtistsStopsWhenTheServerFails(t *testing.T) {
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)
	store, artists := cleanupStore(t, "One", "Two", "Three", "Four", "Five", "Six")

	var out bytes.Buffer
	lookup := &lookupStub{failAt: 2}
	err := cleanupArtistsData(logCtx, &l, store, &out, strings.NewReader("DELETE\n"), lookup, 1, false)
	require.ErrorContains(t, err, "the music server keeps failing")
	assert.NotContains(t, out.String(), "Deleted", "something was deleted although the server failed")

	for _, a := range artists {
		count, err := store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, a.ID)
		require.NoError(t, err)
		assert.EqualValues(t, 1, count, "artist %q was deleted", a.Name)
	}
}

// Nothing to do is not a failure, and the run does not ask the server about names
// it has no reason to check.
func TestCleanupArtistsWithNothingToDo(t *testing.T) {
	l := zerolog.Nop()
	logCtx := logger.NewContext(&l)
	store, _ := cleanupStore(t, "Known")

	var out bytes.Buffer
	lookup := &lookupStub{known: map[string]bool{"Known": true}}
	require.NoError(t, cleanupArtistsData(logCtx, &l, store, &out, strings.NewReader("DELETE\n"), lookup, 0, false))
	assert.Contains(t, out.String(), "No artist has 0 listens or fewer.")
	assert.Empty(t, lookup.asked, "the server was asked although nothing qualified")
}
