package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/engine"
	"github.com/thenktor/raigeki/engine/handlers"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/models"
)

// noEnv is the getenv the engine functions take: cfg is loaded in TestMain
// already, so the values are not read again.
func noEnv(string) string { return "" }

var session string
var apikey string
var loginOnce sync.Once
var apikeyOnce sync.Once

// loginForm posts the credentials to the form the web interface shows. That is
// the only way to get a session — the JSON API has no login route anymore — and
// its redirect tells whether the credentials were accepted.
func loginForm(t *testing.T, username, password string) (session, location string) {
	t.Helper()
	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	form := url.Values{}
	form.Set("username", username)
	form.Set("password", password)

	resp, err := noRedirect.PostForm(host()+"/login", form)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	for _, c := range resp.Cookies() {
		if c.Name == "raigeki_session" && c.Value != "" {
			session = c.Value
		}
	}
	t.Logf("Login as %q: %s, session %q", username, resp.Header.Get("Location"), session)
	return session, resp.Header.Get("Location")
}

func login(t *testing.T) {
	loginOnce.Do(func() {
		var location string
		session, location = loginForm(t, cfg.DefaultUsername(), cfg.DefaultPassword())
		require.Equal(t, "/", location)
		require.NotEmpty(t, session)
	})
}

// refreshLogin logs in again with the current credentials. Needed after a
// password change, which intentionally invalidates existing sessions.
func refreshLogin(t *testing.T) {
	var location string
	session, location = loginForm(t, cfg.DefaultUsername(), cfg.DefaultPassword())
	require.Equal(t, "/", location)
	require.NotEmpty(t, session)
}

func makeAuthRequest(t *testing.T, session, method, endpoint string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequest(method, host()+endpoint, body)
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{
		Name:  "raigeki_session",
		Value: session,
	})
	req.Header.Set("Content-Type", "application/json")
	t.Logf("Making request to %s with session: %s", endpoint, session)
	return http.DefaultClient.Do(req)
}

// Expects a valid session
func getApiKey(t *testing.T) {
	apikeyOnce.Do(func() {
		// The server no longer hands out a key on the first start, so the tests
		// make one the way a reader has to.
		if len(allApiKeys(t)) == 0 {
			require.NoError(t, engine.AddApiKey(noEnv, io.Discard, "vTest", "testsha", "tests"))
		}
		keys := allApiKeys(t)
		require.GreaterOrEqual(t, len(keys), 1)
		apikey = keys[0].Key
	})
}

// allApiKeys reads the keys of the account the way the settings page does: from
// the store, because no endpoint hands them out.
func allApiKeys(t *testing.T) []models.ApiKey {
	t.Helper()
	me, err := store.GetAdminUser(context.Background())
	require.NoError(t, err)
	require.NotNil(t, me)
	keys, err := store.GetApiKeysByUserID(context.Background(), me.ID)
	require.NoError(t, err)
	return keys
}

// The reads the long tests used to make over the API go through the store now:
// the web interface owns it, and the API no longer answers them.
func mustArtist(t *testing.T, id int32) *models.Artist {
	t.Helper()
	a, err := store.GetArtist(context.Background(), db.GetArtistOpts{ID: id})
	require.NoError(t, err)
	require.NotNil(t, a)
	return a
}

func mustAlbum(t *testing.T, id int32) *models.Album {
	t.Helper()
	a, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: id})
	require.NoError(t, err)
	require.NotNil(t, a)
	return a
}

func mustTrack(t *testing.T, id int32) *models.Track {
	t.Helper()
	tr, err := store.GetTrack(context.Background(), db.GetTrackOpts{ID: id})
	require.NoError(t, err)
	require.NotNil(t, tr)
	return tr
}

// assertNoOrphans fails when a merge or a delete left a row behind that has no
// place in the library: a track without an artist or a listen, an album without an
// artist or without a track, an artist without a track.
func assertNoOrphans(t *testing.T, why string) {
	t.Helper()
	orphans, err := store.OrphanCounts(context.Background())
	require.NoError(t, err)
	assert.Zero(t, orphans.TracksWithoutArtists, "%s: tracks without an artist", why)
	assert.Zero(t, orphans.AlbumsWithoutArtists, "%s: albums without an artist", why)
	assert.Zero(t, orphans.AlbumsWithoutTracks, "%s: albums without a track", why)
	assert.Zero(t, orphans.ArtistsWithoutTracks, "%s: artists without a track", why)
	assert.Zero(t, orphans.TracksWithoutListens, "%s: tracks without a listen", why)
}

// truncateTestData removes all music data from the server's database, leaving
// users, sessions, and api_keys intact. Deleting artists cascades to
// artist_aliases, artist_tracks, and artist_releases; the orphan trigger then
// deletes releases, which cascade to release_aliases, tracks, and track_aliases.
func truncateTestData(t *testing.T) {
	t.Helper()
	require.NoError(t, store.Exec("DELETE FROM listens"))
	require.NoError(t, store.Exec("DELETE FROM artists"))
	// Belt-and-suspenders: delete any releases the trigger may have missed
	// (e.g. releases that were never associated with an artist).
	require.NoError(t, store.Exec("DELETE FROM releases"))
}

