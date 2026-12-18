package web_test

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/imagecache"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/memkv"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/web"
)

var (
	setupOnce sync.Once
	handler   http.Handler
	testStore *sqlite.Sqlite
	setupErr  error
)

// handlerFor returns a handler backed by a single, seeded database. A file
// based SQLite database is used (instead of the in-memory one) because some
// queries open a second connection while a result set is still open.
func handlerFor(t *testing.T) http.Handler {
	t.Helper()
	setupOnce.Do(func() {
		dir, err := os.MkdirTemp("", "raigeki-web-test-*")
		if err != nil {
			setupErr = err
			return
		}
		if err := cfg.Load(func(key string) string {
			if key == cfg.DB_DIR_ENV {
				return dir
			}
			return ""
		}, "test"); err != nil {
			setupErr = err
			return
		}

		store, err := sqlite.New()
		if err != nil {
			setupErr = err
			return
		}

		ctx := context.Background()

		user, err := store.SaveUser(ctx, db.SaveUserOpts{Username: "admin", Password: "hunter2hunter2", Role: models.UserRoleAdmin})
		if err != nil {
			setupErr = err
			return
		}
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{
			Name:          "Test Artist",
			MusicBrainzID: uuid.MustParse("11111111-1111-1111-1111-111111111111"),
		})
		if err != nil {
			setupErr = err
			return
		}
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{
			Title:             "Test Album",
			ArtistIDs:         []int32{artist.ID},
			MusicBrainzID:     uuid.MustParse("22222222-2222-2222-2222-222222222222"),
			ReleaseGroupMbzID: uuid.MustParse("44444444-4444-4444-4444-444444444444"),
		})
		if err != nil {
			setupErr = err
			return
		}
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{
			Title:          "Test Track",
			AlbumID:        album.ID,
			ArtistIDs:      []int32{artist.ID},
			RecordingMbzID: uuid.MustParse("33333333-3333-3333-3333-333333333333"),
		})
		if err != nil {
			setupErr = err
			return
		}
		for i := 0; i < 3; i++ {
			if err := store.SaveListen(ctx, db.SaveListenOpts{
				TrackID: track.ID,
				Time:    time.Now().Add(-time.Duration(i) * time.Hour),
				UserID:  user.ID,
				Client:  "test",
			}); err != nil {
				setupErr = err
				return
			}
		}
		// a batch of listens from a much older year: derives the rewind year
		// picker from the data and gives the rewind listen list two pages
		old := time.Date(2005, time.June, 15, 20, 0, 0, 0, time.UTC)
		for i := 0; i < 45; i++ {
			if err := store.SaveListen(ctx, db.SaveListenOpts{
				TrackID: track.ID,
				Time:    old.Add(time.Duration(i) * time.Minute),
				UserID:  user.ID,
				Client:  "test",
			}); err != nil {
				setupErr = err
				return
			}
		}
		testStore = store
		handler = web.New(store)
	})
	if setupErr != nil {
		t.Fatalf("setup: %v", setupErr)
	}
	return handler
}

func get(t *testing.T, h http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// Every top list numbers its entries left of the artwork.
const itemRank = `<span class="item-rank">1</span>`

// Track, listen and album rows link the artist to its page.
const artistSub = `<span class="item-sub"><a href="/artist/1">Test Artist</a></span>`

// The artist under the title of an album or track page is a link, preceded by
// the small artist icon.
const subtitleLink = `<p class="subtitle"><span class="icon-artist" aria-hidden="true"></span><a href="/artist/1">Test Artist</a></p>`

func TestPagesRender(t *testing.T) {
	h := handlerFor(t)

	tests := []struct {
		path string
		want []string
	}{
		// track and listen rows link the artist, album rows keep the plain name
		// the list headings, by their markup: the navigation carries the same words
		{"/", []string{"Your Listening", `id="recent-tracks"`, "Highlights", "<h2>Top Artists</h2>", "<h2>Recent tracks</h2>", `class="ph artist"`, `class="ph disc"`, artistSub, itemRank}},
		{"/statistics", []string{"<h1>Statistics</h1>", `<section class="stats">`, "<h2>Activity</h2>"}},
		{"/listens", []string{"Listens", "Test Track", artistSub}},
		{"/chart/top/artists", []string{"<h1>Top Artists</h1>", "Test Artist", `class="ph artist"`, itemRank}},
		{"/chart/top/albums", []string{"<h1>Top Albums</h1>", "Test Album", artistSub, itemRank}},
		{"/chart/top/tracks", []string{"<h1>Top Tracks</h1>", "Test Track", artistSub, itemRank}},
		{"/rewind", []string{"Rewind"}},
		{"/artist/1", []string{"Test Artist", "listens", `class="ph xl artist"`, `href="https://musicbrainz.org/artist/11111111-1111-1111-1111-111111111111"`, ">1111111…<", `title="11111111-1111-1111-1111-111111111111"`}},
		// albums and tracks without artwork fall back to the disc, artists to the silhouette
		{"/album/1", []string{"Test Album", "Test Track", `class="ph xl disc"`, subtitleLink,
			`href="https://musicbrainz.org/release/22222222-2222-2222-2222-222222222222"`, ">2222222…<", `title="22222222-2222-2222-2222-222222222222"`,
			`href="https://musicbrainz.org/release-group/44444444-4444-4444-4444-444444444444"`, ">4444444…<", `title="44444444-4444-4444-4444-444444444444"`,
			"MusicBrainz release group"}},
		{"/track/1", []string{"Test Track", "Test Artist", `class="ph xl disc"`, subtitleLink, `href="https://musicbrainz.org/recording/33333333-3333-3333-3333-333333333333"`, ">3333333…<", `title="33333333-3333-3333-3333-333333333333"`}},
		{"/login", []string{"Log in"}},
	}

	for _, tc := range tests {
		rec := get(t, h, tc.path, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200 (body: %s)", tc.path, rec.Code, rec.Body.String())
			continue
		}
		body := rec.Body.String()
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body does not contain %q", tc.path, want)
			}
		}
	}
}

