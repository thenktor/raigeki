package cfg

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// defaultBaseUrl        = "http://127.0.0.1"
	defaultListenPort     = 4110
	defaultMusicBrainzUrl = "https://musicbrainz.org"
	// defaultMusicBrainzRateLimit is half of what MusicBrainz asks clients not to
	// exceed. Measured against the real server, 0.9 requests per second still
	// earned 503s: it declines everything from an IP once the average crosses
	// one per second, and the retries of a declined request count as well.
	defaultMusicBrainzRateLimit = 0.5
	// minMusicBrainzRateLimit is the slowest rate that is still accepted.
	minMusicBrainzRateLimit = 0.1
	// defaultSubsonicRateLimit is what a music server is asked for without a
	// configured value: it is the instance owner's own machine, not a public
	// service, and the queue is shared by artwork and durations.
	defaultSubsonicRateLimit = 25
	// minSubsonicRateLimit is the slowest rate that is still accepted.
	minSubsonicRateLimit = 1.0
	defaultLbzRelayUrl   = "https://api.listenbrainz.org/1"
)

const (
	BIND_ADDR_ENV                  = "RAIGEKI_BIND_ADDR"
	LISTEN_PORT_ENV                = "RAIGEKI_LISTEN_PORT"
	ENABLE_STRUCTURED_LOGGING_ENV  = "RAIGEKI_ENABLE_STRUCTURED_LOGGING"
	LOG_LEVEL_ENV                  = "RAIGEKI_LOG_LEVEL"
	MUSICBRAINZ_URL_ENV            = "RAIGEKI_MUSICBRAINZ_URL"
	MUSICBRAINZ_RATE_LIMIT_ENV     = "RAIGEKI_MUSICBRAINZ_RATE_LIMIT"
	ENABLE_LBZ_RELAY_ENV           = "RAIGEKI_ENABLE_LBZ_RELAY"
	LBZ_RELAY_URL_ENV              = "RAIGEKI_LBZ_RELAY_URL"
	LBZ_RELAY_TOKEN_ENV            = "RAIGEKI_LBZ_RELAY_TOKEN"
	DB_DIR_ENV                     = "RAIGEKI_DB_DIR"
	DEFAULT_USERNAME_ENV           = "RAIGEKI_DEFAULT_USERNAME"
	DEFAULT_PASSWORD_ENV           = "RAIGEKI_DEFAULT_PASSWORD"
	DEFAULT_THEME_ENV              = "RAIGEKI_DEFAULT_THEME"
	DISABLE_DEEZER_ENV             = "RAIGEKI_DISABLE_DEEZER"
	DISABLE_COVER_ART_ARCHIVE_ENV  = "RAIGEKI_DISABLE_COVER_ART_ARCHIVE"
	DISABLE_MUSICBRAINZ_ENV        = "RAIGEKI_DISABLE_MUSICBRAINZ"
	SUBSONIC_URL_ENV               = "RAIGEKI_SUBSONIC_URL"
	SUBSONIC_PARAMS_ENV            = "RAIGEKI_SUBSONIC_PARAMS"
	SUBSONIC_RATE_LIMIT_ENV        = "RAIGEKI_SUBSONIC_RATE_LIMIT"
	LASTFM_API_KEY_ENV             = "RAIGEKI_LASTFM_API_KEY"
	SKIP_IMPORT_ENV                = "RAIGEKI_SKIP_IMPORT"
	CORS_ORIGINS_ENV               = "RAIGEKI_CORS_ALLOWED_ORIGINS"
	DISABLE_RATE_LIMIT_ENV         = "RAIGEKI_DISABLE_RATE_LIMIT"
	THROTTLE_IMPORTS_MS            = "RAIGEKI_THROTTLE_IMPORTS_MS"
	IMPORT_BEFORE_UNIX_ENV         = "RAIGEKI_IMPORT_BEFORE_UNIX"
	IMPORT_AFTER_UNIX_ENV          = "RAIGEKI_IMPORT_AFTER_UNIX"
	FETCH_IMAGES_DURING_IMPORT_ENV = "RAIGEKI_FETCH_IMAGES_DURING_IMPORT"
	ARTIST_SEPARATORS_ENV          = "RAIGEKI_ARTIST_SEPARATORS_REGEX"
	LOGIN_GATE_ENV                 = "RAIGEKI_LOGIN_GATE"
	PRIVATE_GATE_ENV               = "RAIGEKI_PRIVATE_GATE"
	FORCE_TZ                       = "RAIGEKI_FORCE_TZ"
)

