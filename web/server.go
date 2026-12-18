// Package web renders the Raigeki UI on the server using html/template and HTMX.
//
// The UI intentionally contains no client-side build step: templates and static
// assets are embedded into the binary with go:embed, so `go build` is all that
// is needed to ship a complete install.
package web

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/httprate"
	"github.com/google/uuid"
	"github.com/thenktor/raigeki/engine/middleware"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

const (
	themeCookie  = "raigeki_theme"
	itemsPerPage = 20

	// sessionLifetime is how far a session that is used is pushed ahead. The
	// login form hands out a day; the first page load after it turns that into a
	// sliding window, so a browser that comes back regularly never has to sign in
	// again. Thirty days is what the old API middleware did, and what a reader of
	// a personal scrobbler expects.
	sessionLifetime = 30 * 24 * time.Hour
)

// themes must stay in sync with the [data-theme=...] blocks in static/raigeki.css
var themes = []string{
	"unto-others", "yuu", "varia", "midnight", "catppuccin", "autumn",
	"black", "wine", "pearl", "rosebud", "urim", "match", "lemon",
}

type Server struct {
	store db.DB
	tpl   *template.Template
}

// New builds the HTML router. It is meant to be mounted at "/" and is
// responsible for every non-API path.
func New(store db.DB) http.Handler {
	s := &Server{store: store, tpl: template.Must(template.New("raigeki").Funcs(funcs).ParseFS(templateFS, "templates/*.html"))}

	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}

	r := chi.NewRouter()
	r.Use(s.withUser)

	r.Handle("/static/*", http.StripPrefix("/static/", http.FileServer(http.FS(static))))

	// Page loads slide the session. HTMX navigation uses these same routes;
	// polling, search and actions are registered separately and do not slide it.
	r.Group(func(r chi.Router) {
		r.Use(s.withSlidingSession)
		r.Get("/", s.home)
		r.Get("/artist/{id}", s.artistPage)
		r.Get("/album/{id}", s.albumPage)
		r.Get("/track/{id}", s.trackPage)
		r.Get("/chart/top/{kind}", s.chartsPage)
		r.Get("/listens", s.listensPage)
		r.Get("/statistics", s.statisticsPage)
		r.Get("/rewind", s.rewindPage)
		r.Get("/settings", s.settingsPage)
	})

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		s.errorPage(w, r, http.StatusNotFound, "Page not found")
	})

	r.Get("/login", s.loginPage)
	if cfg.RateLimitDisabled() {
		r.Post("/login", s.loginSubmit)
	} else {
		// Ten attempts per minute, per client address (see utils.ClientIP: the
		// forwarded header behind a reverse proxy, RemoteAddr for direct peers).
		r.With(httprate.Limit(10, time.Minute, httprate.WithKeyFuncs(utils.RateLimitKey),
			httprate.WithLimitHandler(func(w http.ResponseWriter, r *http.Request) {
				s.renderStatus(w, http.StatusTooManyRequests, "login", loginPage{
					base:  s.newBase(r, "Login - Raigeki", ""),
					Error: "Too many login attempts. Please try again in a minute.",
					Next:  safeNext(r.URL.Query().Get("next")),
				})
			}),
		)).Post("/login", s.loginSubmit)
	}
	r.Post("/logout", s.logout)

	// a theme is just a UI preference, so it does not require an account
	r.Post("/settings/theme", s.setTheme)

	// HTMX fragments
	r.Get("/_/search", s.searchFragment)
	r.Get("/_/now-playing", s.nowPlayingFragment)

	// Everything private sits under one prefix, so a reverse proxy can restrict
	// or log it with a single path rule: the export, the account forms and the
	// artwork uploads. All of them need the session that requireUser checks.
	r.Group(func(r chi.Router) {
		r.Use(s.requireUser)
		r.Use(s.withPrivateNetwork)
		r.Route("/private", func(r chi.Router) {
			r.Get("/export", s.exportData)
			r.Post("/password", s.setPassword)
			r.Post("/apikeys", s.createAPIKey)
			r.Post("/apikeys/{id}/delete", s.deleteAPIKey)
			r.Post("/artist/{id}/image", s.uploadArtistImage)
			r.Post("/artist/{id}/image/reset", s.resetArtistImage)
			r.Post("/album/{id}/image", s.uploadAlbumImage)
			r.Post("/album/{id}/image/reset", s.resetAlbumImage)
		})
	})

	return r
}

