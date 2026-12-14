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
	"strconv"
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
func getApiKey(t *testing.T, session string) {
	apikeyOnce.Do(func() {
		resp, err := makeAuthRequest(t, session, "GET", "/apis/web/v1/user/apikeys", nil)
		require.NoError(t, err)
		var keys []models.ApiKey
		err = json.NewDecoder(resp.Body).Decode(&keys)
		require.NoError(t, err)
		require.GreaterOrEqual(t, len(keys), 1)
		apikey = keys[0].Key
	})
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
	getApiKey(t, session)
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
	getApiKey(t, session)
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
	// Artist was saved
	resp, err := http.DefaultClient.Get(host() + "/apis/web/v1/artist/1")
	assert.NoError(t, err)
	var artist models.Artist
	err = json.NewDecoder(resp.Body).Decode(&artist)
	require.NoError(t, err)
	assert.Equal(t, "さユり", artist.Name)

	// Album was saved
	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/album/1")
	assert.NoError(t, err)
	var album models.Album
	err = json.NewDecoder(resp.Body).Decode(&album)
	require.NoError(t, err)
	assert.Equal(t, "酸欠少女", album.Title)

	// Track was saved
	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/track/1")
	assert.NoError(t, err)
	var track models.Track
	err = json.NewDecoder(resp.Body).Decode(&track)
	require.NoError(t, err)
	assert.Equal(t, "花の塔", track.Title)

	// Listen was saved
	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/listens?period=all_time")
	assert.NoError(t, err)
	var listens db.PaginatedResponse[models.Listen]
	err = json.NewDecoder(resp.Body).Decode(&listens)
	require.NoError(t, err)
	require.Len(t, listens.Items, 3)
	assert.EqualValues(t, 2, listens.Items[0].Track.ID)
	assert.Equal(t, "Where Our Blue Is", listens.Items[0].Track.Title)

	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/top/artists?period=all_time")
	assert.NoError(t, err)
	var artists db.PaginatedResponse[models.Artist]
	err = json.NewDecoder(resp.Body).Decode(&artists)
	require.NoError(t, err)
	require.Len(t, artists.Items, 3)

	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/top/albums?period=all_time")
	assert.NoError(t, err)
	var albums db.PaginatedResponse[models.Album]
	err = json.NewDecoder(resp.Body).Decode(&albums)
	require.NoError(t, err)
	require.Len(t, albums.Items, 3)

	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/top/tracks?period=all_time")
	assert.NoError(t, err)
	var tracks db.PaginatedResponse[models.Track]
	err = json.NewDecoder(resp.Body).Decode(&tracks)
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
	resp, err := http.DefaultClient.Get(host() + "/apis/web/v1/track/2")
	require.NoError(t, err)
	var track models.Track
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&track))
	assert.EqualValues(t, 2, track.ListenCount)

	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	require.NoError(t, engine.MergeArtist(noEnv, io.Discard, strings.NewReader("MERGE\n"), "vTest", "testsha", 2, 1, false, false))
	assertNoOrphans(t, "merge-artist")
	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/artist/2")
	require.NoError(t, err)
	var artist models.Artist
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&artist))
	assert.EqualValues(t, 2, artist.ListenCount)

	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	require.NoError(t, engine.MergeAlbum(noEnv, io.Discard, strings.NewReader("MERGE\n"), "vTest", "testsha", 2, 1, false, false))
	assertNoOrphans(t, "merge-album")
	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/album/2")
	require.NoError(t, err)
	var album models.Album
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&album))
	assert.EqualValues(t, 2, album.ListenCount)

	truncateTestData(t)
}

func TestMerge_ConflictingListens(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens For Merge Conflict", doSubmitListensForMergeConflict)

	require.NoError(t, engine.MergeArtist(noEnv, io.Discard, strings.NewReader("MERGE\n"), "vTest", "testsha", 1, 2, false, false))
	assertNoOrphans(t, "merge-artist with conflicts")

	resp, err := http.DefaultClient.Get(host() + "/apis/web/v1/artist/1")
	require.NoError(t, err)
	var artist models.Artist
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&artist))
	assert.EqualValues(t, 1, artist.ListenCount) // conflicting listens should be ignored on merge, so only one remains

	// old artist deleted
	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/artist/2")
	require.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
}