func newTestDB() *sqlite.Sqlite {
	s, err := sqlite.NewInMemory()
	if err != nil {
		panic(err)
	}

	// insert a user into the db with id 1 to use for tests
	err = s.Exec(`INSERT INTO users (username, password) VALUES ('test', 0x123)`)
	if err != nil {
		panic(err)
	}

	return s
}

func doSubmitListens(t *testing.T) {
	login(t)
	getApiKey(t)
	bodies := []string{fmt.Sprintf(`{
		"listen_type": "single",
		"payload": [
			{
				"listened_at": %d,
				"track_metadata": {
					"additional_info": {
						"artist_mbids": [
							"efc787f0-046f-4a60-beff-77b398c8cdf4"
						],
						"artist_names": [
							"さユり"
						],
						"duration_ms": 275960,
						"recording_mbid": "21524d55-b1f8-45d1-b172-976cba447199",
						"release_group_mbid": "3281e0d9-fa44-4337-a8ce-6f264beeae16",
						"release_mbid": "eb790e90-0065-4852-b47d-bbeede4aa9fc",
						"submission_client": "navidrome",
						"submission_client_version": "0.56.1 (fa2cf362)"
					},
					"artist_name": "さユり",
					"release_name": "酸欠少女",
					"track_name": "花の塔"
				}
			}
		]
	}`, time.Now().Add(-2*time.Hour).Unix()), // yesterday
		fmt.Sprintf(`{
		"listen_type": "single",
		"payload": [
			{
				"listened_at": %d,
				"track_metadata": {
					"additional_info": {
						"artist_mbids": [
							"80b3cb83-b7a3-4f79-ad42-8325cefb3626"
						],
						"artist_names": [
							"キタニタツヤ"
						],
						"duration_ms": 197270,
						"recording_mbid": "4e909c21-e7a8-404d-b75a-0c8c2926efb0",
						"release_group_mbid": "89069d92-e495-462c-b189-3431551868ed",
						"release_mbid": "e16a49d6-77f3-4d73-b93c-cac855ce6ad5",
						"submission_client": "navidrome",
						"submission_client_version": "0.56.1 (fa2cf362)"
					},
					"artist_name": "キタニタツヤ",
					"release_name": "Where Our Blue Is",
					"track_name": "Where Our Blue Is"
				}
			}
		]
	}`, time.Now().Unix()),
		fmt.Sprintf(`{
		"listen_type": "single",
		"payload": [
			{
				"listened_at": %d,
				"track_metadata": {
					"additional_info": {
						"artist_mbids": [
							"1262ab85-308b-46e7-b0b5-91fef8e46b62"
						],
						"artist_names": [
							"ネクライトーキー"
						],
						"duration_ms": 241560,
						"recording_mbid": "8eec4f3f-a059-4217-aad1-fbf82e33e756",
						"release_group_mbid": "14f1aff0-dd19-4b42-82dd-720386b6d4c1",
						"release_mbid": "7762d7af-7b6c-454f-977e-1b261743e265",
						"submission_client": "navidrome",
						"submission_client_version": "0.56.1 (fa2cf362)"
					},
					"artist_name": "ネクライトーキー",
					"release_name": "ONE!",
					"track_name": "こんがらがった！"
				}
			}
		]
	}`, time.Now().Add(-1*time.Hour).Unix())}
	for _, body := range bodies {
		req, err := http.NewRequest("POST", host()+"/apis/listenbrainz/1/submit-listens", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Add("Authorization", fmt.Sprintf("Token %s", apikey))
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		respBytes, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, `{"status": "ok"}`, string(respBytes))
	}
}

func doSubmitListensForMergeConflict(t *testing.T) {
	login(t)
	getApiKey(t)
	tt := time.Now().Add(-2 * time.Hour).Unix() // yesterday
	bodies := []string{fmt.Sprintf(`{
		"listen_type": "single",
		"payload": [
			{
				"listened_at": %d,
				"track_metadata": {
					"additional_info": {
						"artist_mbids": [
							"efc787f0-046f-4a60-beff-77b398c8cdf4"
						],
						"artist_names": [
							"さユり"
						],
						"duration_ms": 275960,
						"recording_mbid": "21524d55-b1f8-45d1-b172-976cba447199",
						"release_group_mbid": "3281e0d9-fa44-4337-a8ce-6f264beeae16",
						"release_mbid": "eb790e90-0065-4852-b47d-bbeede4aa9fc",
						"submission_client": "navidrome",
						"submission_client_version": "0.56.1 (fa2cf362)"
					},
					"artist_name": "さユり",
					"release_name": "酸欠少女",
					"track_name": "花の塔"
				}
			}
		]
	}`, tt),
		fmt.Sprintf(`{
		"listen_type": "single",
		"payload": [
			{
				"listened_at": %d,
				"track_metadata": {
					"additional_info": {
						"artist_mbids": [
							"efc787f0-046f-4a60-beff-77b398c8cdf4"
						],
						"artist_names": [
							"Sayuri"
						],
						"duration_ms": 241560,
						"recording_mbid": "21524d55-b1f8-45d1-b172-976cba447199",
						"release_group_mbid": "3281e0d9-fa44-4337-a8ce-6f264beeae16",
						"release_mbid": "eb790e90-0065-4852-b47d-bbeede4aa9fc",
						"submission_client": "navidrome",
						"submission_client_version": "0.56.1 (fa2cf362)"
					},
					"artist_name": "Sayuri",
					"release_name": "Sanketsu Girl",
					"track_name": "Tower of Flower"
				}
			}
		]
	}`, tt)}
	for _, body := range bodies {
		req, err := http.NewRequest("POST", host()+"/apis/listenbrainz/1/submit-listens", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Add("Authorization", fmt.Sprintf("Token %s", apikey))
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		respBytes, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, `{"status": "ok"}`, string(respBytes))
	}
}

