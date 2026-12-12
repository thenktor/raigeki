package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/rs/zerolog"
	"github.com/thenktor/raigeki/engine/middleware"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/importer"
	"github.com/thenktor/raigeki/internal/logger"
	mbz "github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/metasrc"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
)

func initLogger(getenv func(string) string, version, commit string, w io.Writer) (*zerolog.Logger, context.Context, error) {
	if err := cfg.Load(getenv, version); err != nil {
		return nil, nil, fmt.Errorf("failed to load configuration: %w", err)
	}

	l := logger.Get()

	if cfg.StructuredLogging() {
		l.Debug().Msg("Engine: Enabling structured logging")
		*l = l.Output(w)
	} else {
		l.Debug().Msg("Engine: Enabling console logging")
		*l = l.Output(zerolog.ConsoleWriter{
			Out:        w,
			TimeFormat: time.RFC3339,
			FormatMessage: func(i any) string {
				return fmt.Sprintf("\u001b[30;1m>\u001b[0m %s |", i)
			},
		})
	}

	ctx := logger.NewContext(l)
	l.Info().Msg(VersionLine(version, commit))
	return l, ctx, nil
}

// VersionLine is how Raigeki identifies itself in the log and for
// `raigeki version`: the version, plus the commit when it adds information.
func VersionLine(version, commit string) string {
	if commit != "" && commit != version {
		return fmt.Sprintf("Raigeki %s (%s)", version, commit)
	}
	return fmt.Sprintf("Raigeki %s", version)
}

// connectDB opens the database once and fails when it cannot. A command has no
// business waiting: a wrong RAIGEKI_DB_DIR should say so instead of retrying until
// somebody gives up. The server uses connectDBRetry.
func connectDB(l *zerolog.Logger) (db.DB, error) {
	return openDB(l)
}

// connectDBRetry keeps trying, for the server: a database that is not there yet —
// a mount that comes up after the process, a copy in progress — must not turn into
// a restart loop.
func connectDBRetry(l *zerolog.Logger, quit <-chan os.Signal) (db.DB, error) {
	return retryConnect(l, quit, dbRetryDelay, func() (db.DB, error) { return openDB(l) })
}

// dbRetryDelay is how long the server waits between two attempts.
const dbRetryDelay = 5 * time.Second

// retryConnect is connectDBRetry with the attempt as a parameter, so a test can
// hand in a failure instead of manufacturing a database that will not open.
func retryConnect(l *zerolog.Logger, quit <-chan os.Signal, delay time.Duration, open func() (db.DB, error)) (db.DB, error) {
	s, err := open()
	for err != nil {
		if !retryableDBError(err) {
			return nil, err
		}
		l.Error().Err(err).Msgf("Engine: Failed to connect to database; retrying in %s", delay)
		select {
		case <-time.After(delay):
			s, err = open()
		case <-quit:
			return nil, fmt.Errorf("Engine: stopped while waiting for the database: %w", err)
		}
	}
	return s, nil
}

// retryableDBError tells a failure a wait may cure from one that will still be
// there in five seconds. The owner of a file does not change while the process
// runs, so waiting for it only fills the log and ignores a shutdown signal.
func retryableDBError(err error) bool {
	return !errors.Is(err, sqlite.ErrWrongOwner)
}

// openDB opens the database and puts the directory into the error: "unable to open
// database file" alone does not tell which directory was meant.
func openDB(l *zerolog.Logger) (db.DB, error) {
	l.Debug().Msg("Engine: Initializing database connection")
	l.Info().Msg("Engine: Using SQLite database driver")
	s, err := sqlite.New()
	if err != nil {
		return nil, fmt.Errorf("%w (database directory: %s, see %s)", err, cfg.DBDir(), cfg.DB_DIR_ENV)
	}
	l.Info().Msg("Engine: Database connection established")
	return s, nil
}

// listenCountCheckInterval is how often the listen counters are compared with the
// listens table. The check is two aggregates (sub-millisecond on 500k listens), so
// hourly is cheap; a difference means a bug and is repaired.
const listenCountCheckInterval = time.Hour

func Run(
	getenv func(string) string,
	w io.Writer,
	version string,
	commit string,
) error {
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(quit)
	return run(getenv, w, version, commit, quit)
}

// shutdownGrace is how long the HTTP server may take to finish open requests after
// a shutdown signal.
const shutdownGrace = 10 * time.Second