// Setting a MusicBrainz ID moved to the command line.
func TestSetMbidIsNotInTheAPI(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	for _, kind := range []string{"artist", "track"} {
		resp, err := makeAuthRequest(t, session, "PATCH", "/apis/web/v1/"+kind+"/1", strings.NewReader(`{"mbid":"11111111-2222-3333-4444-555555555555"}`))
		require.NoError(t, err)
		// the path still serves a GET, so only the method is gone
		assert.Equal(t, 405, resp.StatusCode, "%s: the route is gone", kind)
	}

	// nothing can be patched on an album any more, not even the flag
	resp, err := makeAuthRequest(t, session, "PATCH", "/apis/web/v1/album/1", strings.NewReader(`{"is_various_artists":true}`))
	require.NoError(t, err)
	assert.Equal(t, 405, resp.StatusCode, "the album only serves a GET now")

	truncateTestData(t)
}

// Deleting an api key moved to the command line.
func TestDeleteApiKeyIsNotInTheAPI(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// deleting and relabelling a key are commands on the server; no method is
	// left on this path, so it is not found at all
	for _, method := range []string{"DELETE", "PATCH"} {
		resp, err := makeAuthRequest(t, session, method, "/apis/web/v1/user/apikeys/1", strings.NewReader(`{"label":"x"}`))
		require.NoError(t, err)
		assert.Equal(t, 404, resp.StatusCode, method+" is gone")
	}

	resp, err := makeAuthRequest(t, session, "GET", "/apis/web/v1/user/apikeys", nil)
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "the keys are still listed")

	truncateTestData(t)
}

// Deleting a single listen moved to the command line.
func TestDeleteListenIsNotInTheAPI(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	resp, err := makeAuthRequest(t, session, "DELETE", "/apis/web/v1/listens?track_id=1&unix=1", nil)
	require.NoError(t, err)
	// the path still serves a GET, so only the method is gone
	assert.Equal(t, 405, resp.StatusCode, "the route is gone")

	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/listens")
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "the feed is still readable")

	truncateTestData(t)
}

// Taking an artist off a track moved to the command line.
func TestRemoveTrackArtistIsNotInTheAPI(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// adding an artist moved to the command line as well, so no method is left
	// on this path
	for _, method := range []string{"DELETE", "PATCH"} {
		resp, err := makeAuthRequest(t, session, method, "/apis/web/v1/track/1/artists/1", strings.NewReader(`{"is_primary":true}`))
		require.NoError(t, err)
		assert.Equal(t, 404, resp.StatusCode, method+" is gone")
	}

	resp, err := http.DefaultClient.Get(host() + "/apis/web/v1/track/1/artists")
	require.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode, "the artists are still listed")

	truncateTestData(t)
}

// The routes are gone: a merge over HTTP must not move anything.
func TestMergeIsNotInTheAPI(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	for _, kind := range []string{"artist", "album", "track"} {
		resp, err := makeAuthRequest(t, session, "POST", "/apis/web/v1/"+kind+"/2/merge", strings.NewReader(`{"merge_from_id":1}`))
		require.NoError(t, err)
		assert.Equal(t, 404, resp.StatusCode, "%s: the route is gone", kind)
	}

	truncateTestData(t)
}