func TestGetters(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// the listen reached the artist its scrobble named
	assert.Equal(t, "さユり", mustArtist(t, 1).Name)
	assert.Equal(t, "酸欠少女", mustAlbum(t, 1).Title)
	assert.Equal(t, "花の塔", mustTrack(t, 1).Title)

	// three listens, the newest first
	listens, err := store.GetListensPaginated(context.Background(), db.GetItemsOpts{
		Page: 1, Limit: 100, Timeframe: db.Timeframe{Period: db.PeriodAllTime},
	})
	require.NoError(t, err)
	require.Len(t, listens.Items, 3)
	assert.EqualValues(t, 2, listens.Items[0].Track.ID)
	assert.Equal(t, "Where Our Blue Is", listens.Items[0].Track.Title)

	// the charts rank all three artists, albums and tracks
	tf := db.Timeframe{Period: db.PeriodAllTime}
	artists, err := store.GetTopArtistsPaginated(context.Background(), db.GetItemsOpts{Page: 1, Limit: 100, Timeframe: tf})
	require.NoError(t, err)
	require.Len(t, artists.Items, 3)
	albums, err := store.GetTopAlbumsPaginated(context.Background(), db.GetItemsOpts{Page: 1, Limit: 100, Timeframe: tf})
	require.NoError(t, err)
	require.Len(t, albums.Items, 3)
	tracks, err := store.GetTopTracksPaginated(context.Background(), db.GetItemsOpts{Page: 1, Limit: 100, Timeframe: tf})
	require.NoError(t, err)
	require.Len(t, tracks.Items, 3)

	truncateTestData(t)
}

// Merging moved to the command line. These tests drive the engine functions
// that the binary calls; they write to the same database the server reads.
func TestMerge(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	require.NoError(t, engine.MergeTrack(noEnv, io.Discard, strings.NewReader("MERGE\n"), "vTest", "testsha", 2, 1, false))
	assertNoOrphans(t, "merge-track")
	assert.EqualValues(t, 2, mustTrack(t, 2).ListenCount)

	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	require.NoError(t, engine.MergeArtist(noEnv, io.Discard, strings.NewReader("MERGE\n"), "vTest", "testsha", 2, 1, false, false))
	assertNoOrphans(t, "merge-artist")
	assert.EqualValues(t, 2, mustArtist(t, 2).ListenCount)

	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	require.NoError(t, engine.MergeAlbum(noEnv, io.Discard, strings.NewReader("MERGE\n"), "vTest", "testsha", 2, 1, false, false))
	assertNoOrphans(t, "merge-album")
	assert.EqualValues(t, 2, mustAlbum(t, 2).ListenCount)

	truncateTestData(t)
}

func TestMerge_ConflictingListens(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens For Merge Conflict", doSubmitListensForMergeConflict)

	require.NoError(t, engine.MergeArtist(noEnv, io.Discard, strings.NewReader("MERGE\n"), "vTest", "testsha", 1, 2, false, false))
	assertNoOrphans(t, "merge-artist with conflicts")

	// conflicting listens are ignored on merge, so only one remains
	assert.EqualValues(t, 1, mustArtist(t, 1).ListenCount)

	// the merged-away artist is gone
	_, err := store.GetArtist(context.Background(), db.GetArtistOpts{ID: 2})
	assert.Error(t, err)
}

func TestValidateToken(t *testing.T) {
	login(t)
	getApiKey(t)

	req, err := http.NewRequest("GET", host()+"/apis/listenbrainz/1/validate-token", nil)
	require.NoError(t, err)
	req.Header.Add("Authorization", fmt.Sprintf("Token %s", apikey))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	var actual handlers.LbzValidateResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&actual))
	t.Log(actual)
	var expected handlers.LbzValidateResponse
	expected.Code = 200
	expected.Message = "Token valid."
	expected.Valid = true
	expected.UserName = "test"
	assert.True(t, assert.ObjectsAreEqual(expected, actual))

	req, err = http.NewRequest("GET", host()+"/apis/listenbrainz/1/validate-token", nil)
	require.NoError(t, err)
	req.Header.Add("Authorization", "Token thisisasuperinvalidtoken")
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)

	req, err = http.NewRequest("GET", host()+"/apis/listenbrainz/1/validate-token", nil)
	require.NoError(t, err)
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)
}

// With the gate on, a page needs a session. The health endpoint stays open: a
// monitor has no cookie, and it is what tells it the instance is up.
func TestLoginGate(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	page := func() *http.Response {
		t.Helper()
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
		resp, err := client.Get(host() + "/artist/3")
		require.NoError(t, err)
		return resp
	}

	// open by default
	require.Equal(t, http.StatusOK, page().StatusCode)

	cfg.SetLoginGate(true)
	defer cfg.SetLoginGate(false)

	resp := page()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode, "a page needs a session")
	assert.Equal(t, "/login?next=%2Fartist%2F3", resp.Header.Get("Location"))

	// the health check is not a page and has no cookie to send
	health, err := http.DefaultClient.Get(host() + "/apis/web/v1/health")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, health.StatusCode)

	// with a session the gate lets the page through
	req, err := http.NewRequest("GET", host()+"/artist/3", nil)
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{Name: "raigeki_session", Value: session})
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "ネクライトーキー")

	truncateTestData(t)
}