// Exactly two blocks moved to Statistics: the totals row and the activity chart.
// The highlight cards and the last played list stay on the home page.
func TestStatisticsHoldsTotalsAndActivity(t *testing.T) {
	h := handlerFor(t)

	stats := get(t, h, "/statistics", nil).Body.String()
	for _, unwanted := range []string{"Highlights", "<h2>Top Artists</h2>"} {
		if strings.Contains(stats, unwanted) {
			t.Errorf("statistics page carries %s", unwanted)
		}
	}

	home := get(t, h, "/", nil).Body.String()
	for _, unwanted := range []string{`<section class="stats">`, "<h2>Activity</h2>"} {
		if strings.Contains(home, unwanted) {
			t.Errorf("home page still carries %s", unwanted)
		}
	}
}

// Thirty dates under thirty bars collide at every window width, so the
// stylesheet labels one column in five and keeps the room for those labels
// inside the card — the card clips whatever leaves its box.
func TestActivityChartLabels(t *testing.T) {
	h := handlerFor(t)

	body := get(t, h, "/statistics", nil).Body.String()
	bars := strings.Count(body, `class="bar-col"`)
	labels := strings.Count(body, `class="bar-label"`)
	if bars == 0 || labels != bars {
		t.Fatalf("%d bars with %d labels, want one label per bar before the stylesheet prunes them", bars, labels)
	}

	css := get(t, h, "/static/raigeki.css", nil).Body.String()
	for _, want := range []string{
		".bar-col:nth-child(3n+2) .bar-label { display: block; }",
		".bar-col:nth-child(3n+2):not(:nth-child(6n+2)) .bar-label { display: none; }",
		".bars { display: flex; align-items: flex-end; gap: 3px; height: 150px; padding: .5rem 1rem 1.7rem; }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("stylesheet is missing %q", want)
		}
	}
}

// The navigation lists the pages in the order they belong in, Statistics after
// the three that were there before it.
func TestNavOrder(t *testing.T) {
	body := get(t, handlerFor(t), "/", nil).Body.String()

	prev := -1
	for _, link := range []string{`href="/">Home</a>`, `href="/rewind">Rewind</a>`, `href="/listens">Listens</a>`, `href="/statistics">Statistics</a>`} {
		i := strings.Index(body, link)
		if i < 0 {
			t.Fatalf("navigation does not link %s", link)
		}
		if i < prev {
			t.Fatalf("navigation puts %s before the link above it", link)
		}
		prev = i
	}
}