func TestValidateToken(t *testing.T) {
	login(t)
	getApiKey(t, session)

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

// Deleting an item moved to the command line: a delete over HTTP must not
// remove anything any more.
func TestDeleteIsNotInTheAPI(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	for _, kind := range []string{"artist", "album", "track"} {
		resp, err := makeAuthRequest(t, session, "DELETE", "/apis/web/v1/"+kind+"/1", nil)
		require.NoError(t, err)
		// the path still serves a GET, so the method is the thing that is gone
		assert.Equal(t, 405, resp.StatusCode, "%s: the route is gone", kind)

		resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/" + kind + "/1")
		require.NoError(t, err)
		assert.Equal(t, 200, resp.StatusCode, "%s: the item is still there", kind)
	}

	truncateTestData(t)
}

func TestLoginGate(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// a write with an api key: a listen, which is what is left to write here
	req, err := http.NewRequest("POST", host()+"/apis/web/v1/listens",
		strings.NewReader(`{"track_id":1,"unix":1700000000,"client":"gate test"}`))
	require.NoError(t, err)
	req.Header.Add("Authorization", "Token "+apikey)
	resp, err := http.DefaultClient.Do(req)
	assert.NoError(t, err)
	assert.Equal(t, 201, resp.StatusCode)

	req, err = http.NewRequest("GET", host()+"/apis/web/v1/artist/3", nil)
	require.NoError(t, err)
	resp, err = http.DefaultClient.Do(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	var artist models.Artist
	err = json.NewDecoder(resp.Body).Decode(&artist)
	require.NoError(t, err)
	assert.Equal(t, "ネクライトーキー", artist.Name)

	cfg.SetLoginGate(true)

	req, err = http.NewRequest("GET", host()+"/apis/web/v1/artist/3", nil)
	require.NoError(t, err)
	// req.Header.Add("Authorization", "Token "+apikey)
	resp, err = http.DefaultClient.Do(req)
	assert.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)

	req, err = http.NewRequest("GET", host()+"/apis/web/v1/artist/3", nil)
	require.NoError(t, err)
	req.Header.Add("Authorization", "Token "+apikey)
	resp, err = http.DefaultClient.Do(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	err = json.NewDecoder(resp.Body).Decode(&artist)
	require.NoError(t, err)
	assert.Equal(t, "ネクライトーキー", artist.Name)

	cfg.SetLoginGate(false)

	truncateTestData(t)
}

func TestAliasesAndSearch(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// adding an alias is a command on the server now
	require.NoError(t, engine.AddAlias(noEnv, io.Discard, "vTest", "testsha", "artist", 1, "Sayuri", false))

	// the API route for it is gone
	resp, err := makeAuthRequest(t, session, "POST", "/apis/web/v1/artist/1/aliases", strings.NewReader(`{"alias":"Nope"}`))
	require.NoError(t, err)
	require.Equal(t, 405, resp.StatusCode)

	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/artist/1/aliases")
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var actual []models.Alias
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&actual))
	require.Len(t, actual, 2)
	assert.ElementsMatch(t, []models.Alias{
		{ID: 1, Alias: "さユり", Source: "Canonical", Primary: true},
		{ID: 1, Alias: "Sayuri", Source: "Manual", Primary: false},
	}, actual)

	require.NoError(t, engine.AddAlias(noEnv, io.Discard, "vTest", "testsha", "album", 1, "Sanketsu Girl", false))

	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/album/1/aliases")
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	actual = nil
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&actual))
	require.Len(t, actual, 2)
	assert.ElementsMatch(t, []models.Alias{
		{ID: 1, Alias: "酸欠少女", Source: "Canonical", Primary: true},
		{ID: 1, Alias: "Sanketsu Girl", Source: "Manual", Primary: false},
	}, actual)

	require.NoError(t, engine.AddAlias(noEnv, io.Discard, "vTest", "testsha", "track", 1, "Tower of Flower", false))

	// choosing the display name is a command on the server now
	require.NoError(t, engine.SetPrimaryAlias(noEnv, io.Discard, "vTest", "testsha", "track", 1, "Tower of Flower"))

	resp, err = makeAuthRequest(t, session, "PATCH", "/apis/web/v1/track/1/aliases/primary", strings.NewReader(`{"alias":"x"}`))
	require.NoError(t, err)
	require.Equal(t, 404, resp.StatusCode)

	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/track/1")
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var track models.Track
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&track))
	require.Len(t, actual, 2)
	assert.Equal(t, track.Title, "Tower of Flower")

	require.NoError(t, engine.SetPrimaryAlias(noEnv, io.Discard, "vTest", "testsha", "artist", 1, "Sayuri"))

	resp, err = makeAuthRequest(t, session, "PATCH", "/apis/web/v1/artist/1/aliases/primary", strings.NewReader(`{"alias":"x"}`))
	require.NoError(t, err)
	require.Equal(t, 404, resp.StatusCode)

	// make sure searching works with aliases

	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/search?q=Sanketsu")
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var results handlers.SearchResults
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&results))
	require.Len(t, results.Albums, 1)
	assert.Equal(t, results.Albums[0].Title, "酸欠少女")

	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/search?q=Sayuri")
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	results = handlers.SearchResults{}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&results))
	require.Len(t, results.Artists, 1)
	assert.Equal(t, results.Artists[0].Name, "Sayuri") // reflects the new primary alias

	truncateTestData(t)
}

