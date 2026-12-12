package handlers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/engine/middleware"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/models"
)

// The submit handler reads the configuration (the relay switch) before it looks at
// the payload, so the package needs a loaded cfg. The database directory is only
// there to satisfy the loader: these tests hand in their own store.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "raigeki-handlers-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "temp dir: %v\n", err)
		os.Exit(1)
	}
	if err := cfg.Load(func(key string) string {
		if key == cfg.DB_DIR_ENV {
			return dir
		}
		return ""
	}, "test"); err != nil {
		fmt.Fprintf(os.Stderr, "load cfg: %v\n", err)
		os.Exit(1)
	}

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// ignoredArtistServer builds the submit handler over an in-memory library with one
// rule in it, the way the server has it after `raigeki ignore-artist`.
func ignoredArtistServer(t *testing.T, ruleName string) (http.HandlerFunc, *sqlite.Sqlite) {
	t.Helper()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	user, err := store.SaveUser(context.Background(), db.SaveUserOpts{
		Username: "admin", Password: "hunter2hunter2", Role: models.UserRoleAdmin,
	})
	require.NoError(t, err)

	_, err = store.SaveIgnoredArtist(context.Background(), db.SaveIgnoredArtistOpts{Name: ruleName})
	require.NoError(t, err)

	h := LbzSubmitListenHandler(store, nil)
	return func(w http.ResponseWriter, r *http.Request) {
		// what the auth middleware does before the handler runs
		ctx := context.WithValue(r.Context(), middleware.UserContextKey, user)
		h(w, r.WithContext(ctx))
	}, store
}

func submit(t *testing.T, h http.HandlerFunc, body string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/apis/listenbrainz/1/submit-listens", strings.NewReader(body))
	rec := httptest.NewRecorder()
	h(rec, req)
	out, _ := io.ReadAll(rec.Result().Body)
	return string(out)
}

// The rule is the whole point: a scrobble of an ignored artist must not create the
// artist — or anything below it — and the client must not be told to retry.
func TestLbzSubmitListenDropsAScrobbleOfAnIgnoredArtist(t *testing.T) {
	h, store := ignoredArtistServer(t, "Spotify Ads")

	out := submit(t, h, `{"listen_type":"single","payload":[{
		"listened_at": 1700000000,
		"track_metadata": {
			"artist_name": "spotify ads",
			"release_name": "Promos",
			"track_name": "Buy something"
		}}]}`)

	assert.Contains(t, out, `"ok"`, "the client must not retry a listen the server dropped")

	var artists, listens int
	require.NoError(t, store.QueryRow(`SELECT COUNT(*) FROM artists`).Scan(&artists))
	require.NoError(t, store.QueryRow(`SELECT COUNT(*) FROM listens`).Scan(&listens))
	assert.Equal(t, 0, artists, "the ignored artist must not be created")
	assert.Equal(t, 0, listens)
}

// A playing_now of an ignored artist must not leave a now-playing entry behind,
// which is what the home page would show.
func TestLbzSubmitListenDropsAPlayingNowOfAnIgnoredArtist(t *testing.T) {
	h, store := ignoredArtistServer(t, "Spotify Ads")

	out := submit(t, h, `{"listen_type":"playing_now","payload":[{
		"track_metadata": {
			"artist_name": "Spotify Ads",
			"track_name": "Buy something"
		}}]}`)

	assert.Contains(t, out, `"ok"`)

	var tracks int
	require.NoError(t, store.QueryRow(`SELECT COUNT(*) FROM tracks`).Scan(&tracks))
	assert.Equal(t, 0, tracks)
}

// The guest artist counts as well: a client that names it only next to the
// MusicBrainz IDs is still naming it.
func TestLbzSubmitListenDropsAnIgnoredGuestArtist(t *testing.T) {
	h, store := ignoredArtistServer(t, "Guest Voice")

	out := submit(t, h, fmt.Sprintf(`{"listen_type":"single","payload":[{
		"listened_at": 1700000000,
		"track_metadata": {
			"artist_name": "Main Artist",
			"track_name": "Duet",
			"mbid_mapping": {"artists": [{"artist_credit_name": "Guest Voice"}]}
		}}]}`))

	assert.Contains(t, out, `"ok"`)

	var tracks int
	require.NoError(t, store.QueryRow(`SELECT COUNT(*) FROM tracks`).Scan(&tracks))
	assert.Equal(t, 0, tracks)
}

// An artist that is not in the list goes through untouched: the rule is one name,
// not a filter over everything.
func TestLbzSubmitListenStoresAnArtistThatIsNotIgnored(t *testing.T) {
	h, store := ignoredArtistServer(t, "Spotify Ads")

	out := submit(t, h, `{"listen_type":"single","payload":[{
		"listened_at": 1700000000,
		"track_metadata": {
			"artist_name": "Die drei ??? Kids",
			"track_name": "Folge 1"
		}}]}`)

	assert.Contains(t, out, `"ok"`)

	var artists int
	require.NoError(t, store.QueryRow(`SELECT COUNT(*) FROM artists`).Scan(&artists))
	assert.Equal(t, 1, artists, "the listener wanted this one")
}