// ---------------------------------------------------------------------------
// auth
// ---------------------------------------------------------------------------

// withUser resolves the session cookie (if any) and stores the user in the
// request context. When RAIGEKI_LOGIN_GATE is enabled, unauthenticated requests
// to non-public paths are redirected to the login form.
func (s *Server) withUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		// Pages are rendered per request and can contain private data (API keys,
		// listening history), so they must never end up in a cache.
		w.Header().Set("Cache-Control", "no-store")

		u := s.currentUser(r)
		if u == nil && cfg.LoginGate() && !publicPath(r.URL.Path) {
			if isHTMX(r) {
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		ctx := context.WithValue(r.Context(), middleware.UserContextKey, u)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// withSlidingSession refreshes a session on page loads only. HTMX navigation
// uses the same GET routes as a full page load; fragments and actions are
// registered outside this middleware.
func (s *Server) withSlidingSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		if middleware.GetUserFromContext(r.Context()) != nil {
			s.keepSessionAlive(w, r)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := middleware.GetUserFromContext(r.Context())
		if u == nil {
			if isHTMX(r) {
				w.Header().Set("HX-Redirect", "/login")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sessionID reads the session id out of the cookie, if the request carries one.
func sessionID(r *http.Request) (uuid.UUID, bool) {
	c, err := r.Cookie("raigeki_session")
	if err != nil || c.Value == "" {
		return uuid.UUID{}, false
	}
	sid, err := uuid.Parse(c.Value)
	if err != nil {
		return uuid.UUID{}, false
	}
	return sid, true
}

// privateAllowed reports whether the request comes from a network the reader
// controls. It asks utils.ClientIP, so "private" means the same here as it does
// for the login rate limit and the access log: a loopback, an RFC 1918 or an
// fc00::/7 address, taken from the forwarded header when the peer is a proxy.
func privateAllowed(r *http.Request) bool {
	if !cfg.PrivateGate() {
		return true
	}
	addr, err := netip.ParseAddr(utils.ClientIP(r))
	if err != nil {
		return false
	}
	return addr.IsLoopback() || addr.IsPrivate()
}

// withPrivateNetwork keeps the /private endpoints off the open internet when
// RAIGEKI_PRIVATE_GATE is on. It is the second layer: a reverse proxy can deny
// the same prefix, and this one still holds when nobody put one in front.
func (s *Server) withPrivateNetwork(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if privateAllowed(r) {
			next.ServeHTTP(w, r)
			return
		}
		logger.FromContext(r.Context()).Info().
			Msgf("web: refused %s %s from %s, RAIGEKI_PRIVATE_GATE is on",
				r.Method, r.URL.Path, utils.ClientIP(r))
		if isHTMX(r) {
			w.Header().Set("HX-Redirect", "/settings?err="+url.QueryEscape("Only from your local network"))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		s.errorPage(w, r, http.StatusForbidden, "Only from your local network")
	})
}

func (s *Server) currentUser(r *http.Request) *models.User {
	sid, ok := sessionID(r)
	if !ok {
		return nil
	}
	u, err := s.store.GetUserBySession(r.Context(), sid)
	if err != nil {
		return nil
	}
	return u
}

// keepSessionAlive pushes a session that is in use back to its full lifetime,
// in the database and in the cookie: a cookie with an Expires in it is dropped
// by the browser on that date, so refreshing only the row would still log the
// reader out. withSlidingSession calls it only on page routes, so polling
// fragments and actions never cause a write.
func (s *Server) keepSessionAlive(w http.ResponseWriter, r *http.Request) {
	sid, ok := sessionID(r)
	if !ok {
		return
	}
	expiresAt := time.Now().Add(sessionLifetime)
	if err := s.store.RefreshSession(r.Context(), sid, expiresAt); err != nil {
		logger.FromContext(r.Context()).Err(err).Msg("web: refresh session")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "raigeki_session",
		Value:    sid.String(),
		Expires:  expiresAt,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// safeNext only allows same-origin, absolute-path redirects. Anything that
// could leave the site ("//host", "/\host") falls back to the home page, so a
// crafted /login?next= link cannot be used for phishing.
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") {
		return "/"
	}
	if strings.HasPrefix(next, "//") || strings.HasPrefix(next, `/\`) {
		return "/"
	}
	if strings.ContainsAny(next, "\r\n\\") {
		return "/"
	}
	return next
}

// canEdit reports whether the request is authenticated and may modify data.
func canEdit(r *http.Request) bool {
	return middleware.GetUserFromContext(r.Context()) != nil
}

func publicPath(p string) bool {
	return p == "/login" || strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/image/")
}

// ---------------------------------------------------------------------------
// rendering
// ---------------------------------------------------------------------------

type base struct {
	Title     string
	Active    string
	User      *models.User
	Theme     string
	Themes    []themeOption
	LoginGate bool
	// PrivateAllowed says whether this request may use the /private endpoints,
	// so the forms that post there render as disabled rather than as a button
	// that answers 403.
	PrivateAllowed bool
	Loc            *time.Location
}

type themeOption struct {
	Value  string
	Active bool
}

func (s *Server) newBase(r *http.Request, title, active string) base {
	theme := cfg.DefaultTheme()
	if !validTheme(theme) {
		theme = themes[0]
	}
	if c, err := r.Cookie(themeCookie); err == nil && validTheme(c.Value) {
		theme = c.Value
	}
	opts := make([]themeOption, 0, len(themes))
	for _, t := range themes {
		opts = append(opts, themeOption{Value: t, Active: t == theme})
	}
	return base{
		Title:          title,
		Active:         active,
		User:           middleware.GetUserFromContext(r.Context()),
		Theme:          theme,
		Themes:         opts,
		LoginGate:      cfg.LoginGate(),
		PrivateAllowed: privateAllowed(r),
		Loc:            tz(r),
	}
}

func validTheme(t string) bool {
	for _, v := range themes {
		if v == t {
			return true
		}
	}
	return false
}

// render executes a full page template.
func (s *Server) render(w http.ResponseWriter, name string, data any) {
	s.renderStatus(w, http.StatusOK, name, data)
}

func (s *Server) renderStatus(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.tpl.ExecuteTemplate(&buf, name, data); err != nil {
		logger.FromContext(context.Background()).Err(err).Msgf("web: failed to render template %q", name)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

// renderPage renders a full page, or only its body when the request comes from
// HTMX (so period/page changes can swap #content without a full reload).
func (s *Server) renderPage(w http.ResponseWriter, r *http.Request, page, body string, data any) {
	if isHTMX(r) {
		s.renderFragment(w, body, data)
		return
	}
	s.render(w, page, data)
}

// renderFragment executes a partial template (HTMX response).
func (s *Server) renderFragment(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := s.tpl.ExecuteTemplate(&buf, name, data); err != nil {
		logger.FromContext(context.Background()).Err(err).Msgf("web: failed to render fragment %q", name)
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

func (s *Server) errorPage(w http.ResponseWriter, r *http.Request, status int, msg string) {
	b := s.newBase(r, "Error", "")
	s.renderStatus(w, status, "error", struct {
		base
		Status  int
		Message string
	}{b, status, msg})
}

// ---------------------------------------------------------------------------
// request helpers
// ---------------------------------------------------------------------------

func isHTMX(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true"
}

func idParam(r *http.Request, name string) (int32, bool) {
	v, err := strconv.Atoi(chi.URLParam(r, name))
	if err != nil || v <= 0 {
		return 0, false
	}
	return int32(v), true
}

// pageFromQuery parses the 1-based page number.
func pageFromQuery(r *http.Request) int {
	p, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || p < 1 {
		return 1
	}
	return p
}

// periodFromQuery returns a validated period value.
func periodFromQuery(r *http.Request) string {
	switch v := r.URL.Query().Get("period"); v {
	case "day", "week", "month", "year", "all_time":
		return v
	default:
		return "week"
	}
}

// urlWith returns the current request path with the given query overrides.
func urlWith(r *http.Request, kv ...string) string {
	q := r.URL.Query()
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "" {
			q.Del(kv[i])
			continue
		}
		q.Set(kv[i], kv[i+1])
	}
	if len(q) == 0 {
		return r.URL.Path
	}
	return r.URL.Path + "?" + q.Encode()
}

// ---------------------------------------------------------------------------
// template funcs
// ---------------------------------------------------------------------------

var funcs = template.FuncMap{
	"num": func(v any) string {
		switch n := v.(type) {
		case int64:
			return fmtNum(n)
		case int32:
			return fmtNum(int64(n))
		case int:
			return fmtNum(int64(n))
		default:
			return fmt.Sprint(v)
		}
	},
	"duration": fmtDuration,
	"date":     fmtDate,
	"datetime": fmtDateTime,
	"clock":    fmtClock,
	"ago":      fmtAgo,
	"unixDate": fmtUnixDate,
	"mins":     func(m int) string { return fmtDuration(int64(m) * 60) },
	"initial":  initial,
	// plural picks the right form of a noun for a count: one is one, everything
	// else — including zero — takes the plural.
	"plural": func(n int64, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	},
}

// initial returns the first rune of s, uppercased, for placeholder art.
func initial(s string) string {
	for _, r := range s {
		return strings.ToUpper(string(r))
	}
	return "?"
}

func fmtUnixDate(v int64, loc *time.Location) string {
	if v <= 0 {
		return "—"
	}
	return time.Unix(v, 0).In(loc).Format("Jan 2006")
}

func fmtNum(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func fmtDuration(seconds int64) string {
	if seconds <= 0 {
		return "0m"
	}
	d := time.Duration(seconds) * time.Second
	days := int64(d.Hours()) / 24
	hours := int64(d.Hours()) % 24
	mins := int64(d.Minutes()) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, mins)
	default:
		return fmt.Sprintf("%dm", mins)
	}
}

// fmtTrackLength renders the length of a single track down to the second. The
// coarse fmtDuration is for sums of listening time, where seconds are noise,
// but a track length is what the track is measured by.
func fmtTrackLength(seconds int64) string {
	if seconds <= 0 {
		return "—"
	}
	h := seconds / 3600
	m := seconds % 3600 / 60
	s := seconds % 60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

// fmtShortID shortens an identifier for display. A MusicBrainz ID is a UUID of
// 36 characters; spelled out it takes the width of a whole line in the meta
// list and nobody reads it. The first seven characters stay — enough to tell
// two of them apart at a glance — and the link carries the whole ID in its
// target and its title.
func fmtShortID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:7] + "…"
}

// shortenKey keeps the first three characters of a valid API key. Legacy keys
// below the store minimum are hidden completely: a short prefix can disclose a
// large part of a short secret, and the old fallback returned the key unchanged.
func shortenKey(key string) string {
	if key == "" {
		return ""
	}
	runes := []rune(key)
	if len(runes) < db.MinAPIKeyLength {
		return "…"
	}
	return string(runes[:3]) + "…"
}

func fmtDate(t time.Time, loc *time.Location) string {
	if t.IsZero() || t.Unix() < 0 {
		return "—"
	}
	return t.In(loc).Format("Jan 2, 2006")
}

func fmtDateTime(t time.Time, loc *time.Location) string {
	if t.IsZero() || t.Unix() < 0 {
		return "—"
	}
	return t.In(loc).Format("Jan 2, 2006 15:04")
}

// fmtClock renders the time of day in 24h format.
func fmtClock(t time.Time, loc *time.Location) string {
	if t.IsZero() || t.Unix() < 0 {
		return "—"
	}
	return t.In(loc).Format("15:04")
}

func fmtAgo(t time.Time, loc *time.Location) string {
	if t.IsZero() || t.Unix() < 0 {
		return "—"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.In(loc).Format("Jan 2, 2006")
	}
}