func TestAliasesAndSearch(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)
	ctx := context.Background()

	// adding an alias is a command on the server now
	require.NoError(t, engine.AddAlias(noEnv, io.Discard, "vTest", "testsha", "artist", 1, "Sayuri", false))

	actual, err := store.GetAllArtistAliases(ctx, 1)
	require.NoError(t, err)
	require.Len(t, actual, 2)
	assert.ElementsMatch(t, []models.Alias{
		{ID: 1, Alias: "さユり", Source: "Canonical", Primary: true},
		{ID: 1, Alias: "Sayuri", Source: "Manual", Primary: false},
	}, actual)

	require.NoError(t, engine.AddAlias(noEnv, io.Discard, "vTest", "testsha", "album", 1, "Sanketsu Girl", false))

	albumAliases, err := store.GetAllAlbumAliases(ctx, 1)
	require.NoError(t, err)
	require.Len(t, albumAliases, 2)
	assert.ElementsMatch(t, []models.Alias{
		{ID: 1, Alias: "酸欠少女", Source: "Canonical", Primary: true},
		{ID: 1, Alias: "Sanketsu Girl", Source: "Manual", Primary: false},
	}, albumAliases)

	require.NoError(t, engine.AddAlias(noEnv, io.Discard, "vTest", "testsha", "track", 1, "Tower of Flower", false))

	// choosing the display name is a command on the server now; the title of the
	// track is that name from then on
	require.NoError(t, engine.SetPrimaryAlias(noEnv, io.Discard, "vTest", "testsha", "track", 1, "Tower of Flower"))
	assert.Equal(t, "Tower of Flower", mustTrack(t, 1).Title)

	require.NoError(t, engine.SetPrimaryAlias(noEnv, io.Discard, "vTest", "testsha", "artist", 1, "Sayuri"))

	// searching finds an album by its alias and an artist by the new name
	albums, err := store.SearchAlbums(ctx, "Sanketsu")
	require.NoError(t, err)
	require.Len(t, albums, 1)
	assert.Equal(t, "酸欠少女", albums[0].Title)

	artists, err := store.SearchArtists(ctx, "Sayuri")
	require.NoError(t, err)
	require.Len(t, artists, 1)
	assert.Equal(t, "Sayuri", artists[0].Name)

	truncateTestData(t)
}

// The statistics page prints the averages, so it has to survive a library with
// no artists to divide by. Without the guard they would be NaN; the page would
// say so. It was the API that used to answer that case with an empty body.
func TestStatisticsOnAnEmptyLibrary(t *testing.T) {
	truncateTestData(t)

	page := func() string {
		t.Helper()
		resp, err := http.DefaultClient.Get(host() + "/statistics")
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		resp.Body.Close()
		return string(body)
	}

	empty := page()
	assert.Contains(t, empty, "tracks / artist")
	assert.NotContains(t, empty, "NaN")
	assert.Contains(t, empty, `<span class="stat-v">0.0</span>`)

	t.Run("Submit Listens", doSubmitListens)

	// three artists, three albums and three tracks: one of each per artist
	filled := page()
	assert.NotContains(t, filled, "NaN")
	assert.Contains(t, filled, `<span class="stat-v">1.0</span>`)
}

