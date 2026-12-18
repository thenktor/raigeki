---
title: Configuration
description: The available configuration options when setting up Raigeki.
weight: 10
---

Raigeki is configured using **environment variables**. This is the full list of configuration options supported by Raigeki.

The suffix `_FILE` is also supported for every environment variable. This allows the use of Docker secrets, for example: `RAIGEKI_SUBSONIC_PARAMS_FILE=/run/secrets/subsonic-params` will load the content of the file at `/run/secrets/subsonic-params` for the environment variable `RAIGEKI_SUBSONIC_PARAMS`.

{{< caution >}}
If the environment variable is defined without **and** with the suffix at the same time, the content of the environment variable without the `_FILE` suffix will have the higher priority.
{{< /caution >}}

### RAIGEKI_DEFAULT_USERNAME

- Required: `no`
- Default: `admin`
- Description: The username for the user that is created on first startup. Only applies when running Raigeki for the first time.

### RAIGEKI_DEFAULT_PASSWORD

- Required: `no`
- Default: `changeme`
- Description: The password for the user that is created on first startup. Only applies when running Raigeki for the first time.

### RAIGEKI_DEFAULT_THEME

- Required: `no`
- Default: `unto-others`
- Description: The lowercase name of the default theme to be used by the client. Overridden if a user picks a theme in the theme switcher.

### RAIGEKI_LOGIN_GATE

- Required: `no`
- Default: `false`
- Description: When `true`, no page of the web interface is served without a login; an unauthenticated request is sent to the login form. The scrobbling and token-validation endpoints and the health check are not affected — a scrobbler has an API key, and a monitor has no cookie to send.

### RAIGEKI_PRIVATE_GATE