func TestUnknownChartIs404(t *testing.T) {
	h := handlerFor(t)
	if rec := get(t, h, "/chart/top/nope", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// HTMX requests must only receive the page body, never a full document.
func TestHTMXReturnsFragment(t *testing.T) {
	h := handlerFor(t)
	rec := get(t, h, "/chart/top/artists?period=month", map[string]string{"HX-Request": "true"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<html") || strings.Contains(body, "<aside") {
		t.Fatalf("expected a fragment, got a full page:\n%s", body)
	}
	if !strings.Contains(body, "Top Artists") {
		t.Fatalf("fragment missing content")
	}
}

func TestSettingsRequiresLogin(t *testing.T) {
	h := handlerFor(t)
	rec := get(t, h, "/settings", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/login") {
		t.Fatalf("Location = %q, want /login...", loc)
	}
}

// The export is an action of the settings page. A browser gets the file, and
// the API does not offer it at all — a key is a scrobbling credential.
func TestExportIsAPageAction(t *testing.T) {
	h := handlerFor(t)

	rec := get(t, h, "/private/export", nil)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Fatalf("without a session: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	form := url.Values{"username": {"admin"}, "password": {"hunter2hunter2"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	cookies := rec.Result().Cookies()

	req = httptest.NewRequest(http.MethodGet, "/private/export", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("with a session: status = %d", rec.Code)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "raigeki_export.json") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if !strings.Contains(rec.Body.String(), `"listens"`) {
		t.Fatalf("the export has no listens")
	}
}

func TestLoginLogoutFlow(t *testing.T) {
	h := handlerFor(t)

	// wrong password
	form := url.Values{"username": {"admin"}, "password": {"wrong"}}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode())))
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("expected redirect with error, got %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// correct password
	form = url.Values{"username": {"admin"}, "password": {"hunter2hunter2"}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("login: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != "raigeki_session" {
		t.Fatalf("expected session cookie, got %v", cookies)
	}

	// settings is now reachable
	req = httptest.NewRequest(http.MethodGet, "/settings", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings: status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Signed in as") {
		t.Fatalf("settings page missing user info")
	}
}

// With RAIGEKI_PRIVATE_GATE on, the /private endpoints answer only to private
// addresses: the forms are disabled for a request from elsewhere and the POST is
// refused, while the pages themselves stay readable.
func TestPrivateGate(t *testing.T) {
	h := handlerFor(t)
	admin, err := testStore.GetAdminUser(context.Background())
	if err != nil || admin == nil {
		t.Fatalf("GetAdminUser: %v", err)
	}
	session, err := testStore.SaveSession(context.Background(), admin.ID, time.Now().Add(time.Hour), false)
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	cookie := &http.Cookie{Name: "raigeki_session", Value: session.ID.String()}

	serve := func(method, path, remote string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = remote
		req.AddCookie(cookie)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	const probeKey = "ABCdefGHIjklMNOpqrSTUvwxYZ0123456789-abcdefghij"
	if _, err := testStore.SaveApiKey(context.Background(), db.SaveApiKeyOpts{UserID: admin.ID, Key: probeKey, Label: "probe"}); err != nil {
		t.Fatalf("SaveApiKey: %v", err)
	}

	// off by default: a public address may use the endpoints
	if rec := serve(http.MethodGet, "/private/export", "203.0.113.5:4444", nil); rec.Code != http.StatusOK {
		t.Fatalf("gate off, export: status = %d", rec.Code)
	}

	cfg.SetPrivateGate(true)
	defer cfg.SetPrivateGate(false)

	// a public client is refused, and the page says why
	if rec := serve(http.MethodGet, "/private/export", "203.0.113.5:4444", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("gate on, export: status = %d, want 403", rec.Code)
	}
	settings := serve(http.MethodGet, "/settings", "203.0.113.5:4444", nil)
	body := settings.Body.String()
	if settings.Code != http.StatusOK {
		t.Fatalf("settings for a public client: status = %d", settings.Code)
	}
	for _, want := range []string{"<fieldset disabled>", "Only from your local network."} {
		if !strings.Contains(body, want) {
			t.Errorf("settings for a public client lack %q", want)
		}
	}
	if strings.Contains(body, `href="/private/export"`) {
		t.Errorf("a public client still gets the export link")
	}
	// the key value is cut to three characters: it cannot be used from here
	if !strings.Contains(body, "ABC…") {
		t.Errorf("a public client does not get the shortened key")
	}
	if strings.Contains(body, probeKey) {
		t.Errorf("a public client is sent the key in full")
	}

	// an htmx POST is redirected instead of swapped, since htmx ignores a 4xx body
	rec := serve(http.MethodPost, "/private/apikeys", "203.0.113.5:4444", map[string]string{"HX-Request": "true"})
	if rec.Code != http.StatusForbidden || !strings.HasPrefix(rec.Header().Get("HX-Redirect"), "/settings") {
		t.Fatalf("htmx post: %d %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}

	// a private client keeps the endpoints and the enabled forms
	if rec := serve(http.MethodGet, "/private/export", "10.1.2.3:4444", nil); rec.Code != http.StatusOK {
		t.Fatalf("private client, export: status = %d", rec.Code)
	}
	body = serve(http.MethodGet, "/settings", "10.1.2.3:4444", nil).Body.String()
	if strings.Contains(body, "<fieldset disabled>") {
		t.Errorf("a private client still gets a disabled fieldset")
	}
	if !strings.Contains(body, `href="/private/export"`) {
		t.Errorf("a private client has no export link")
	}
	if !strings.Contains(body, probeKey) {
		t.Errorf("a private client does not get the key in full")
	}
	if strings.Contains(body, "Only from your local network.") {
		t.Errorf("a private client is told the forms are local only")
	}
}

// A session that is in use slides to its full lifetime, in the row and in the
// cookie — a cookie with an Expires is dropped by the browser on that date, so
// refreshing only the row would still send the reader back to the form. The
// polling fragment does not refresh: the playing track polls every 20 seconds.
func TestPageLoadKeepsTheSessionAlive(t *testing.T) {
	h := handlerFor(t)
	ctx := context.Background()

	admin, err := testStore.GetAdminUser(ctx)
	if err != nil || admin == nil {
		t.Fatalf("GetAdminUser: %v", err)
	}
	session, err := testStore.SaveSession(ctx, admin.ID, time.Now().Add(time.Hour), false)
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	cookie := &http.Cookie{Name: "raigeki_session", Value: session.ID.String()}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("home: status = %d", rec.Code)
	}

	var refreshed *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "raigeki_session" {
			refreshed = c
		}
	}
	if refreshed == nil {
		t.Fatal("the page did not send the session cookie again")
	}
	if want := time.Now().Add(29 * 24 * time.Hour); refreshed.Expires.Before(want) {
		t.Fatalf("cookie expires %s, want about 30 days", refreshed.Expires)
	}

	expiresAt, err := testStore.Count(`SELECT expires_at FROM sessions WHERE id = ?`, session.ID.String())
	if err != nil {
		t.Fatalf("read the session: %v", err)
	}
	if until := time.Unix(int64(expiresAt), 0); until.Before(time.Now().Add(29 * 24 * time.Hour)) {
		t.Fatalf("the row still expires at %s", until)
	}

	// the polling fragment leaves both alone
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/_/now-playing", nil)
	req.AddCookie(cookie)
	req.Header.Set("HX-Request", "true")
	h.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == "raigeki_session" {
			t.Fatalf("a fragment refreshed the cookie to %s", c.Expires)
		}
	}
	again, err := testStore.Count(`SELECT expires_at FROM sessions WHERE id = ?`, session.ID.String())
	if err != nil {
		t.Fatalf("read the session: %v", err)
	}
	if again != expiresAt {
		t.Fatalf("a fragment moved the expiry from %d to %d", expiresAt, again)
	}
}

func TestThemeCookie(t *testing.T) {
	h := handlerFor(t)

	form := url.Values{"theme": {"catppuccin"}}
	req := httptest.NewRequest(http.MethodPost, "/settings/theme", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != "raigeki_theme" || cookies[0].Value != "catppuccin" {
		t.Fatalf("unexpected cookies: %v", cookies)
	}

	// the cookie is reflected in the rendered document
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `data-theme="catppuccin"`) {
		t.Fatalf("theme not applied to page")
	}
}

func TestStaticAssets(t *testing.T) {
	h := handlerFor(t)
	for _, p := range []string{"/static/raigeki.css", "/static/htmx.min.js", "/static/disc.svg", "/static/artist.svg"} {
		if rec := get(t, h, p, nil); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: status = %d, len = %d", p, rec.Code, rec.Body.Len())
		}
	}
}

var (
	sessionOnce sync.Once
	session     *http.Cookie
	sessionErr  error
)

// sessionCookie logs in once and reuses the session for all tests: the login
// endpoint is rate limited, so every test must not create its own session.
func sessionCookie(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	sessionOnce.Do(func() {
		session, sessionErr = doLogin(h, "admin", "hunter2hunter2", "")
	})
	if sessionErr != nil {
		t.Fatalf("login: %v", sessionErr)
	}
	return session
}

func doLogin(h http.Handler, user, password, next string) (*http.Cookie, error) {
	form := url.Values{"username": {user}, "password": {password}}
	if next != "" {
		form.Set("next", next)
	}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		return nil, fmt.Errorf("no session cookie (status %d, location %q)", rec.Code, rec.Header().Get("Location"))
	}
	return cookies[0], nil
}

func multipartImage(t *testing.T, field, filename string) (*bytes.Buffer, string) {
	t.Helper()
	img, err := os.ReadFile(filepath.Join("..", "test_assets", filename))
	if err != nil {
		t.Fatalf("reading test image: %v", err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := fw.Write(img); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	return &buf, mw.FormDataContentType()
}

func TestUploadArtistImage(t *testing.T) {
	h := handlerFor(t)
	cookie := sessionCookie(t, h)

	body, contentType := multipartImage(t, "image", "yuu.jpg")
	req := httptest.NewRequest(http.MethodPost, "/private/artist/1/image", body)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303 (body: %s)", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/artist/1?msg=") {
		t.Fatalf("Location = %q, want /artist/1?msg=...", loc)
	}

	// the page now renders a real image instead of the initial placeholder
	pageReq := httptest.NewRequest(http.MethodGet, "/artist/1", nil)
	pageReq.AddCookie(cookie)
	pageRec := httptest.NewRecorder()
	h.ServeHTTP(pageRec, pageReq)
	page := pageRec.Body.String()
	if !strings.Contains(page, `/image/`) {
		t.Fatalf("artist page has no image after upload")
	}
	// the upload form lives in a collapsed <details> at the bottom of the page
	for _, want := range []string{`<summary>Edit</summary>`, `id="drop-zone"`, `id="drop-title"`} {
		if !strings.Contains(page, want) {
			t.Errorf("artist page missing %q", want)
		}
	}
	if !strings.Contains(page, `<details class="upload-details" id="artwork"`) {
		t.Errorf("upload section is not a collapsed details element")
	}
}

func TestUploadRejectsNonImage(t *testing.T) {
	h := handlerFor(t)
	cookie := sessionCookie(t, h)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("image", "notes.txt")
	fw.Write([]byte("this is definitely not an image"))
	mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/private/album/1/image", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=") {
		t.Fatalf("Location = %q, want an err= redirect", loc)
	}
}

// Fetching user-supplied URLs was removed: only file uploads are accepted.
func TestImageURLIsRejected(t *testing.T) {
	h := handlerFor(t)
	cookie := sessionCookie(t, h)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("image_url", "http://127.0.0.1:1/cover.jpg")
	mw.Close()
	contentType := mw.FormDataContentType()
	req := httptest.NewRequest(http.MethodPost, "/private/artist/1/image", &buf)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=") {
		t.Fatalf("Location = %q, want an err= redirect", loc)
	}
}

