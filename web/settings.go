package web

import (
	"bytes"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/engine/middleware"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/export"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
	"golang.org/x/crypto/bcrypt"
)

type settingsPage struct {
	base
	Keys      []models.ApiKey
	NewKey    string
	Timezone  string
	Message   string
	Error     string
	IsAdmin   bool
	ImportDir string
}

// keysForDisplay cuts the value of the keys down when the request may not use
// them: a client outside the private networks cannot create, delete or use a
// key, and it has no business reading one in full. The label, the id and the
// date stay, because the list is still the honest picture of what exists.
func keysForDisplay(r *http.Request, keys []models.ApiKey) []models.ApiKey {
	if privateAllowed(r) {
		return keys
	}
	out := make([]models.ApiKey, len(keys))
	copy(out, keys)
	for i := range out {
		out[i].Key = shortenKey(out[i].Key)
	}
	return out
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		http.Redirect(w, r, "/login?next="+url.QueryEscape("/settings"), http.StatusSeeOther)
		return
	}

	page := settingsPage{
		base:      s.newBase(r, "Settings - Raigeki", "settings"),
		Message:   r.URL.Query().Get("msg"),
		Error:     r.URL.Query().Get("err"),
		IsAdmin:   user.Role == models.UserRoleAdmin,
		Timezone:  tz(r).String(),
		ImportDir: path.Join(cfg.DBDir(), "import"),
	}
	keys, err := s.store.GetApiKeysByUserID(ctx, user.ID)
	if err != nil {
		l.Err(err).Msg("web: get api keys")
	}
	page.Keys = keysForDisplay(r, keys)

	s.render(w, "settings", page)
}