// run is Run with the quit channel as a parameter, so a test can shut the engine
// down without sending a signal to the test process.
func run(
	getenv func(string) string,
	w io.Writer,
	version string,
	commit string,
	quit <-chan os.Signal,
) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		log.Fatalf("Engine: %v", err)
	}
	// The background tasks run with a context that is canceled on shutdown, so
	// they stop instead of firing requests into queues that Shutdown() has
	// already stopped.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	l.Debug().Msg("Engine: Starting application initialization")

	l.Debug().Msgf("Engine: Checking database directory: %s", cfg.DBDir())
	_, err = os.Stat(cfg.DBDir())
	if err != nil {
		l.Info().Msgf("Engine: Creating database directory: %s", cfg.DBDir())
		err = os.MkdirAll(cfg.DBDir(), 0744)
		if err != nil {
			l.Fatal().Err(err).Msg("Engine: Failed to create database directory")
			return err
		}
	}
	f, err := os.CreateTemp(cfg.DBDir(), ".raigeki_perm_check_*")
	if err != nil {
		l.Fatal().Err(err).Msg("Engine: Database directory is not writable")
		return err
	}
	f.Close()
	os.Remove(f.Name())
	l.Info().Msgf("Engine: Using database directory: %s", cfg.DBDir())

	store, err := connectDBRetry(l, quit)
	if err != nil {
		l.Fatal().Err(err).Msg("Engine: Cannot open the database")
		return err
	}
	defer store.Close(ctx)

	// After the database: a start that refuses the database has no business
	// leaving a directory behind.
	l.Debug().Msgf("Engine: Checking import directory: %s", path.Join(cfg.DBDir(), "import"))
	_, err = os.Stat(path.Join(cfg.DBDir(), "import"))
	if err != nil {
		l.Info().Msgf("Engine: Creating import directory: %s", path.Join(cfg.DBDir(), "import"))
		err = os.Mkdir(path.Join(cfg.DBDir(), "import"), 0744)
		if err != nil {
			l.Fatal().Err(err).Msg("Engine: Failed to create import directory")
			return err
		}
	}

	l.Debug().Msg("Engine: Checking for default user")
	userCount, _ := store.CountUsers(ctx)
	if userCount < 1 {
		l.Info().Msg("Engine: Creating default user")
		user, err := store.SaveUser(ctx, db.SaveUserOpts{
			Username: cfg.DefaultUsername(),
			Password: cfg.DefaultPassword(),
			Role:     models.UserRoleAdmin,
		})
		if err != nil {
			l.Fatal().Err(err).Msg("Engine: Failed to save default user in database")
		}
		apikey, err := utils.GenerateRandomString(48)
		if err != nil {
			l.Fatal().Err(err).Msg("Engine: Failed to generate default API key")
		}
		label := "Default"
		_, err = store.SaveApiKey(ctx, db.SaveApiKeyOpts{
			Key:    apikey,
			UserID: user.ID,
			Label:  label,
		})
		if err != nil {
			l.Fatal().Err(err).Msg("Engine: Failed to save default API key in database")
		}
		l.Info().Msgf("Engine: Default user created. Login: %s : %s", cfg.DefaultUsername(), cfg.DefaultPassword())
	}

	if cfg.ForceTZ() != nil {
		l.Debug().Msgf("Engine: Forcing the use of timezone '%s'", cfg.ForceTZ().String())
	}

	l.Debug().Msg("Engine: Initializing MusicBrainz client")
	var mbzC mbz.MusicBrainzCaller
	if !cfg.MusicBrainzDisabled() {
		mbzC = mbz.NewMusicBrainzClient()
		l.Info().Msg("Engine: MusicBrainz client initialized")
	} else {
		mbzC = &mbz.MbzErrorCaller{}
		l.Warn().Msg("Engine: MusicBrainz client disabled")
	}

	if cfg.SubsonicEnabled() {
		l.Debug().Msg("Engine: Checking Subsonic configuration")
		pingURL := cfg.SubsonicUrl() + "/rest/ping.view?" + cfg.SubsonicParams() + "&f=json&v=1&c=raigeki"

		resp, err := http.Get(pingURL)
		if err != nil {
			l.Fatal().Err(err).Msg("Engine: Failed to contact Subsonic server! Ensure the provided URL is correct")
		} else {
			defer resp.Body.Close()

			var result struct {
				Response struct {
					Status string `json:"status"`
				} `json:"subsonic-response"`
			}

			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				l.Fatal().Err(err).Msg("Engine: Failed to parse Subsonic response")
			} else if result.Response.Status != "ok" {
				l.Fatal().Msg("Engine: Provided Subsonic credentials are invalid")
			} else {
				l.Info().Msg("Engine: Subsonic credentials validated successfully")
			}
		}
	}

	l.Debug().Msg("Engine: Initializing image sources")
	metasrc.Initialize(metasrc.Options{
		UserAgent:      cfg.UserAgent(),
		EnableCAA:      !cfg.CoverArtArchiveDisabled(),
		EnableDeezer:   !cfg.DeezerDisabled(),
		EnableSubsonic: cfg.SubsonicEnabled(),
		EnableLastFM:   cfg.LastFMApiKey() != "",
	})
	artwork, durations := describeSources(sources{
		subsonic:        cfg.SubsonicEnabled(),
		coverArtArchive: !cfg.CoverArtArchiveDisabled(),
		deezer:          !cfg.DeezerDisabled(),
		lastfm:          cfg.LastFMApiKey() != "",
		musicBrainz:     !cfg.MusicBrainzDisabled(),
	})
	l.Info().Strs("artwork", artwork).Strs("durations", durations).Msg("Engine: Sources initialized")

	if len(cfg.AllowedOrigins()) == 0 || cfg.AllowedOrigins()[0] == "" {
		l.Info().Msgf("Engine: Using default CORS policy")
	} else {
		l.Info().Msgf("Engine: CORS policy: Allowing origins: %v", cfg.AllowedOrigins())
	}

	if cfg.LbzRelayEnabled() && cfg.LbzRelayToken() == "" {
		l.Warn().Msg("You have enabled ListenBrainz relay, but " + cfg.LBZ_RELAY_TOKEN_ENV + " is not set. Double check your configuration!")
	}

	l.Debug().Msg("Engine: Setting up HTTP server")

	var ready atomic.Bool
	mux := chi.NewRouter()
	mux.Use(middleware.WithRequestID)
	mux.Use(middleware.Logger(l))
	mux.Use(chimiddleware.Recoverer)
	mux.Use(chimiddleware.RealIP)
	bindRoutes(mux, &ready, store, mbzC)

	httpServer := &http.Server{
		Addr:    cfg.ListenAddr(),
		Handler: mux,
	}

	go func() {
		ready.Store(true)
		l.Info().Msgf("Engine: Listening on %s", cfg.ListenAddr())
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			l.Fatal().Err(err).Msg("Engine: Error when running ListenAndServe")
		}
	}()

	l.Info().Msg("Engine: Beginning startup tasks...")

	l.Debug().Msg("Engine: Checking import configuration")
	if !cfg.SkipImport() {
		safeGo(l, "importer", func() {
			RunImporter(ctx, store, mbzC)
		})
	}

	l.Info().Msg("Engine: Pruning orphaned images")
	safeGo(l, "prune-orphaned-images", func() {
		catalog.PruneOrphanedImages(ctx, store)
	})
	l.Info().Msg("Engine: Checking image cache migration status")
	safeGo(l, "migrate-image-cache", func() {
		catalog.MigrateImageCache(ctx, store)
	})
	l.Info().Msg("Engine: Running duration backfill task")
	safeGo(l, "backfill-track-durations", func() {
		// the sibling backfills report their error; a failed pass must not be the one
		// that returns it into nothing
		if err := catalog.BackfillTrackDurations(ctx, store, mbzC); err != nil {
			l.Err(err).Msg("Engine: Duration backfill failed")
		}
	})
	if !cfg.MusicBrainzDisabled() {
		l.Info().Msg("Engine: Resolving missing release groups")
		safeGo(l, "backfill-release-groups", func() {
			if err := catalog.BackfillReleaseGroupIDs(ctx, store, mbzC); err != nil {
				l.Err(err).Msg("Engine: Release group backfill failed")
			}
		})
	}
	l.Info().Msg("Engine: Validating the listen counters")
	safeGo(l, "validate-listen-counts", func() {
		if err := catalog.ValidateListenCounts(ctx, store); err != nil {
			l.Err(err).Msg("Engine: Listen count validation failed")
		}
		ticker := time.NewTicker(listenCountCheckInterval)
		defer ticker.Stop()
		for {
			// the ticker alone would run forever, the context ends it on shutdown
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := catalog.ValidateListenCounts(ctx, store); err != nil {
					l.Err(err).Msg("Engine: Listen count validation failed")
				}
			}
		}
	})
	l.Info().Msg("Engine: Attempting to fetch missing artist images")
	safeGo(l, "fetch-artist-images", func() {
		catalog.FetchMissingArtistImages(ctx, store)
	})
	l.Info().Msg("Engine: Attempting to fetch missing album images")
	safeGo(l, "fetch-album-images", func() {
		catalog.FetchMissingAlbumImages(ctx, store)
	})

	l.Info().Msg("Engine: Initialization finished")
	<-quit
	l.Info().Msg("Engine: Received server shutdown notice")
	cancel()

	// The HTTP shutdown must not derive from the canceled background context, or
	// it would return immediately with a context error instead of draining.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer shutdownCancel()
	l.Info().Msg("Engine: Waiting for all processes to finish")
	mbzC.Shutdown()
	metasrc.Shutdown()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		l.Fatal().Err(err).Msg("Engine: Error during server shutdown")
		return err
	}
	l.Info().Msg("Engine: Shutdown successful")
	return nil
}