// Resetting removes the stored artwork; with no image providers enabled in
// tests nothing new can be fetched, so the page falls back to the placeholder.
func TestResetArtistImage(t *testing.T) {
	h := handlerFor(t)
	cookie := sessionCookie(t, h)

	// make sure there is artwork to reset
	body, contentType := multipartImage(t, "image", "yuu.jpg")
	req := httptest.NewRequest(http.MethodPost, "/private/artist/1/image", body)
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("upload: status = %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/private/artist/1/image/reset", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("reset: status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/artist/1?msg=") {
		t.Fatalf("reset: Location = %q", loc)
	}

	pageReq := httptest.NewRequest(http.MethodGet, "/artist/1", nil)
	pageReq.AddCookie(cookie)
	pageRec := httptest.NewRecorder()
	h.ServeHTTP(pageRec, pageReq)
	page := pageRec.Body.String()
	if strings.Contains(page, `<img src="/image/`) {
		t.Errorf("artist page still shows an artwork image after reset")
	}
	if !strings.Contains(page, `class="ph xl artist"`) {
		t.Errorf("artist page does not fall back to the artist placeholder")
	}
}

// A crafted ?next= must not be able to send the user to another site.
func TestLoginNextIsSameOriginOnly(t *testing.T) {
	h := handlerFor(t)

	cases := map[string]string{
		"//example.com":   "/",
		`/\example.com`:   "/",
		"https://evil.io": "/",
		"":                "/",
		"/settings":       "/settings",
	}
	for next, want := range cases {
		form := url.Values{
			"username": {"admin"},
			"password": {"hunter2hunter2"},
			"next":     {next},
		}
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("next=%q: status = %d", next, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("next=%q: Location = %q, want %q", next, got, want)
		}
	}
}

func TestUploadTooLargeIsRejected(t *testing.T) {
	h := handlerFor(t)
	cookie := sessionCookie(t, h)

	huge := bytes.Repeat([]byte("a"), imagecache.MaxUploadSize+1024)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("image", "huge.jpg")
	fw.Write(huge)
	mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/private/artist/1/image", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=") {
		t.Fatalf("Location = %q, want an err= redirect", loc)
	}
}