func TestStats(t *testing.T) {
	truncateTestData(t)

	// An empty library: the averages have no artists to divide by. The answer
	// used to be 200 with an empty body, because NaN cannot be encoded as JSON.
	// Not period=all_time on purpose — the answer is cached for 30 minutes and
	// the second half of this test asks for exactly that.
	for _, query := range []string{"", "?period=this_week", "?period=this_year"} {
		resp, err := http.DefaultClient.Get(host() + "/apis/web/v1/stats" + query)
		require.NoError(t, err)
		require.Equal(t, 200, resp.StatusCode)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		resp.Body.Close()
		require.NotEmpty(t, body, "an empty library is still an answer")

		var zero handlers.StatsResponse
		require.NoError(t, json.Unmarshal(body, &zero), "body: %s", body)
		assert.EqualValues(t, 0, zero.ListenCount)
		assert.EqualValues(t, 0, zero.ArtistCount)
		assert.EqualValues(t, 0, zero.TracksPerArtist)
		assert.EqualValues(t, 0, zero.AlbumsPerArtist)
	}

	t.Run("Submit Listens", doSubmitListens)

	resp, err := http.DefaultClient.Get(host() + "/apis/web/v1/stats?period=all_time")
	t.Log(resp)
	require.NoError(t, err)
	var actual handlers.StatsResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&actual))
	assert.EqualValues(t, 3, actual.ListenCount)
	assert.EqualValues(t, 3, actual.TrackCount)
	assert.EqualValues(t, 3, actual.AlbumCount)
	assert.EqualValues(t, 3, actual.ArtistCount)
	assert.EqualValues(t, 11, actual.MinutesListened)
	assert.EqualValues(t, 1, actual.AlbumsPerArtist)
	assert.EqualValues(t, 1, actual.TracksPerArtist)

}

func TestListenActivity(t *testing.T) {

	// this test fails when run a bit after midnight
	// i'll figure out a better test later

	// t.Run("Submit Listens", doSubmitListens)

	// resp, err := http.DefaultClient.Get(host() + "/apis/web/v1/listen-activity?range=3")
	// t.Log(resp)
	// require.NoError(t, err)
	// var actual []db.ListenActivityItem
	// require.NoError(t, json.NewDecoder(resp.Body).Decode(&actual))
	// t.Log(actual)
	// require.Len(t, actual, 3)
	// assert.EqualValues(t, 3, actual[2].Listens)
}

func TestAuth(t *testing.T) {
	// logs in through the form of the web interface
	s, location := loginForm(t, cfg.DefaultUsername(), cfg.DefaultPassword())
	require.Equal(t, "/", location)
	require.NotEmpty(t, s)

	var resp *http.Response

	// renaming the user is a command on the server now; the route is gone
	req, err := http.NewRequest("PATCH", host()+"/apis/web/v1/user", strings.NewReader(`{"username":"new"}`))
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{
		Name:  "raigeki_session",
		Value: s,
	})
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	// no method is left on this path, so it is not found at all
	require.Equal(t, 404, resp.StatusCode)

	require.NoError(t, engine.RenameUser(noEnv, io.Discard, "vTest", "testsha", "new"))

	// the name is changed where it is stored; the session survives because it
	// belongs to the account, not to its name
	me, err := store.GetAdminUser(context.Background())
	require.NoError(t, err)
	require.NotNil(t, me)
	require.Equal(t, "new", me.Username)
	resp, err = makeAuthRequest(t, s, "GET", "/apis/web/v1/user/apikeys", nil)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)

	// the password is changed in the web interface, which is the only place left
	// for it besides reset-password
	changePassword := func(from, to string) {
		t.Helper()
		form := url.Values{}
		form.Set("current_password", from)
		form.Set("new_password", to)
		form.Set("confirm_password", to)
		req, err := http.NewRequest("POST", host()+"/settings/password", strings.NewReader(form.Encode()))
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
	require.NoError(t, engine.RenameApiKey(noEnv, io.Discard, "vTest", "testsha", 2, "well tested"))
	// the path had only that method, so nothing answers it now
	resp, err = makeAuthRequest(t, s, "PATCH", "/apis/web/v1/user/apikeys/2", strings.NewReader(`{"label":"x"}`))
	require.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)
	resp, err = makeAuthRequest(t, s, "GET", "/apis/web/v1/user/apikeys", nil)
	require.NoError(t, err)
	var keys []models.ApiKey
	err = json.NewDecoder(resp.Body).Decode(&keys)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(keys), 2)
	require.NotNil(t, keys[1].Label)
	assert.Equal(t, "well tested", keys[1].Label)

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

	// the session is gone in the database too
	resp, err = makeAuthRequest(t, s, "GET", "/apis/web/v1/user/apikeys", nil)
	require.NoError(t, err)
	require.Equal(t, 401, resp.StatusCode)

	// the credential changes above invalidated the session the other tests
	// share, so start a fresh one
	refreshLogin(t)

	// the endpoint to create a key is gone
	resp, err = makeAuthRequest(t, s, "POST", "/apis/web/v1/user/apikeys", strings.NewReader(`{"label":"testing"}`))
	require.NoError(t, err)
	assert.Equal(t, 405, resp.StatusCode)

	// and a protected write without a session is still 401
	req, err = http.NewRequest("POST", host()+"/apis/web/v1/listens", strings.NewReader(`{"track_id":1,"unix":1700000000}`))
	require.NoError(t, err)
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)
}

