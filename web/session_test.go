package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSlidingSession(t *testing.T) (string, *http.Cookie) {
	t.Helper()
	admin, err := testStore.GetAdminUser(context.Background())
	require.NoError(t, err)
	require.NotNil(t, admin)
	session, err := testStore.SaveSession(context.Background(), admin.ID, time.Now().Add(time.Hour), false)
	require.NoError(t, err)
	return session.ID.String(), &http.Cookie{Name: "raigeki_session", Value: session.ID.String()}
}

func setSlidingSessionExpiry(t *testing.T, id string, expiresAt time.Time) {
	t.Helper()
	require.NoError(t, testStore.Exec(`UPDATE sessions SET expires_at = ? WHERE id = ?`, expiresAt.Unix(), id))
}

func slidingSessionExpiry(t *testing.T, id string) int64 {
	t.Helper()
	value, err := testStore.Count(`SELECT expires_at FROM sessions WHERE id = ?`, id)
	require.NoError(t, err)
	return int64(value)
}

func slidingSessionCookies(rec *httptest.ResponseRecorder) []*http.Cookie {
	var cookies []*http.Cookie
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "raigeki_session" {
			cookies = append(cookies, cookie)
		}
	}
	return cookies
}

func TestHTMXPageNavigationKeepsSessionAlive(t *testing.T) {
	h := handlerFor(t)
	id, cookie := newSlidingSession(t)
	oldExpiry := time.Now().Add(time.Hour)
	setSlidingSessionExpiry(t, id, oldExpiry)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookie)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	cookies := slidingSessionCookies(rec)
	require.Len(t, cookies, 1)
	assert.Equal(t, cookie.Value, cookies[0].Value)
	assert.True(t, cookies[0].Expires.After(time.Now().Add(29*24*time.Hour)))
	assert.Greater(t, slidingSessionExpiry(t, id), oldExpiry.Unix())
}

func TestThemeChangeDoesNotSlideSession(t *testing.T) {
	h := handlerFor(t)
	id, cookie := newSlidingSession(t)
	oldExpiry := time.Now().Add(time.Hour)
	setSlidingSessionExpiry(t, id, oldExpiry)

	form := url.Values{"theme": {"catppuccin"}}
	req := httptest.NewRequest(http.MethodPost, "/settings/theme", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	require.Equal(t, http.StatusSeeOther, rec.Code)
	assert.Empty(t, slidingSessionCookies(rec))
	assert.Equal(t, oldExpiry.Unix(), slidingSessionExpiry(t, id))
}

func TestLogoutSendsOnlyTheDeletionCookie(t *testing.T) {
	h := handlerFor(t)
	id, cookie := newSlidingSession(t)

	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	require.Equal(t, http.StatusSeeOther, rec.Code)
	cookies := slidingSessionCookies(rec)
	require.Len(t, cookies, 1)
	assert.Empty(t, cookies[0].Value)
	assert.Negative(t, cookies[0].MaxAge)
	count, err := testStore.Count(`SELECT COUNT(*) FROM sessions WHERE id = ?`, id)
	require.NoError(t, err)
	assert.Zero(t, count)
}