// Changing the password must invalidate every other session, but keep the one
// that performed the change.
func TestPasswordChangeInvalidatesOtherSessions(t *testing.T) {
	h := handlerFor(t)
	cookie := sessionCookie(t, h)
	ctx := context.Background()

	admin, err := testStore.GetAdminUser(ctx)
	if err != nil || admin == nil {
		t.Fatalf("GetAdminUser: %v", err)
	}

	// a second session, e.g. from another browser
	other, err := testStore.SaveSession(ctx, admin.ID, time.Now().Add(24*time.Hour), false)
	if err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if u, err := testStore.GetUserBySession(ctx, other.ID); err != nil || u == nil {
		t.Fatalf("other session is not valid before the change: %v", err)
	}

	changePassword := func(from, to string) *httptest.ResponseRecorder {
		form := url.Values{
			"current_password": {from},
			"new_password":     {to},
			"confirm_password": {to},
		}
		req := httptest.NewRequest(http.MethodPost, "/private/password", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := changePassword("hunter2hunter2", "temporary-password-1")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("password change: status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/settings?msg=") {
		t.Fatalf("password change: Location = %q", loc)
	}

	if u, err := testStore.GetUserBySession(ctx, other.ID); err != nil || u != nil {
		t.Errorf("other session still valid after password change")
	}

	// the acting session keeps working
	settings := httptest.NewRequest(http.MethodGet, "/settings", nil)
	settings.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, settings)
	if rec.Code != http.StatusOK {
		t.Errorf("acting session invalidated: status = %d", rec.Code)
	}

	// restore the original password for the remaining tests
	if rec := changePassword("temporary-password-1", "hunter2hunter2"); rec.Code != http.StatusSeeOther {
		t.Fatalf("restoring the password failed: status = %d", rec.Code)
	}
}

// The rewind page must offer every year that has listens, not a fixed window.
func TestRewindOffersAllListenYears(t *testing.T) {
	h := handlerFor(t)
	current := strconv.Itoa(time.Now().UTC().Year())

	page := get(t, h, "/rewind", nil).Body.String()
	for _, want := range []string{current, "2005", "?year=2005"} {
		if !strings.Contains(page, want) {
			t.Errorf("rewind page does not offer %q", want)
		}
	}

	old := get(t, h, "/rewind?year=2005", nil).Body.String()
	if !strings.Contains(old, "Rewind 2005") {
		t.Error("rewind for 2005 did not render")
	}
	if !strings.Contains(old, `<span class="mono">45</span> plays`) {
		t.Error("rewind for 2005 does not mention the listens")
	}
}

// The rewind page lists the listens of the selected year and lets the user page
// through them without losing the year.
func TestRewindListenPagination(t *testing.T) {
	h := handlerFor(t)

	first := get(t, h, "/rewind?year=2005", nil).Body.String()
	if got := strings.Count(first, `<li class="listen">`); got != 40 {
		t.Errorf("page 1 lists %d rows, want 40", got)
	}
	if !strings.Contains(first, "Page 1 of 2") {
		t.Error("page 1 does not show the pager")
	}

	// the pager link has to keep the year
	if !strings.Contains(first, "/rewind?page=2&amp;year=2005") && !strings.Contains(first, "/rewind?year=2005&amp;page=2") {
		t.Error("pager link lost the year")
	}

	second := get(t, h, "/rewind?year=2005&page=2", nil).Body.String()
	if got := strings.Count(second, `<li class="listen">`); got != 5 {
		t.Errorf("page 2 lists %d rows, want 5", got)
	}
	if !strings.Contains(second, "Page 2 of 2") {
		t.Error("page 2 does not show the pager")
	}

	// first/last buttons and the jump-to-page field
	for _, want := range []string{"« First", "Last »", `type="number" name="page"`, `name="year" value="2005"`} {
		if !strings.Contains(first, want) {
			t.Errorf("pager is missing %q", want)
		}
	}
	if !strings.Contains(first, `href="/rewind?page=2&amp;year=2005"`) {
		t.Error("last-page link is missing on page 1")
	}
	// on the last page first/previous are offered and next/last are disabled
	if !strings.Contains(second, `href="/rewind?year=2005"`) {
		t.Error("first-page link is missing on page 2")
	}
	if !strings.Contains(second, `<span class="btn disabled">Last »</span>`) {
		t.Error("last page still offers a next/last link")
	}

	// HTMX only gets the page body
	fragment := get(t, h, "/rewind?year=2005&page=2", map[string]string{"HX-Request": "true"}).Body.String()
	if strings.Contains(fragment, "<html") || !strings.Contains(fragment, "Page 2 of 2") {
		t.Error("HTMX request did not return the rewind body")
	}
}

// Keep this test last: it deliberately exhausts the login rate limit budget.
func TestLoginRateLimited(t *testing.T) {
	h := handlerFor(t)

	var limited bool
	for i := 0; i < 20; i++ {
		form := url.Values{"username": {"admin"}, "password": {"wrong"}}
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			limited = true
			if !strings.Contains(rec.Body.String(), "Too many login attempts") {
				t.Errorf("429 body does not explain the limit")
			}
			break
		}
	}
	if !limited {
		t.Errorf("no 429 after 20 failed login attempts")
	}
}