type config struct {
	bindAddr   string
	listenPort int
	dbDir      string
	// baseUrl              string
	musicBrainzUrl         string
	musicBrainzRateLimit   float64
	logLevel               int
	structuredLogging      bool
	lbzRelayEnabled        bool
	lbzRelayUrl            string
	lbzRelayToken          string
	defaultPw              string
	defaultUsername        string
	defaultTheme           string
	disableDeezer          bool
	disableCAA             bool
	disableMusicBrainz     bool
	subsonicUrl            string
	subsonicParams         string
	lastfmApiKey           string
	subsonicEnabled        bool
	subsonicRateLimit      float64
	skipImport             bool
	fetchImageDuringImport bool
	allowedOrigins         []string
	disableRateLimit       bool
	importThrottleMs       int
	userAgent              string
	importBefore           time.Time
	importAfter            time.Time
	artistSeparators       []*regexp.Regexp
	loginGate              bool
	privateGate            bool
	forceTZ                *time.Location
}

var (
	globalConfig *config
	once         sync.Once
	loadErr      error
	lock         sync.RWMutex
)

// Initialize initializes the global configuration using the provided getenv function.
func Load(getenv func(string) string, version string) error {
	once.Do(func() {
		globalConfig, loadErr = loadConfig(getenv, version)
	})
	// The error has to be kept, not only returned: a second call does not run the
	// body again, and its local error would be nil while the configuration is.
	if loadErr != nil {
		return fmt.Errorf("cfg.Load: %w", loadErr)
	}
	return nil
}

