package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gabehf/koito/internal/cfg"
	"github.com/gabehf/koito/internal/db"
	"github.com/gabehf/koito/internal/db/sqlite"
	"github.com/gabehf/koito/internal/models"
	"github.com/gabehf/koito/web"
)

var (
	setupOnce sync.Once
	handler   http.Handler
	setupErr  error
)

// handlerFor returns a handler backed by a single, seeded database. A file
// based SQLite database is used (instead of the in-memory one) because some
// queries open a second connection while a result set is still open.
func handlerFor(t *testing.T) http.Handler {
	t.Helper()
	setupOnce.Do(func() {
		dir, err := os.MkdirTemp("", "koito-web-test-*")
		if err != nil {
			setupErr = err
			return
		}
		if err := cfg.Load(func(key string) string {
			if key == cfg.CONFIG_DIR_ENV {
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
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Test Artist"})
		if err != nil {
			setupErr = err
			return
		}
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Test Album", ArtistIDs: []int32{artist.ID}})
		if err != nil {
			setupErr = err
			return
		}
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Test Track", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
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

func TestPagesRender(t *testing.T) {
	h := handlerFor(t)

	tests := []struct {
		path string
		want []string
	}{
		{"/", []string{"Your listening", "Test Artist", "Test Track", "Top artists", `class="ph disc"`}},
		{"/listens", []string{"Listens", "Test Track"}},
		{"/chart/top/artists", []string{"Top artists", "Test Artist"}},
		{"/chart/top/albums", []string{"Top albums", "Test Album"}},
		{"/chart/top/tracks", []string{"Top tracks", "Test Track"}},
		{"/rewind", []string{"Rewind"}},
		{"/artist/1", []string{"Test Artist", "listens"}},
		// albums/tracks without artwork fall back to the disc placeholder
		{"/album/1", []string{"Test Album", "Test Track", `class="ph xl disc"`}},
		{"/track/1", []string{"Test Track", "Test Artist", `class="ph xl disc"`}},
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
	if !strings.Contains(body, "Top artists") {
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
	if len(cookies) == 0 || cookies[0].Name != "koito_session" {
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
	if len(cookies) == 0 || cookies[0].Name != "koito_theme" || cookies[0].Value != "catppuccin" {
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
	for _, p := range []string{"/static/koito.css", "/static/htmx.min.js", "/static/disc.svg"} {
		if rec := get(t, h, p, nil); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: status = %d, len = %d", p, rec.Code, rec.Body.Len())
		}
	}
}