- Required: `no`
- Default: `false`
- Description: When `true`, the endpoints under `/private` are served to requests from private addresses only — the export, the account forms (password, API keys) and the artwork uploads. Signed-in requests from other addresses to these endpoints answer `403`; unauthenticated requests follow the normal login flow, and other pages are unaffected. The forms in the web interface are disabled with a note, and the list on the settings page keeps only the first three characters of each key. Private means what it means for the login rate limit and the access log: a loopback, an RFC 1918 or an `fc00::/7` address (see [RAIGEKI_BIND_ADDR](#raigeki_bind_addr)). A client on mobile data or on a global IPv6 address in the local network is refused; the command line (`add-apikey`, `reset-password`) still works, because it does not go through HTTP. This is a second layer behind a reverse proxy, not a substitute for one.

{{< caution >}}
If the direct peer is loopback or private and the proxy sends neither
`X-Forwarded-For` nor `X-Real-IP`, Raigeki uses the peer address itself.
`RAIGEKI_PRIVATE_GATE` then treats proxied internet requests as local.
The proxy must pass the real client address; check that the access log
shows the client's address, not the proxy's.
{{< /caution >}}

### RAIGEKI_BIND_ADDR

- Required: `no`
- Default: empty
- Description: The address to bind to. When empty, Raigeki listens on all interfaces, IPv4 and IPv6 alike. When Raigeki is exposed to a public network, bind to `127.0.0.1` and put a reverse proxy in front — the proxy terminates TLS and passes the client address in `X-Forwarded-For`, which the login rate limit and the access log key on (see [installation](/guides/installation/#reverse-proxy)). That header is only believed when the direct peer is a loopback, a private address (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`) or an IPv6 unique local address (`fc00::/7`); a client can set it itself, so a public peer is never trusted with it. A proxy on a link-local (`169.254.0.0/16`, `fe80::/10`) or a CGNAT/Tailscale address (`100.64.0.0/10`) is not recognised as one: the rate limit and the access log then see the proxy's address for every client.

### RAIGEKI_LISTEN_PORT

- Required: `no`
- Default: `4110`
- Description: The port Raigeki will listen on.

### RAIGEKI_ENABLE_STRUCTURED_LOGGING

- Required: `no`
- Default: `false`
- Description: When set to `true`, will log in JSON format.

### RAIGEKI_LOG_LEVEL

- Required: `no`
- Default: `info`
- Description: One of `debug | info | warn | error | fatal`

### RAIGEKI_ARTIST_SEPARATORS_REGEX

- Required: `no`
- Default: `\s+·\s+`
- Description: The list of regex patterns Raigeki will use to separate artist strings, separated by two semicolons (`;;`).

### RAIGEKI_MUSICBRAINZ_URL

- Required: `no`
- Default: `https://musicbrainz.org`
- Description: The URL Raigeki will use to contact MusicBrainz. Replace this value if you have your own MusicBrainz mirror. Trailing slashes are ignored.

### RAIGEKI_MUSICBRAINZ_RATE_LIMIT

- Required: `no`
- Default: `0.5`
- Description: The number of requests to send to the MusicBrainz server per second, fractions allowed. Values between `0.1` and `1` work with any server; values above `1` require `RAIGEKI_MUSICBRAINZ_URL` to point at your own MusicBrainz mirror. Anything below `0.1` or a value that is not a number makes Raigeki refuse to start, only leaving the variable unset falls back to the default. The limit is shared by everything that talks to MusicBrainz: imports, the duration and release group backfills, and the alias lookups.

### RAIGEKI_ENABLE_LBZ_RELAY

- Required: `no`
- Default: `false`
- Description: Set to `true` if you want to relay requests from the ListenBrainz endpoints on your Raigeki server to another ListenBrainz compatible server.

### RAIGEKI_LBZ_RELAY_URL

- Required: `no`
- Default: `https://api.listenbrainz.org/1`
- Description: The base URL of the ListenBrainz API to relay to, including the version segment - Raigeki appends `/submit-listens` to it. Trailing slashes are ignored.

### RAIGEKI_LBZ_RELAY_TOKEN

- Required: `only` when `RAIGEKI_ENABLE_LBZ_RELAY` is `true`
- Default: empty
- Description: The ListenBrainz user token to authenticate the relayed requests with. Get it from https://listenbrainz.org/settings/ for the main instance, or from the corresponding settings page of the server you relay to.

### RAIGEKI_DB_DIR

- Required: `no`
- Default: `/var/db/raigeki`
- Description: The directory where the database, the import folders and the image cache are stored. Despite its former name it never contained a config file; configuration is done with environment variables only.

### RAIGEKI_FORCE_TZ

- Required: `no`
- Default: empty
- Description: A canonical IANA database time zone name (https://en.wikipedia.org/wiki/List_of_tz_database_time_zones) that Raigeki will use to serve all clients. Overrides any timezones requested via a `tz` cookie or `tz` query parameter. Raigeki will fail to start if this value is invalid.

### RAIGEKI_DISABLE_DEEZER

- Required: `no`
- Default: `false`
- Description: Disables Deezer as a source for finding artist and album images.

### RAIGEKI_DISABLE_COVER_ART_ARCHIVE

- Required: `no`
- Default: `false`
- Description: Disables Cover Art Archive as a source for finding album images.

### RAIGEKI_DISABLE_MUSICBRAINZ

- Required: `no`
- Default: `false`
- Description: Disables MusicBrainz entirely. Raigeki then skips alias, duration and MusicBrainz ID lookups, which is useful to make imports faster, at the cost of missing relationships and track durations.

### RAIGEKI_SUBSONIC_URL

- Required: `only` when `RAIGEKI_SUBSONIC_PARAMS` is set
- Default: empty
- Description: The URL of your subsonic compatible music server. For example, `https://navidrome.mydomain.com`. Trailing slashes are ignored. Raigeki uses it for artwork and for track durations. Artwork: it searches the server for the release or the artist, by MusicBrainz ID first and by name otherwise, and downloads the image of the hit. Durations: a track without one is looked up by recording ID first, then by title and artist with the album as the tie-breaker, and only a single unambiguous hit is stored. Listens are not submitted through Subsonic; Raigeki has to be its own client, see the [scrobbler guide](/guides/scrobbler). Subsonic is active only when `RAIGEKI_SUBSONIC_PARAMS` is set as well.

### RAIGEKI_SUBSONIC_PARAMS

- Required: `only` when `RAIGEKI_SUBSONIC_URL` is set
- Default: empty
- Description: The `u`, `t`, and `s` authentication parameters to use for authenticated requests to your subsonic server, in the format `u=XXX&t=XXX&s=XXX`. Without them the server address is not used at all. An easy way to find them is to open the network tab in the developer tools of your browser of choice and copy them from a request. Servers that implement OpenSubsonic also accept an API key instead, which is the better choice because it does not expire and survives a password change: `apiKey=nds_…`, see the [Navidrome quickstart](/quickstart/navidrome/#how-do-i-get-the-subsonic-params). Do not send both forms at once, Navidrome rejects the request with error 43 if more than one authentication method is present.
  {{< caution >}}
  Raigeki sends a `ping` request with these parameters on startup and refuses to start if the server rejects them. If you notice your container isn't running after changing these parameters, check the logs!
  {{< /caution >}}

### RAIGEKI_SUBSONIC_RATE_LIMIT

- Required: `no`
- Default: `25`
- Description: The number of requests per second sent to the Subsonic server, fractions allowed. Only unset falls back to the default; anything below `1` or a value that is not a number makes Raigeki refuse to start, because a limit that low looks like a typo and would stall the backfills. The limit is shared: the artwork lookups and the duration lookups use the same queue, so lowering it slows both down. Unlike MusicBrainz there is no upper bound — the server is yours, and a Navidrome answered 60 requests in 1.6 seconds without an error.

### RAIGEKI_LASTFM_API_KEY

- Required: `no`
- Default: empty
- Description: Your LastFM API key, which will be used for fetching images if provided. You can get an API key [here](https://www.last.fm/api/authentication).

### RAIGEKI_SKIP_IMPORT

- Required: `no`
- Default: `false`
- Description: Skips running the importer on startup.

### RAIGEKI_DISABLE_RATE_LIMIT

- Required: `no`
- Default: `false`
- Description: When enabled, disables the rate limiter that Raigeki has on the login form of the web interface.

### RAIGEKI_THROTTLE_IMPORTS_MS

- Required: `no`
- Default: `0`
- Description: The amount of time to wait, in milliseconds, between listen imports. Can help when running Raigeki on low-powered machines.

### RAIGEKI_IMPORT_BEFORE_UNIX

- Required: `no`
- Default: empty
- Description: A unix timestamp. If an imported listen has a timestamp after this, it will be discarded.

### RAIGEKI_IMPORT_AFTER_UNIX

- Required: `no`
- Default: empty
- Description: A unix timestamp. If an imported listen has a timestamp before this, it will be discarded.

### RAIGEKI_FETCH_IMAGES_DURING_IMPORT

- Required: `no`
- Default: `false`
- Description: When true, images will be downloaded and cached during imports.

### RAIGEKI_CORS_ALLOWED_ORIGINS

- Required: `no`
- Default: No CORS policy
- Description: A comma separated list of origins to allow CORS requests from, for the whole server — the images and the API alike. The special value `*` allows CORS requests from all origins. Surrounded whitespace and trailing slashes are stripped from each entry, since the `Origin` header never carries a trailing slash. The ListenBrainz endpoints always answer `*`, whatever this says, because a scrobbler is not a browser page.