func TestAuth(t *testing.T) {
	// logs in through the form of the web interface
	s, location := loginForm(t, cfg.DefaultUsername(), cfg.DefaultPassword())
	require.Equal(t, "/", location)
	require.NotEmpty(t, s)

	var resp *http.Response

	req, err := http.NewRequest("GET", host()+"/settings", nil)
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{
		Name:  "raigeki_session",
		Value: s,
	})
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	require.NoError(t, engine.RenameUser(noEnv, io.Discard, "vTest", "testsha", "new"))

	// the name is changed where it is stored; the session survives because it
	// belongs to the account, not to its name
	me, err := store.GetAdminUser(context.Background())
	require.NoError(t, err)
	require.NotNil(t, me)
	require.Equal(t, "new", me.Username)
	resp, err = makeAuthRequest(t, s, "GET", "/settings", nil)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode, "the session survives the rename")

	// the password is changed in the web interface, which is the only place left
	// for it besides reset-password
	changePassword := func(from, to string) {
		t.Helper()
		form := url.Values{}
		form.Set("current_password", from)
		form.Set("new_password", to)
		form.Set("confirm_password", to)
		req, err := http.NewRequest("POST", host()+"/private/password", strings.NewReader(form.Encode()))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "raigeki_session", Value: s})
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, 200, resp.StatusCode, "redirects to /settings, which http.DefaultClient follows")
	}
	changePassword(cfg.DefaultPassword(), "supersecret")

	// login with old password fails: back to the form, no cookie
	dead, location := loginForm(t, cfg.DefaultUsername(), cfg.DefaultPassword())
	require.Empty(t, dead)
	require.Contains(t, location, "err=")

	// reset both so other tests dont fail
	changePassword("supersecret", cfg.DefaultPassword())
	require.NoError(t, engine.RenameUser(noEnv, io.Discard, "vTest", "testsha", cfg.DefaultUsername()))

	// creates an api key — a command on the server now, the key is the last
	// column it prints
	var out bytes.Buffer
	require.NoError(t, engine.AddApiKey(noEnv, &out, "vTest", "testsha", "testing"))
	// the command prints a table whose last column is the key; the log lines
	// around it are structured JSON, so look for the 48 characters
	var response struct{ Key string }
	for _, line := range strings.Split(out.String(), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 && len(fields[len(fields)-1]) == 48 {
			response.Key = fields[len(fields)-1]
		}
	}
	require.NotEmpty(t, response.Key, "the command prints the key: %s", out.String())

	// validates api key
	req, err = http.NewRequest("GET", host()+"/apis/listenbrainz/1/validate-token", nil)
	require.NoError(t, err)
	req.Header.Add("Authorization", fmt.Sprintf("Token %s", response.Key))
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	var actual handlers.LbzValidateResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&actual))
	var expected handlers.LbzValidateResponse
	expected.Code = 200
	expected.Message = "Token valid."
	expected.Valid = true
	expected.UserName = "test"
	assert.True(t, assert.ObjectsAreEqual(expected, actual))

	// changes api key label — a command on the server now
	login(t) // i dont care about using the new session anymore
	var id int32
	for _, k := range allApiKeys(t) {
		if k.Key == response.Key {
			id = k.ID
		}
	}
	require.NotZero(t, id, "the key the command printed is stored with an id")
	require.NoError(t, engine.RenameApiKey(noEnv, io.Discard, "vTest", "testsha", id, "well tested"))
	var label string
	for _, k := range allApiKeys(t) {
		if k.ID == id {
			label = k.Label
		}
	}
	assert.Equal(t, "well tested", label)

	// logs out through the web interface, which clears the cookie
	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err = http.NewRequest("POST", host()+"/logout", nil)
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{Name: "raigeki_session", Value: s})
	resp, err = noRedirect.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	var cleared bool
	for _, c := range resp.Cookies() {
		if c.Name == "raigeki_session" && c.MaxAge < 0 {
			cleared = true
		}
	}
	require.True(t, cleared, "logout clears the session cookie")

	// the session is gone in the database too: the settings page sends it to the
	// login form instead of rendering
	req, err = http.NewRequest("GET", host()+"/settings", nil)
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{Name: "raigeki_session", Value: s})
	resp, err = noRedirect.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.True(t, strings.HasPrefix(resp.Header.Get("Location"), "/login"), resp.Header.Get("Location"))

	// the credential changes above invalidated the session the other tests
	// share, so start a fresh one
	refreshLogin(t)
}

// What /apis/web used to offer besides health is gone: no reads, no writes, no
// metadata editing. Every route under the prefix answers 404 now, with a session
// and with a key, so the answer does not depend on the credential.
func TestTheApiOnlyServesHealth(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)
	login(t)
	getApiKey(t)

	former := []struct{ method, path string }{
		{"GET", "/apis/web/v1/artist/1"},
		{"GET", "/apis/web/v1/artist/1/aliases"},
		{"GET", "/apis/web/v1/artist/1/interest?buckets=6"},
		{"GET", "/apis/web/v1/album/1"},
		{"GET", "/apis/web/v1/album/1/artists"},
		{"GET", "/apis/web/v1/listens"},
		{"GET", "/apis/web/v1/listen-activity"},
		{"GET", "/apis/web/v1/first-activity"},
		{"GET", "/apis/web/v1/now-playing"},
		{"GET", "/apis/web/v1/stats"},
		{"GET", "/apis/web/v1/summary"},
		{"GET", "/apis/web/v1/search?q=Sayuri"},
		{"GET", "/apis/web/v1/top/artists"},
		{"GET", "/apis/web/v1/user/apikeys"},
		{"GET", "/apis/web/v1/export"},
		{"POST", "/apis/web/v1/listens"},
		{"PATCH", "/apis/web/v1/artist/1"},
		{"DELETE", "/apis/web/v1/track/1"},
		{"POST", "/apis/web/v1/artist/2/merge"},
		{"PATCH", "/apis/web/v1/track/1/artists/1"},
		{"POST", "/apis/web/v1/track/1/artists"},
		{"POST", "/apis/web/v1/artist/1/aliases"},
		{"PATCH", "/apis/web/v1/artist/1/aliases/primary"},
		{"PATCH", "/apis/web/v1/artist/1/image"},
		{"PATCH", "/apis/web/v1/user"},
		{"POST", "/apis/web/v1/user/apikeys"},
		{"DELETE", "/apis/web/v1/user/apikeys/1"},
	}
	for _, tc := range former {
		req, err := http.NewRequest(tc.method, host()+tc.path, strings.NewReader(`{}`))
		require.NoError(t, err)
		req.AddCookie(&http.Cookie{Name: "raigeki_session", Value: session})
		req.Header.Add("Authorization", "Token "+apikey)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "%s %s", tc.method, tc.path)
	}

	// the health check is the one route that stayed
	resp, err := http.DefaultClient.Get(host() + "/apis/web/v1/health")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	truncateTestData(t)
}