// loadConfig loads the configuration from environment variables.
func loadConfig(getenv func(string) string, version string) (*config, error) {
	cfg := new(config)

	cfg.bindAddr = getenv(BIND_ADDR_ENV)
	var err error
	cfg.listenPort, err = strconv.Atoi(getenv(LISTEN_PORT_ENV))
	if err != nil {
		cfg.listenPort = defaultListenPort
	}
	// Unset means default; a value that is set has to be sane. Anything below a
	// tenth of a request per second is indistinguishable from a typo, and a
	// silently corrected limit is the kind of mistake nobody finds later.
	if raw := getenv(MUSICBRAINZ_RATE_LIMIT_ENV); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || v < minMusicBrainzRateLimit {
			return nil, fmt.Errorf("loadConfig: invalid configuration: %s must be a number of at least %g requests per second, got %q", MUSICBRAINZ_RATE_LIMIT_ENV, minMusicBrainzRateLimit, raw)
		}
		cfg.musicBrainzRateLimit = v
	} else {
		cfg.musicBrainzRateLimit = defaultMusicBrainzRateLimit
	}
	cfg.musicBrainzUrl = cleanURL(getenv(MUSICBRAINZ_URL_ENV))
	if cfg.musicBrainzUrl == "" {
		cfg.musicBrainzUrl = defaultMusicBrainzUrl
	}

	if cfg.musicBrainzUrl == defaultMusicBrainzUrl && cfg.musicBrainzRateLimit > 1 {
		return nil, fmt.Errorf("loadConfig: invalid configuration: %s cannot be higher than 1 when %s is default", MUSICBRAINZ_RATE_LIMIT_ENV, MUSICBRAINZ_URL_ENV)
	}

	if parseBool(getenv(ENABLE_LBZ_RELAY_ENV)) {
		cfg.lbzRelayEnabled = true
		cfg.lbzRelayToken = getenv(LBZ_RELAY_TOKEN_ENV)
		cfg.lbzRelayUrl = cleanURL(getenv(LBZ_RELAY_URL_ENV))
		if cfg.lbzRelayUrl == "" {
			cfg.lbzRelayUrl = defaultLbzRelayUrl
		}
	}

	beforeutx, _ := strconv.ParseInt(getenv(IMPORT_BEFORE_UNIX_ENV), 10, 64)
	afterutx, _ := strconv.ParseInt(getenv(IMPORT_AFTER_UNIX_ENV), 10, 64)

	if beforeutx > 0 {
		cfg.importBefore = time.Unix(beforeutx, 0)
	}
	if afterutx > 0 {
		cfg.importAfter = time.Unix(afterutx, 0)
	}

	cfg.importThrottleMs, _ = strconv.Atoi(getenv(THROTTLE_IMPORTS_MS))

	cfg.disableRateLimit = parseBool(getenv(DISABLE_RATE_LIMIT_ENV))

	cfg.structuredLogging = parseBool(getenv(ENABLE_STRUCTURED_LOGGING_ENV))
	cfg.fetchImageDuringImport = parseBool(getenv(FETCH_IMAGES_DURING_IMPORT_ENV))

	cfg.disableDeezer = parseBool(getenv(DISABLE_DEEZER_ENV))
	cfg.disableCAA = parseBool(getenv(DISABLE_COVER_ART_ARCHIVE_ENV))
	cfg.disableMusicBrainz = parseBool(getenv(DISABLE_MUSICBRAINZ_ENV))
	cfg.subsonicUrl = cleanURL(getenv(SUBSONIC_URL_ENV))
	cfg.subsonicParams = getenv(SUBSONIC_PARAMS_ENV)
	cfg.subsonicEnabled = cfg.subsonicUrl != "" && cfg.subsonicParams != ""
	if cfg.subsonicEnabled && (cfg.subsonicUrl == "" || cfg.subsonicParams == "") {
		return nil, fmt.Errorf("loadConfig: invalid configuration: both %s and %s must be set in order to use subsonic image fetching", SUBSONIC_URL_ENV, SUBSONIC_PARAMS_ENV)
	}
	// A music server is the instance owner's own infrastructure, so the limit is
	// higher than MusicBrainz's and floors at one request per second: anything
	// below that is indistinguishable from a typo and would stall the image and
	// duration backfills that share this queue.
	if raw := getenv(SUBSONIC_RATE_LIMIT_ENV); raw != "" {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || v < minSubsonicRateLimit {
			return nil, fmt.Errorf("loadConfig: invalid configuration: %s must be a number of at least %g requests per second, got %q", SUBSONIC_RATE_LIMIT_ENV, minSubsonicRateLimit, raw)
		}
		cfg.subsonicRateLimit = v
	} else {
		cfg.subsonicRateLimit = defaultSubsonicRateLimit
	}

	cfg.lastfmApiKey = getenv(LASTFM_API_KEY_ENV)
	cfg.skipImport = parseBool(getenv(SKIP_IMPORT_ENV))

	cfg.userAgent = fmt.Sprintf("Raigeki %s (https://github.com/thenktor/raigeki)", version)

	if getenv(DEFAULT_USERNAME_ENV) == "" {
		cfg.defaultUsername = "admin"
	} else {
		cfg.defaultUsername = getenv(DEFAULT_USERNAME_ENV)
	}
	if getenv(DEFAULT_PASSWORD_ENV) == "" {
		cfg.defaultPw = "changeme"
	} else {
		cfg.defaultPw = getenv(DEFAULT_PASSWORD_ENV)
	}

	cfg.defaultTheme = getenv(DEFAULT_THEME_ENV)
	if cfg.defaultTheme == "" {
		cfg.defaultTheme = "unto-others"
	}

	cfg.dbDir = getenv(DB_DIR_ENV)
	if cfg.dbDir == "" {
		cfg.dbDir = "/var/db/raigeki"
	}

	for _, origin := range strings.Split(getenv(CORS_ORIGINS_ENV), ",") {
		if origin = cleanURL(origin); origin != "" {
			cfg.allowedOrigins = append(cfg.allowedOrigins, origin)
		}
	}

	if getenv(ARTIST_SEPARATORS_ENV) != "" {
		for pattern := range strings.SplitSeq(getenv(ARTIST_SEPARATORS_ENV), ";;") {
			regex, err := regexp.Compile(pattern)
			if err != nil {
				return nil, fmt.Errorf("failed to compile regex pattern %s", pattern)
			}
			cfg.artistSeparators = append(cfg.artistSeparators, regex)
		}
	} else {
		cfg.artistSeparators = []*regexp.Regexp{regexp.MustCompile(`\s+·\s+`)}
	}

	if strings.ToLower(getenv(LOGIN_GATE_ENV)) == "true" {
		cfg.loginGate = true
	}

	if strings.ToLower(getenv(PRIVATE_GATE_ENV)) == "true" {
		cfg.privateGate = true
	}

	if getenv(FORCE_TZ) != "" {
		cfg.forceTZ, err = time.LoadLocation(getenv(FORCE_TZ))
		if err != nil {
			return nil, fmt.Errorf("forced timezone '%s' is not a valid timezone", getenv(FORCE_TZ))
		}
	}

	switch strings.ToLower(getenv(LOG_LEVEL_ENV)) {
	case "debug":
		cfg.logLevel = 0
	case "warn":
		cfg.logLevel = 2
	case "error":
		cfg.logLevel = 3
	case "fatal":
		cfg.logLevel = 4
	default:
		cfg.logLevel = 1
	}
	return cfg, nil
}

// cleanURL strips surrounding whitespace and trailing slashes from a base URL,
// so that "https://example.org/ " and "https://example.org" are the same value
// for everything that appends a path to it.
func cleanURL(s string) string {
	return strings.TrimRight(strings.TrimSpace(s), "/")
}

func parseBool(s string) bool {
	if strings.ToLower(s) == "true" {
		return true
	} else {
		return false
	}
}