// Rendered pages can contain secrets (API keys) and are per-request views, so
// they must not be cached. Static assets keep their cache-friendly headers.
func TestPagesAreNotCached(t *testing.T) {
	h := handlerFor(t)
	cookie := sessionCookie(t, h)

	for _, path := range []string{"/", "/settings", "/login"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", path, got)
		}
	}

	// static assets stay cacheable
	rec := get(t, h, "/static/raigeki.css", nil)
	if got := rec.Header().Get("Cache-Control"); got == "no-store" {
		t.Errorf("static asset must not be no-store")
	}
}

// The key stays visible in the list, so the page must not claim otherwise.
func TestSettingsDoesNotPromiseSingleReveal(t *testing.T) {
	h := handlerFor(t)
	cookie := sessionCookie(t, h)

	req := httptest.NewRequest(http.MethodGet, "/settings", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body := rec.Body.String()

	if strings.Contains(body, "will not be shown again") {
		t.Error("settings page still claims the key is shown only once")
	}
	if !strings.Contains(body, "New API key created") && !strings.Contains(body, "API keys") {
		t.Error("settings page is missing the API key section")
	}
}

// Listen rows show the date and the time of day (24h) on the right.
func TestListenRowsShowTime(t *testing.T) {
	h := handlerFor(t)

	body := get(t, h, "/listens?period=all_time", nil).Body.String()
	clock := regexp.MustCompile(`<span class="listen-clock">([01]\d|2[0-3]):[0-5]\d</span>`)
	if !clock.MatchString(body) {
		t.Error("listen rows do not show a 24h time")
	}
	date := regexp.MustCompile(`<span class="listen-date">[A-Z][a-z]{2} \d{1,2}, \d{4}</span>`)
	if !date.MatchString(body) {
		t.Error("listen rows do not show the date")
	}
}

// The playing track is the first row of the recent list, and the list asks the
// server for itself while the page is open. Nothing is special when nothing
// plays: the row is just not there.
func TestHomeShowsNowPlaying(t *testing.T) {
	h := handlerFor(t)

	if body := get(t, h, "/", nil).Body.String(); strings.Contains(body, "Listening now") {
		t.Fatal("home page shows a playing row without a playing track")
	}

	var trackID int32
	if err := testStore.QueryRow(`SELECT id FROM tracks ORDER BY id LIMIT 1`).Scan(&trackID); err != nil {
		t.Fatalf("track lookup: %v", err)
	}
	// the submit path stores the track under the user id, see catalog.NowPlaying
	memkv.Store.Set("1", trackID, time.Hour)
	t.Cleanup(func() { memkv.Store.Delete("1") })

	body := get(t, h, "/", nil).Body.String()
	want := `<a class="listen-track" href="/track/` + strconv.Itoa(int(trackID)) + `">Test Track</a>`
	if !strings.Contains(body, want) {
		t.Fatalf("recent list is missing the playing track, want %s", want)
	}
	// first row of the list: the playing row sits before every dated one
	if i, j := strings.Index(body, `now-playing-state`), strings.Index(body, `<span class="listen-clock">`); i < 0 || j < 0 || i > j {
		t.Error("the playing row is not the first row of the recent list")
	}
	// One play, one row: the fixture's newest listen belongs to this track, so
	// the listen a client sends half way through the play is hidden while the
	// play lasts — live row plus nine dated ones, not ten. Only that one is
	// hidden: every listen in the fixture is the playing track, so hiding them
	// all would leave a single row.
	if n := strings.Count(body, `<li class="listen">`); n != 10 {
		t.Errorf("the recent list holds %d rows, want the playing row on top of nine dated ones", n)
	}
	if !strings.Contains(body, `<span class="listen-date"><span class="now-playing-long">Listening </span>now</span>`) {
		t.Error("the playing row does not say Listening now where a row has its timestamp")
	}
	if !strings.Contains(body, `id="recent-tracks" hx-get="/_/now-playing"`) {
		t.Error("the recent list does not refresh itself while the page is open")
	}
	if !strings.Contains(body, `<span class="now-playing-bars" aria-hidden="true">`) {
		t.Error("the playing row has no indicator")
	}

	// the indicator is drawn by the stylesheet, in the theme's colour and off
	// when the reader asked for reduced motion
	css := get(t, h, "/static/raigeki.css", nil).Body.String()
	for _, want := range []string{"background: var(--primary)", "@keyframes now-playing-nudge", ".now-playing-bars span { animation: none; height: 70%; }", ".now-playing-long { display: none; }"} {
		if !strings.Contains(css, want) {
			t.Errorf("stylesheet is missing %q for the playing indicator", want)
		}
	}

	// the list is fetched on its own, without the page around it
	fragment := get(t, h, "/_/now-playing", map[string]string{"HX-Request": "true"}).Body.String()
	if strings.Contains(fragment, "<html") {
		t.Error("recent list answer contains a full document")
	}
	if !strings.Contains(fragment, "Test Track") {
		t.Error("recent list answer does not contain the playing track")
	}

	// playback over: the row drops out of the page and the fragment, and the
	// listen the client sent is back to being a dated row — the list still holds
	// ten rows, the live one replaced by the listen it hid
	memkv.Store.Delete("1")
	if body := get(t, h, "/", nil).Body.String(); strings.Contains(body, "Listening now") {
		t.Error("home page still shows a playing row after playback stopped")
	} else if n := strings.Count(body, `<li class="listen">`); n != 10 {
		t.Errorf("the recent list holds %d rows after playback stopped, want the listen of that play back", n)
	}
	if fragment := get(t, h, "/_/now-playing", nil).Body.String(); strings.Contains(fragment, "Listening now") {
		t.Error("recent list answer still shows a playing row after playback stopped")
	}
}

// The line under the title carries the totals next to the first listen, with
// the noun agreeing with the number — the fixture has one artist.
func TestHomeSubtitleCounts(t *testing.T) {
	body := get(t, handlerFor(t), "/", nil).Body.String()
	if !strings.Contains(body, "48 listens · 1 artist") {
		t.Error("the line under the title is missing the totals or uses the wrong number of a noun")
	}
}

// The unto-others theme is derived from an album cover: near-black green
// backgrounds, blossom mauve as primary and a muted teal accent.
func TestUntoOthersTheme(t *testing.T) {
	h := handlerFor(t)
	cookie := sessionCookie(t, h)

	// offered in the settings theme picker
	settings := httptest.NewRequest(http.MethodGet, "/settings", nil)
	settings.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, settings)
	if !strings.Contains(rec.Body.String(), `<option value="unto-others"`) {
		t.Error("settings do not offer the unto-others theme")
	}

	// defined in the stylesheet, with all variables the other themes set
	css := get(t, h, "/static/raigeki.css", nil).Body.String()
	start := strings.Index(css, `[data-theme="unto-others"]`)
	if start < 0 {
		t.Fatal("stylesheet has no unto-others block")
	}
	block := css[start : strings.Index(css[start:], "}\n")+start]
	for _, variable := range []string{"--bg:", "--bg-2:", "--bg-3:", "--fg:", "--primary:", "--primary-dim:", "--accent:", "--accent-dim:", "--error:", "--warning:", "--success:", "--info:"} {
		if !strings.Contains(block, variable) {
			t.Errorf("unto-others block is missing %s", variable)
		}
	}

	// selecting it is reflected in the rendered document
	form := url.Values{"theme": {"unto-others"}}
	req := httptest.NewRequest(http.MethodPost, "/settings/theme", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("theme switch did not set a cookie")
	}

	page := httptest.NewRequest(http.MethodGet, "/", nil)
	page.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, page)
	if !strings.Contains(rec.Body.String(), `data-theme="unto-others"`) {
		t.Error("theme is not applied to the document")
	}
}