// Deleting a listen happens on the server; the track's count has to go to zero.
func TestDeleteListen(t *testing.T) {
	login(t)
	getApiKey(t)

	truncateTestData(t)

	body := `{
		"listen_type": "single",
		"payload": [
			{
				"listened_at": 1749475719,
				"track_metadata": {
					"additional_info": {
						"artist_mbids": [
							"80b3cb83-b7a3-4f79-ad42-8325cefb3626"
						],
						"artist_names": [
							"キタニタツヤ"
						],
						"duration_ms": 197270,
						"recording_mbid": "4e909c21-e7a8-404d-b75a-0c8c2926efb0",
						"release_group_mbid": "89069d92-e495-462c-b189-3431551868ed",
						"release_mbid": "e16a49d6-77f3-4d73-b93c-cac855ce6ad5",
						"submission_client": "navidrome",
						"submission_client_version": "0.56.1 (fa2cf362)"
					},
					"artist_name": "キタニタツヤ",
					"release_name": "Where Our Blue Is",
					"track_name": "Where Our Blue Is"
				}
			}
		]
	}`

	req, err := http.NewRequest("POST", host()+"/apis/listenbrainz/1/submit-listens", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Add("Authorization", fmt.Sprintf("Token %s", apikey))
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	respBytes, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, `{"status": "ok"}`, string(respBytes))

	require.NoError(t, engine.DeleteListen(noEnv, io.Discard, strings.NewReader("DELETE\n"), "vTest", "testsha", 1, 1749475719, false))

	// a second delete finds nothing and says so instead of pretending
	require.ErrorContains(t,
		engine.DeleteListen(noEnv, io.Discard, strings.NewReader("DELETE\n"), "vTest", "testsha", 1, 1749475719, false),
		"has no listen at")

	// listen is deleted
	assert.EqualValues(t, 0, mustTrack(t, 1).ListenCount)
}

// The artwork upload lives in the web interface; the API has no endpoint for it.
func TestReplaceImage(t *testing.T) {
	upload := func(t *testing.T, target string) *http.Response {
		t.Helper()
		buf := &bytes.Buffer{}
		mpw := multipart.NewWriter(buf)
		w, err := mpw.CreateFormFile("image", path.Join("..", "test_assets", "yuu.jpg"))
		require.NoError(t, err)
		f, err := os.Open(path.Join("..", "test_assets", "yuu.jpg"))
		require.NoError(t, err)
		defer f.Close()
		_, err = io.Copy(w, f)
		require.NoError(t, err)
		require.NoError(t, mpw.Close())

		req, err := http.NewRequest("POST", host()+target, buf)
		require.NoError(t, err)
		req.AddCookie(&http.Cookie{Name: "raigeki_session", Value: session})
		req.Header.Add("Content-Type", mpw.FormDataContentType())
		// the form answers with a redirect back to the page; do not follow it
		// or the test would see the rendered page instead of the status
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
		resp, err := client.Do(req)
		require.NoError(t, err)
		return resp
	}

	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	resp := upload(t, "/private/artist/1/image")
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	a, err := store.GetArtist(context.Background(), db.GetArtistOpts{ID: 1})
	require.NoError(t, err)
	assert.NotEmpty(t, a.Image.Small, "the artist has an artwork")

	resp = upload(t, "/private/album/1/image")
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	al, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: 1})
	require.NoError(t, err)
	assert.NotEmpty(t, al.Image.Small, "the album has an artwork")

	truncateTestData(t)
}

func TestSetPrimaryArtist(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// set and unset track primary artist, a command on the server now

	require.NoError(t, engine.SetPrimaryArtist(noEnv, io.Discard, "vTest", "testsha", "track", 1, 1, false))

	exists, err := store.RowExists(`
    SELECT EXISTS (
      SELECT 1 FROM artist_tracks
      WHERE track_id = $1 AND artist_id = $2 AND is_primary = $3
    )`, 1, 1, false)
	require.NoError(t, err)
	assert.True(t, exists, "expected artist is_primary to be false")

	require.NoError(t, engine.SetPrimaryArtist(noEnv, io.Discard, "vTest", "testsha", "track", 1, 1, true))

	exists, err = store.RowExists(`
    SELECT EXISTS (
      SELECT 1 FROM artist_tracks
      WHERE track_id = $1 AND artist_id = $2 AND is_primary = $3
    )`, 1, 1, true)
	require.NoError(t, err)
	assert.True(t, exists, "expected artist is_primary to be true")

	// set and unset album primary artist

	require.NoError(t, engine.SetPrimaryArtist(noEnv, io.Discard, "vTest", "testsha", "album", 1, 1, false))

	exists, err = store.RowExists(`
    SELECT EXISTS (
      SELECT 1 FROM artist_releases
      WHERE release_id = $1 AND artist_id = $2 AND is_primary = $3
    )`, 1, 1, false)
	require.NoError(t, err)
	assert.True(t, exists, "expected artist is_primary to be false")

	require.NoError(t, engine.SetPrimaryArtist(noEnv, io.Discard, "vTest", "testsha", "album", 1, 1, true))

	exists, err = store.RowExists(`
    SELECT EXISTS (
      SELECT 1 FROM artist_releases
      WHERE release_id = $1 AND artist_id = $2 AND is_primary = $3
    )`, 1, 1, true)
	require.NoError(t, err)
	assert.True(t, exists, "expected artist is_primary to be true")

	// create a new track with multiple artists to make sure only one is primary at a time

	listenBody := `{
		"listen_type": "single",
		"payload": [
			{
				"listened_at": 1749475719,
				"track_metadata": {
					"additional_info": {
						"artist_names": [
							"Rat Tally",
							"Madeline Kenney"
						],
						"duration_ms": 197270,
						"submission_client": "navidrome",
						"submission_client_version": "0.56.1 (fa2cf362)"
					},
					"artist_name": "Rat Tally feat. Madeline Kenney",
					"release_name": "In My Car",
					"track_name": "In My Car"
				}
			}
		]
	}`

	req, err := http.NewRequest("POST", host()+"/apis/listenbrainz/1/submit-listens", strings.NewReader(listenBody))
	require.NoError(t, err)
	req.Header.Add("Authorization", fmt.Sprintf("Token %s", apikey))
	req.Header.Add("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	respBytes, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, `{"status": "ok"}`, string(respBytes))

	// ensure only one artist can be primary at once

	require.NoError(t, engine.SetPrimaryArtist(noEnv, io.Discard, "vTest", "testsha", "album", 4, 4, true))
	require.NoError(t, engine.SetPrimaryArtist(noEnv, io.Discard, "vTest", "testsha", "album", 4, 5, true))
	require.NoError(t, engine.SetPrimaryArtist(noEnv, io.Discard, "vTest", "testsha", "track", 4, 4, true))
	require.NoError(t, engine.SetPrimaryArtist(noEnv, io.Discard, "vTest", "testsha", "track", 4, 5, true))

	count, err := store.Count(`SELECT COUNT(*) FROM artist_releases WHERE release_id = $1 AND is_primary = $2`, 4, true)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "expected only one primary artist for release")
	count, err = store.Count(`SELECT COUNT(*) FROM artist_tracks WHERE track_id = $1 AND is_primary = $2`, 4, true)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "expected only one primary artist for track")
}