// exportData hands out the library in the format the importer reads. It is an
// action of the settings page, not an endpoint of the API: the browser has the
// session, and nothing outside the account needs the file.
func (s *Server) exportData(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := middleware.GetUserFromContext(ctx)

	// ExportData writes as it reads. Buffer it so a failed export cannot leave a
	// partial download with an implicit 200 response behind.
	var buf bytes.Buffer
	if err := export.ExportData(ctx, user, s.store, &buf); err != nil {
		logger.FromContext(ctx).Err(err).Msg("web: export")
		http.Error(w, "failed to create export file", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="raigeki_export.json"`)
	if _, err := buf.WriteTo(w); err != nil {
		logger.FromContext(ctx).Err(err).Msg("web: write export")
	}
}

// ---------------------------------------------------------------------------
// login / logout
// ---------------------------------------------------------------------------

type loginPage struct {
	base
	Next  string
	Error string
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if s.currentUser(r) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.renderStatus(w, http.StatusOK, "login", loginPage{
		base:  s.newBase(r, "Login - Raigeki", ""),
		Next:  safeNext(r.URL.Query().Get("next")),
		Error: r.URL.Query().Get("err"),
	})
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)

	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/login?err=Invalid+form", http.StatusSeeOther)
		return
	}
	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	next := safeNext(r.PostFormValue("next"))

	user, err := s.store.GetUserByUsername(ctx, username)
	if err != nil {
		l.Err(err).Msg("web: login: get user")
		http.Redirect(w, r, "/login?err=Login+failed", http.StatusSeeOther)
		return
	}
	if user == nil || bcrypt.CompareHashAndPassword(user.Password, []byte(password)) != nil {
		http.Redirect(w, r, "/login?err=Invalid+credentials&next="+url.QueryEscape(next), http.StatusSeeOther)
		return
	}

	// A day here, and the first page load pushes it to sessionLifetime (30 days)
	// — a "remember me" switch would change nothing, the session slides anyway.
	expiresAt := time.Now().Add(24 * time.Hour)
	session, err := s.store.SaveSession(ctx, user.ID, expiresAt, false)
	if err != nil {
		l.Err(err).Msg("web: login: save session")
		http.Redirect(w, r, "/login?err=Login+failed", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "raigeki_session",
		Value:    session.ID.String(),
		Expires:  expiresAt,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("raigeki_session"); err == nil {
		if sid, err := uuid.Parse(c.Value); err == nil {
			_ = s.store.DeleteSession(r.Context(), sid)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "raigeki_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// ---------------------------------------------------------------------------
// actions
// ---------------------------------------------------------------------------

func (s *Server) setTheme(w http.ResponseWriter, r *http.Request) {
	theme := r.PostFormValue("theme")
	if !validTheme(theme) {
		theme = "yuu"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     themeCookie,
		Value:    theme,
		Path:     "/",
		MaxAge:   365 * 24 * 60 * 60,
		SameSite: http.SameSiteLaxMode,
	})
	redirectBack(w, r, "/settings")
}

func (s *Server) setPassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	user := middleware.GetUserFromContext(ctx)

	currentPw := r.PostFormValue("current_password")
	newPw := r.PostFormValue("new_password")
	confirm := r.PostFormValue("confirm_password")

	if newPw == "" || newPw != confirm {
		redirectWith(w, r, "/settings", "err", "New passwords do not match")
		return
	}
	if bcrypt.CompareHashAndPassword(user.Password, []byte(currentPw)) != nil {
		redirectWith(w, r, "/settings", "err", "Current password is incorrect")
		return
	}
	if err := s.store.UpdateUser(ctx, db.UpdateUserOpts{ID: user.ID, Password: newPw}); err != nil {
		l.Err(err).Msg("web: update password")
		redirectWith(w, r, "/settings", "err", "Could not update password: "+err.Error())
		return
	}

	// Invalidate every other session so a stolen cookie stops working; the
	// session that performed the change stays valid.
	var current uuid.UUID
	if c, err := r.Cookie("raigeki_session"); err == nil {
		if sid, err := uuid.Parse(c.Value); err == nil {
			current = sid
		}
	}
	if err := s.store.DeleteUserSessions(ctx, user.ID, current); err != nil {
		l.Err(err).Msg("web: delete other sessions after password change")
		redirectWith(w, r, "/settings", "msg", "Password updated, but other sessions could not be signed out")
		return
	}
	redirectWith(w, r, "/settings", "msg", "Password updated. Other sessions were signed out.")
}

func (s *Server) createAPIKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	user := middleware.GetUserFromContext(ctx)

	label := strings.TrimSpace(r.PostFormValue("label"))
	if label == "" {
		label = "API key"
	}
	key, err := utils.GenerateRandomString(48)
	if err != nil {
		l.Err(err).Msg("web: generate api key")
		http.Error(w, "could not generate key", http.StatusInternalServerError)
		return
	}
	if _, err := s.store.SaveApiKey(ctx, db.SaveApiKeyOpts{UserID: user.ID, Key: key, Label: label}); err != nil {
		l.Err(err).Msg("web: save api key")
		http.Error(w, "could not save key", http.StatusInternalServerError)
		return
	}
	keys, _ := s.store.GetApiKeysByUserID(ctx, user.ID)
	s.renderFragment(w, "apiKeyList", settingsPage{
		base:   s.newBase(r, "", "settings"),
		Keys:   keysForDisplay(r, keys),
		NewKey: key,
	})
}

func (s *Server) deleteAPIKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	user := middleware.GetUserFromContext(ctx)

	id, ok := idParam(r, "id")
	if !ok {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	// only allow deleting your own keys
	keys, err := s.store.GetApiKeysByUserID(ctx, user.ID)
	if err != nil {
		http.Error(w, "failed to load keys", http.StatusInternalServerError)
		return
	}
	found := false
	for _, k := range keys {
		if k.ID == id {
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err := s.store.DeleteApiKey(ctx, id); err != nil {
		l.Err(err).Msg("web: delete api key")
		http.Error(w, "failed to delete key", http.StatusInternalServerError)
		return
	}
	keys, _ = s.store.GetApiKeysByUserID(ctx, user.ID)
	s.renderFragment(w, "apiKeyList", settingsPage{base: s.newBase(r, "", "settings"), Keys: keysForDisplay(r, keys)})
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func redirectBack(w http.ResponseWriter, r *http.Request, fallback string) {
	ref := r.Header.Get("Referer")
	if ref != "" {
		if u, err := url.Parse(ref); err == nil && u.Path != "" {
			http.Redirect(w, r, u.RequestURI(), http.StatusSeeOther)
			return
		}
	}
	http.Redirect(w, r, fallback, http.StatusSeeOther)
}

func redirectWith(w http.ResponseWriter, r *http.Request, path, key, msg string) {
	q := url.Values{}
	q.Set(key, msg)
	http.Redirect(w, r, path+"?"+q.Encode(), http.StatusSeeOther)
}