// safeGo runs a startup task in the background and turns a panic into a log
// entry. A panic in a plain goroutine terminates the whole process, which would
// turn a single bad data set into a restart loop.
func safeGo(l *zerolog.Logger, task string, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				l.Error().Interface("panic", r).Str("task", task).Msg("Engine: Background task panicked")
			}
		}()
		fn()
	}()
}

// RunImporter takes the engine's context, which also carries the logger: on
// shutdown it is canceled, and the backfill it runs at the end must see that.
func RunImporter(ctx context.Context, store db.DB, mbzc mbz.MusicBrainzCaller) {
	l := logger.FromContext(ctx)
	l.Debug().Msg("Importer: Checking for import files...")
	files, err := os.ReadDir(path.Join(cfg.DBDir(), "import"))
	if err != nil {
		l.Err(err).Msg("Importer: Failed to read files from import dir")
	}
	if len(files) > 0 {
		l.Info().Msg("Importer: Files found in import directory. Attempting to import...")
	} else {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			// The value alone ("nil pointer dereference") says nothing about
			// where it happened; the stack is the only useful part.
			l.Error().Interface("recover", r).Str("stack", string(debug.Stack())).
				Msg("Importer: Panic when importing files")
		}
	}()
	for _, file := range files {
		if file.IsDir() {
			continue
		}
		if strings.Contains(file.Name(), "Streaming_History_Audio") {
			l.Info().Msgf("Importer: Import file %s detecting as being Spotify export", file.Name())
			err := importer.ImportSpotifyFile(ctx, store, mbzc, file.Name())
			if err != nil {
				l.Err(err).Msgf("Importer: Failed to import file: %s", file.Name())
			}
		} else if strings.Contains(file.Name(), "maloja") {
			l.Info().Msgf("Importer: Import file %s detecting as being Maloja export", file.Name())
			err := importer.ImportMalojaFile(ctx, store, mbzc, file.Name())
			if err != nil {
				l.Err(err).Msgf("Importer: Failed to import file: %s", file.Name())
			}
		} else if strings.Contains(file.Name(), "recenttracks") {
			l.Info().Msgf("Importer: Import file %s detecting as being ghan.nl LastFM export", file.Name())
			err := importer.ImportLastFMFile(ctx, store, mbzc, file.Name())
			if err != nil {
				l.Err(err).Msgf("Importer: Failed to import file: %s", file.Name())
			}
		} else if strings.Contains(file.Name(), "listenbrainz") {
			l.Info().Msgf("Importer: Import file %s detecting as being ListenBrainz export", file.Name())
			err := importer.ImportListenBrainzExport(ctx, store, mbzc, file.Name())
			if err != nil {
				l.Err(err).Msgf("Importer: Failed to import file: %s", file.Name())
			}
		} else if strings.Contains(file.Name(), "raigeki") || strings.Contains(file.Name(), "koito") {
			// files exported by the previous name still have "koito" in the name
			l.Info().Msgf("Importer: Import file %s detecting as being Raigeki export", file.Name())
			err := importer.ImportRaigekiFile(ctx, store, file.Name())
			if err != nil {
				l.Err(err).Msgf("Importer: Failed to import file: %s", file.Name())
			}
		} else {
			l.Warn().Msgf("Importer: File %s not recognized as a valid import file; make sure it is valid and named correctly", file.Name())
		}
	}

	// Importers skip the per-listen duration lookup to save one MusicBrainz
	// request per track; fill the gaps afterwards in a single pass.
	l.Info().Msg("Importer: Filling in missing track durations")
	if err := catalog.BackfillTrackDurations(ctx, store, mbzc); err != nil {
		l.Err(err).Msg("Importer: Failed to backfill track durations")
	}
}

// sources says which providers the configuration enabled.
type sources struct {
	subsonic, coverArtArchive, deezer, lastfm, musicBrainz bool
}

// describeSources names what artwork and durations are taken from. The same client
// answers both, but not the same set of providers, and "why does it not ask my
// server" is the first question when a duration stays empty — so the answer is
// visible at startup instead of buried in the configuration.
func describeSources(s sources) (artwork, durations []string) {
	if s.subsonic {
		artwork = append(artwork, "subsonic")
	}
	if s.coverArtArchive {
		artwork = append(artwork, "coverartarchive")
	}
	if s.deezer {
		artwork = append(artwork, "deezer")
	}
	if s.lastfm {
		artwork = append(artwork, "lastfm")
	}

	if s.subsonic {
		durations = append(durations, "subsonic")
	}
	if s.musicBrainz {
		durations = append(durations, "musicbrainz")
	}
	if len(durations) == 0 {
		durations = append(durations, "none")
	}
	return artwork, durations
}