func TestUpdateArtists_Track(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// happy path: add artist 2 to track 1, a command on the server now
	require.NoError(t, engine.AddTrackArtist(noEnv, io.Discard, "vTest", "testsha", 1, []int32{2}))

	exists, err := store.RowExists(`
		SELECT EXISTS (
			SELECT 1 FROM artist_tracks
			WHERE track_id = $1 AND artist_id = $2
		)`, 1, 2)
	require.NoError(t, err)
	assert.True(t, exists, "expected artist 2 to be associated with track 1")

	// the album of the track gets the artist too, which is what the route did
	albumID, err := store.Count(`SELECT release_id FROM tracks WHERE id = $1`, 1)
	require.NoError(t, err)
	exists, err = store.RowExists(`
		SELECT EXISTS (
			SELECT 1 FROM artist_releases
			WHERE release_id = $1 AND artist_id = $2 AND is_primary = $3
		)`, albumID, 2, false)
	require.NoError(t, err)
	assert.True(t, exists, "expected artist 2 to be associated with the album as a non-primary artist")

	// happy path: remove artist 2 from track 1 — a command on the server now
	require.NoError(t, engine.RemoveTrackArtist(noEnv, io.Discard, strings.NewReader("DELETE\n"), "vTest", "testsha", 1, 2, false))
	assertNoOrphans(t, "remove-track-artist")

	exists, err = store.RowExists(`
		SELECT EXISTS (
			SELECT 1 FROM artist_tracks
			WHERE track_id = $1 AND artist_id = $2
		)`, 1, 2)
	require.NoError(t, err)
	assert.False(t, exists, "expected artist 2 to be removed from track 1")

	// unknown ids are refused before anything is written
	require.ErrorContains(t, engine.AddTrackArtist(noEnv, io.Discard, "vTest", "testsha", 1, []int32{999999}), "no artist with id 999999")
	require.ErrorContains(t, engine.AddTrackArtist(noEnv, io.Discard, "vTest", "testsha", 999999, []int32{2}), "no track with id 999999")

	truncateTestData(t)
}

