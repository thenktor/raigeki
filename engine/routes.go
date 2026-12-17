package engine

import (
	"net/http"
	"sync/atomic"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/thenktor/raigeki/engine/handlers"
	"github.com/thenktor/raigeki/engine/middleware"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	mbz "github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/web"
)

func bindRoutes(
	r *chi.Mux,
	ready *atomic.Bool,
	db db.DB,
	mbz mbz.MusicBrainzCaller,
) {
	if !(len(cfg.AllowedOrigins()) == 0) && !(cfg.AllowedOrigins()[0] == "") {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins: cfg.AllowedOrigins(),
			AllowedMethods: []string{"GET", "OPTIONS", "HEAD"},
		}))
	}
	r.Use(chimiddleware.GetHead)

	r.With(chimiddleware.RequestSize(5<<20)).
		Get("/image/{image_id}/{filename}", handlers.ImageHandler(db))

	r.Route("/apis/web/v1", func(r chi.Router) {
		// The only thing left under /apis/web: a monitor asks whether the
		// instance is up. Everything it used to read is rendered by the web
		// interface, which owns the store; nothing outside needs a second copy.
		r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
			if !ready.Load() {
				http.Error(w, "not ready", http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusOK)
		})
	})

	r.Route("/apis/listenbrainz/1", func(r chi.Router) {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins: []string{"*"},
			AllowedHeaders: []string{"Content-Type", "Authorization"},
		}))

		r.With(middleware.Authenticate(db, middleware.AuthModeAPIKey)).
			Post("/submit-listens", handlers.LbzSubmitListenHandler(db, mbz))
		r.With(middleware.Authenticate(db, middleware.AuthModeAPIKey)).
			Get("/validate-token", handlers.LbzValidateTokenHandler())
	})

	// serve the server-rendered UI
	r.Mount("/", web.New(db))
}