// Deleting a listen happens on the server; the track's count has to go to zero.
func TestDeleteListen(t *testing.T) {
	login(t)
	getApiKey(t, session)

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
	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/track/1")
	require.NoError(t, err)
	var track models.Track
	err = json.NewDecoder(resp.Body).Decode(&track)
	require.NoError(t, err)
	assert.EqualValues(t, 0, track.ListenCount)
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

	resp := upload(t, "/artist/1/image")
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	a, err := store.GetArtist(context.Background(), db.GetArtistOpts{ID: 1})
	require.NoError(t, err)
	assert.NotEmpty(t, a.Image.Small, "the artist has an artwork")

	resp = upload(t, "/album/1/image")
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	al, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: 1})
	require.NoError(t, err)
	assert.NotEmpty(t, al.Image.Small, "the album has an artwork")

	// the API endpoint is gone
	resp, err = makeAuthRequest(t, session, "PATCH", "/apis/web/v1/artist/1/image", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	truncateTestData(t)
}

func TestSetPrimaryArtist(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// set and unset track primary artist, a command on the server now

	require.NoError(t, engine.SetPrimaryArtist(noEnv, io.Discard, "vTest", "testsha", "track", 1, 1, false))

	// the route is gone
	resp, err := makeAuthRequest(t, session, "PATCH", "/apis/web/v1/track/1/artists/1", strings.NewReader(`{"is_primary":false}`))
	require.NoError(t, err)
	assert.Equal(t, 404, resp.StatusCode)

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
	resp, err = http.DefaultClient.Do(req)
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

	// the route is gone, and with it the 500 it answered for ids it did not know
	resp, err := makeAuthRequest(t, session, "POST", "/apis/web/v1/track/1/artists", strings.NewReader(`{"artist_ids":[2]}`))
	require.NoError(t, err)
	assert.Equal(t, 405, resp.StatusCode)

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

func TestManualListen(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// happy
	unix := strconv.FormatInt(time.Now().Unix()-60, 10)
	resp, err := makeAuthRequest(t, session, "POST", "/apis/web/v1/listens", strings.NewReader(`{"track_id":1,"unix":`+unix+`}`))
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	count, _ := store.Count(`SELECT COUNT(*) FROM listens WHERE track_id = $1`, 1)
	assert.Equal(t, 2, count)

	// 400
	unix = strconv.FormatInt(time.Now().Unix()+60, 10)
	resp, err = makeAuthRequest(t, session, "POST", "/apis/web/v1/listens", strings.NewReader(`{"track_id":1,"unix":`+unix+`}`))
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestNowPlaying(t *testing.T) {
	truncateTestData(t)
	t.Run("Submit Listens", doSubmitListens)

	// no playing
	resp, err := http.DefaultClient.Get(host() + "/apis/web/v1/now-playing")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	var result handlers.NowPlayingResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	require.False(t, result.CurrentlyPlaying)

	body := `{
		"listen_type": "playing_now",
		"payload": [
			{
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
	}`

	req, err := http.NewRequest("POST", host()+"/apis/listenbrainz/1/submit-listens", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Add("Authorization", fmt.Sprintf("Token %s", apikey))
	resp, err = http.DefaultClient.Do(req)
	require.NoError(t, err)
	respBytes, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, `{"status": "ok"}`, string(respBytes))

	// yes playing
	resp, err = http.DefaultClient.Get(host() + "/apis/web/v1/now-playing")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	require.True(t, result.CurrentlyPlaying)
	require.Equal(t, "花の塔", result.Track.Title)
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