func TestUpdateArtists_Album(t *testing.T) {
	ctx := context.Background()
	truncateTestData(t)

	// Two artists on one album, both on both of its tracks, with a listen on
	// each track: the data the scrobbler produces.
	first, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Album First"})
	require.NoError(t, err)
	second, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Album Second"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Shared Album", ArtistIDs: []int32{first.ID, second.ID}})
	require.NoError(t, err)
	userID, err := store.Count(`SELECT id FROM users LIMIT 1`)
	require.NoError(t, err)
	var tracks []int32
	for i, title := range []string{"One", "Two"} {
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: title, AlbumID: album.ID, ArtistIDs: []int32{first.ID, second.ID}})
		require.NoError(t, err)
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{
			TrackID: track.ID,
			Time:    time.Now().Add(-time.Duration(i+1) * time.Minute),
			UserID:  int32(userID),
		}))
		tracks = append(tracks, track.ID)
	}

	// the artist credited first on the album stays
	require.ErrorContains(t, engine.RemoveAlbumArtist(noEnv, io.Discard, strings.NewReader("DELETE\n"), "vTest", "testsha", album.ID, first.ID, false),
		"is the primary artist of the album")

	// nothing happens without the word
	require.ErrorContains(t, engine.RemoveAlbumArtist(noEnv, io.Discard, strings.NewReader("ja\n"), "vTest", "testsha", album.ID, second.ID, false),
		"nothing was deleted")

	// unknown ids and an artist that is not on the album are refused before
	// anything is written
	require.ErrorContains(t, engine.RemoveAlbumArtist(noEnv, io.Discard, strings.NewReader("DELETE\n"), "vTest", "testsha", 999999, second.ID, false),
		"no album with id 999999")
	require.ErrorContains(t, engine.RemoveAlbumArtist(noEnv, io.Discard, strings.NewReader("DELETE\n"), "vTest", "testsha", album.ID, 999999, false),
		"no artist with id 999999")

	// happy path: the artist goes from the album and from both of its tracks
	require.NoError(t, engine.RemoveAlbumArtist(noEnv, io.Discard, strings.NewReader("DELETE\n"), "vTest", "testsha", album.ID, second.ID, false))
	assertNoOrphans(t, "remove-album-artist")

	count, err := store.Count(`SELECT COUNT(*) FROM artist_releases WHERE release_id = $1 AND artist_id = $2`, album.ID, second.ID)
	require.NoError(t, err)
	assert.Zero(t, count, "the album still credits the artist")

	for _, trackID := range tracks {
		count, err = store.Count(`SELECT COUNT(*) FROM artist_tracks WHERE track_id = $1 AND artist_id = $2`, trackID, second.ID)
		require.NoError(t, err)
		assert.Zero(t, count, "track %d still credits the artist", trackID)
		count, err = store.Count(`SELECT COUNT(*) FROM artist_tracks WHERE track_id = $1 AND artist_id = $2`, trackID, first.ID)
		require.NoError(t, err)
		assert.EqualValues(t, 1, count, "track %d lost its other artist", trackID)
	}

	// the artist had no other track, so the removal takes the artist with it
	count, err = store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, second.ID)
	require.NoError(t, err)
	assert.Zero(t, count, "the artist without a track was kept")

	truncateTestData(t)
}

// The last artist of an album is not a credit to take away: the release and its
// tracks would go with it, and their listens too.
func TestRemoveAlbumArtistRefusesTheLastArtist(t *testing.T) {
	ctx := context.Background()
	truncateTestData(t)

	only, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Album Only"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "One Artist Album", ArtistIDs: []int32{only.ID}})
	require.NoError(t, err)
	// the flag is what decides: a single artist that is not the primary one gets
	// past the first check and must still be refused
	require.NoError(t, store.SetPrimaryAlbumArtist(ctx, album.ID, only.ID, false))

	require.ErrorContains(t, engine.RemoveAlbumArtist(noEnv, io.Discard, strings.NewReader("DELETE\n"), "vTest", "testsha", album.ID, only.ID, false),
		"is the only one of the album")

	exists, err := store.RowExists(`SELECT EXISTS (SELECT 1 FROM artist_releases WHERE release_id = $1)`, album.ID)
	require.NoError(t, err)
	assert.True(t, exists, "the refusal wrote something")

	truncateTestData(t)
}

// One listen by track id is a command on the server now; the API route that
// took it is gone with the rest of the write endpoints.
func TestAddListen(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	unix := time.Now().Unix() - 60
	require.NoError(t, engine.AddListen(noEnv, io.Discard, "vTest", "testsha", 1, unix, "command line"))
	count, err := store.Count(`SELECT COUNT(*) FROM listens WHERE track_id = $1`, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 2, count, "the second listen was written")

	// a stamp in the future is refused instead of stored
	require.ErrorContains(t, engine.AddListen(noEnv, io.Discard, "vTest", "testsha", 1, time.Now().Unix()+60, "command line"),
		"is in the future")

	// the track it names has to exist
	require.ErrorContains(t, engine.AddListen(noEnv, io.Discard, "vTest", "testsha", 999999, unix, ""),
		"no track with id 999999")

	truncateTestData(t)
}

// MergeAlbums reads the artists through a second connection while its transaction
// is open, which the single-connection in-memory store cannot do — so the merge
// path of fix-album-titles runs against the file database.
func TestFixAlbumTitlesMerges(t *testing.T) {
	truncateTestData(t)
	ctx := context.Background()

	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Gamma Ray"})
	require.NoError(t, err)
	pseudo, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Rebellion", ArtistIDs: []int32{artist.ID}, MusicBrainzID: uuid.MustParse("55555555-5555-5555-5555-555555555555")})
	require.NoError(t, err)
	_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Rebellion", AlbumID: pseudo.ID, ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	// an album with several tracks, one of them is the title track
	real, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Power Plant", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	for _, title := range []string{"Power Plant", "Another"} {
		_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: title, AlbumID: real.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
	}

	mbzc := &mbz.MbzMockCaller{Releases: map[uuid.UUID]*mbz.MusicBrainzRelease{
		uuid.MustParse("55555555-5555-5555-5555-555555555555"): {
			Title:        "Power Plant",
			ArtistCredit: []mbz.MusicBrainzArtistCredit{{Name: "Gamma Ray", Artist: mbz.MusicBrainzArtist{Name: "Gamma Ray"}}},
		},
	}}

	l := zerolog.Nop()
	var out bytes.Buffer
	require.NoError(t, engine.FixAlbumTitlesData(logger.NewContext(&l), &l, store, &out, strings.NewReader("FIX\n"), mbzc, true, true))

	// the album named after its track is gone, its track hangs on the real album
	_, err = store.GetAlbum(ctx, db.GetAlbumOpts{ID: pseudo.ID})
	require.Error(t, err)
	count, err := store.Count(`SELECT COUNT(*) FROM tracks WHERE release_id = ?`, real.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 3, count)

	truncateTestData(t)
}