// unto-others is the default theme and the first entry of the picker.
func TestUntoOthersIsDefault(t *testing.T) {
	h := handlerFor(t)

	// no cookie: the default theme is applied
	body := get(t, h, "/", nil).Body.String()
	if !strings.Contains(body, `data-theme="unto-others"`) {
		t.Error("default theme is not unto-others")
	}

	// and it is listed first in the settings picker
	cookie := sessionCookie(t, h)
	req := httptest.NewRequest(http.MethodGet, "/settings", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	settings := rec.Body.String()
	unto := strings.Index(settings, `<option value="unto-others"`)
	yuu := strings.Index(settings, `<option value="yuu"`)
	if unto < 0 || yuu < 0 || unto > yuu {
		t.Errorf("theme order is wrong: unto-others at %d, yuu at %d", unto, yuu)
	}
}

// The "Last played" list of an artist and an album page is paged like the chart
// pages, and an HTMX request gets the body only so the pager can swap #content.
func TestMediaLastPlayedPaging(t *testing.T) {
	h := handlerFor(t)

	for _, path := range []string{"/artist/1", "/album/1", "/track/1"} {
		body := get(t, h, path, nil).Body.String()
		if !strings.Contains(body, `<span class="pager-info">Page 1 of 3 · 48 total</span>`) {
			t.Errorf("%s: first page pager missing in %d bytes of body", path, len(body))
		}

		second := get(t, h, path+"?page=2", nil).Body.String()
		if !strings.Contains(second, `<span class="pager-info">Page 2 of 3 · 48 total</span>`) {
			t.Errorf("%s?page=2: second page pager missing", path)
		}
		if first := strings.Count(body, `<li class="listen">`); first != 20 {
			t.Errorf("%s: %d listen rows, want 20", path, first)
		}

		fragment := get(t, h, path+"?page=2", map[string]string{"HX-Request": "true"}).Body.String()
		if strings.Contains(fragment, "<html") {
			t.Errorf("%s: HTMX answer contains a full document", path)
		}
		if !strings.Contains(fragment, `<div class="page">`) {
			t.Errorf("%s: HTMX answer does not start the body", path)
		}
	}
}

// The limit of the older lists stays: the track page shows the latest listens
// without a pager.

// The header of a track page has two subtitle lines: the artist with the artist
// icon, below it the album with the disc icon. Chips would only repeat them.
func TestMediaHeaderLines(t *testing.T) {
	h := handlerFor(t)

	album := get(t, h, "/album/1", nil).Body.String()
	if strings.Contains(album, `class="chip"`) {
		t.Error("album page still shows a chip next to the linked subtitle")
	}
	if strings.Contains(album, `class="icon-disc"`) {
		t.Error("album page links to itself below its own title")
	}

	track := get(t, h, "/track/1", nil).Body.String()
	if strings.Contains(track, `class="chip"`) {
		t.Error("track page still shows chips")
	}
	albumLine := `<p class="subtitle"><span class="icon-disc" aria-hidden="true"></span><a href="/album/1">Test Album</a></p>`
	if !strings.Contains(track, albumLine) {
		t.Errorf("track page is missing the album line with the disc icon, want %s", albumLine)
	}
	if strings.Index(track, `class="icon-artist"`) > strings.Index(track, `class="icon-disc"`) {
		t.Error("the album line does not follow the artist line")
	}
}

// One alias is the canonical name, which is already the title; the chips only
// make sense from two aliases on.
func TestAliasChipsNeedMoreThanOne(t *testing.T) {
	h := handlerFor(t)

	for _, path := range []string{"/artist/1", "/album/1", "/track/1"} {
		if body := get(t, h, path, nil).Body.String(); strings.Contains(body, `class="aliases"`) {
			t.Errorf("%s: single alias rendered as chip", path)
		}
	}

	// a second alias turns the chips on
	if err := testStore.SaveArtistAliases(context.Background(), 1, []string{"Test Artist Alias"}, "MusicBrainz"); err != nil {
		t.Fatalf("SaveArtistAliases: %v", err)
	}
	body := get(t, h, "/artist/1", nil).Body.String()
	if !strings.Contains(body, `class="aliases"`) {
		t.Error("two aliases: chips are missing")
	}
	if !strings.Contains(body, `<span class="chip small" title="MusicBrainz">Test Artist Alias</span>`) {
		t.Error("the second alias is not among the chips")
	}
}

// Below the year selection the rewind offers a month filter: the whole year,
// then January to December. An unknown month falls back to the whole year.
func TestRewindMonthFilter(t *testing.T) {
	h := handlerFor(t)

	year := get(t, h, "/rewind?year=2005", nil).Body.String()
	if !strings.Contains(year, "<h1>Rewind 2005</h1>") {
		t.Error("the whole year does not carry a month in its title")
	}
	if !strings.Contains(year, `href="/rewind?year=2005&amp;month=6"`) {
		t.Error("the month filter is missing")
	}
	if n := strings.Count(year, `<a class="chip small`); n != 13 {
		t.Errorf("%d month chips, want 13 (whole year plus twelve months)", n)
	}
	if !strings.Contains(year, `<a class="chip small active" href="/rewind?year=2005">Whole year</a>`) {
		t.Error("the whole year is not the active month chip")
	}
	// switching the year keeps the month
	if !strings.Contains(year, `href="/rewind?year=2005&amp;month=6"`) {
		t.Error("year links should keep the selected month")
	}

	june := get(t, h, "/rewind?year=2005&month=6", nil).Body.String()
	if !strings.Contains(june, "<h1>Rewind June 2005</h1>") {
		t.Error("the month is missing from the title")
	}
	if !strings.Contains(june, `<span class="mono">45</span> plays`) {
		t.Error("the June listens are missing")
	}
	if !strings.Contains(june, `<a class="chip small active" href="/rewind?year=2005&amp;month=6">Jun</a>`) {
		t.Error("June is not the active month chip")
	}

	july := get(t, h, "/rewind?year=2005&month=7", nil).Body.String()
	if !strings.Contains(july, "No listens in July 2005") {
		t.Error("an empty month does not name the month")
	}

	for _, bad := range []string{"/rewind?year=2005&month=0", "/rewind?year=2005&month=13", "/rewind?year=2005&month=x"} {
		if body := get(t, h, bad, nil).Body.String(); !strings.Contains(body, "<h1>Rewind 2005</h1>") {
			t.Errorf("%s: an invalid month should fall back to the whole year", bad)
		}
	}
}

// Only the home page renamed the list; the artist, album and track pages keep
// "Last played", where it is about that one item's plays.
func TestMediaPagesKeepLastPlayedTitle(t *testing.T) {
	h := handlerFor(t)

	if body := get(t, h, "/", nil).Body.String(); strings.Contains(body, "<h2>Last played</h2>") {
		t.Error("the home page still titles the list Last played")
	}
	for _, path := range []string{"/artist/1", "/album/1", "/track/1"} {
		if body := get(t, h, path, nil).Body.String(); !strings.Contains(body, "<h2>Last played</h2>") {
			t.Errorf("%s lost the Last played title", path)
		}
	}
}
