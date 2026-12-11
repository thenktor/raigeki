<div align="center">

_Raigeki (雷撃) is Japanese for a lightning strike. It takes its name from a song by [Unto Others](https://musicbrainz.org/release-group/de2514f0-44e2-4f50-92e9-67b409e9409c)._

</div>

Raigeki is a modern, themeable ListenBrainz-compatible scrobbler for self-hosters who want control over their data and insights into their listening habits.
It supports relaying to other compatible scrobblers, so you can try it safely without replacing your current setup.

Raigeki is a renamed fork of [Koito](https://github.com/gabehf/koito), originally written by [@gabehf](https://github.com/gabehf). The fork tries to be pure Go, no dependencies to node or cgo. I made the fork for my own needs: the goal was a plain cross-platform build on my development notebook, without relying on a GitHub Actions Docker build pipeline. The documentation is a Hugo site instead of the yarn-based one, so the toolchain stays free of Node.js.

> This project is under active development and still considered "unstable", which means the main branch can be unusable at times, and some breaking changes may occur. If you don't want to replace your current scrobbler
> with Raigeki quite yet, you can [set up a relay](https://raigeki.io/guides/scrobbler/#set-up-a-relay) from Raigeki to another ListenBrainz-compatible
> scrobbler. This is what I've been doing for the entire development of this app and it hasn't failed me once. Or, you can always use something
> like [multi-scrobbler](https://github.com/FoxxMD/multi-scrobbler).

## Features

- Easy to build
- Sleek UI
- Compatible with anything that scrobbles to ListenBrainz
- Easy relay to your existing setup
- Import support for Maloja, ListenBrainz, LastFM, and Spotify
- No destructive API calls: deleting, merging, purging and setting MusicBrainz IDs
  are commands on the server. Artwork is uploaded through the web interface, which
  needs a session. Only write endpoint of the API is submitting a scrobble.
- Library cleanup & care via command line, e.g. automatic merging of duplicate
  artists, albums and songs

## Demo

There is no public demo instance for this fork yet.

## Installation

Releases are not built by CI, they are built on the development machine:

```sh
make tar
```

That runs `make check` (vet and the test suite), cross compiles freebsd, linux,
darwin and windows, and packs one archive per platform into `tar/`:

```
tar/raigeki-linux-amd64.tar.xz
tar/raigeki-freebsd-amd64.tar.xz
tar/raigeki-darwin-arm64.tar.xz
tar/raigeki-windows-amd64.tar.xz
```

Copy the archive for the target machine over, unpack it and run `install.sh` as
root:

```sh
scp tar/raigeki-freebsd-amd64.tar.xz server:
ssh server
tar -xf raigeki-freebsd-amd64.tar.xz
cd raigeki-freebsd-amd64
su
./install.sh
```

`su` keeps the working directory, so `./install.sh` still finds the unpacked
`files/` next to it. If you have `sudo` installed, that works as well.

On linux and freebsd the installer creates a dedicated user and group, installs
the binary to `/usr/local/bin/raigeki` and sets up the service: on linux a
systemd unit plus logrotate (or an init.d script on systems without systemd), on
freebsd an rc.d script plus newsyslog. The systemd unit reads its environment
from `/etc/default/raigeki`, so that is where the `RAIGEKI_*` variables go.

If you prefer containers, the docker compose file with a minimal configuration:

```yaml
services:
  raigeki:
    image: thenktor/raigeki:latest
    container_name: raigeki
    ports:
      - "4110:4110"
    volumes:
      - ./raigeki:/var/db/raigeki
    restart: unless-stopped
```

See the [installation guide](https://raigeki.io/guides/installation/) for the
docker image in detail.

### Exposing Raigeki to the internet

Raigeki speaks plain HTTP and has no TLS support of its own. If the instance is
reachable from a public network, it **must** run behind a reverse proxy:

- The proxy terminates TLS (HTTPS). Without it, the login session cookie and the
  API keys travel unencrypted.
- The proxy must pass the real client address in `X-Forwarded-For` (or
  `X-Real-IP`), which Raigeki's IP-based protections key on. Forwarded headers
  are trusted only when the direct peer is loopback or private — `127.0.0.0/8`,
  `::1`, and the RFC 1918 ranges `10.0.0.0/8`, `172.16.0.0/12`,
  `192.168.0.0/16` — i.e. from your proxy on the same host or LAN. A client
  connecting directly cannot forge its IP.
- Bind Raigeki to localhost (`RAIGEKI_BIND_ADDR=127.0.0.1`) so the HTTP port is
  not reachable directly, bypassing the proxy.

The [installation guide](https://raigeki.io/guides/installation/#reverse-proxy)
has a proxy configuration example.

## Importing Data

See the [data importing guide](https://raigeki.io/guides/importing/) in the docs.

Before importing, it is recommended you set up any image sources you want to have enabled. You can view the configuration options for image sources in the full list of configuration options.

## Full list of configuration options

See the [configuration reference](https://raigeki.io/reference/configuration/) in the docs.

## Development

The web UI is rendered by the Go binary itself (`web/` package, `html/template` +
HTMX). Templates and static assets are embedded, so there is no frontend build
step and no Node.js toolchain involved.

```sh
make debug   # run the server (http://localhost:4110)
make build   # cross compile to bin/<os>-<arch>/raigeki (freebsd, linux, darwin, windows)
make test    # go test ./...
make vet     # go vet ./...
make docs    # build the Hugo site into docs-hugo/public
```

Besides starting the server the binary knows a few commands; `raigeki help`
lists them:

```
  raigeki [serve]          start the server
  raigeki <command> [flags]

commands:
  version               print the version and the commit it was built from
  check                 report rows the cleanup missed and check the listen counters
  backup                write a copy of the database into a directory
  restore               replace the database with a backup, needs -file

  reset-password        generate a new admin password and invalidate the sessions
  rename-user           rename the admin user

  add-apikey            create an api key and print it
  list-apikeys          list the api keys with their id
  rename-apikey         change the label of an api key
  delete-apikey         delete an api key, needs -id

  add-alias             add a spelling to an artist, album or track
  set-primary-alias     make an alias the name that is shown
  delete-alias          delete one alias of an artist, album or track

  add-track-artist      link artists to a track, and to its album
  set-primary-artist    credit an artist first on a track or an album
  move-to-artist        move a track or an album to one artist
  remove-track-artist   take one artist off a track
  remove-album-artist   take one artist off an album and its tracks

  set-duration          overwrite the duration of a track
  set-mbid              set the MusicBrainz ID of an artist, album or track
  set-various-artists   mark an album as a various artists release
  move-to-album         move a track to another album

  add-listen            add one listen, needs -track-id and -timestamp
  delete-listen         delete one listen, needs -track-id and -timestamp
  delete-listen-range   delete the listens of a track in a range, needs -track-id, -after, -before

  delete-artist         delete an artist, its albums and their listens, needs -id
  delete-album          delete an album with its tracks and their listens, needs -id
  delete-track          delete a track with its listens, needs -id

  merge-artist          merge the artist -from-id into -into-id and delete the former
  merge-album           merge the album -from-id into -into-id and delete the former
  merge-track           merge the track -from-id into -into-id and delete the former

  find-duplicates       report entries that differ only in spelling
  fix-album-titles      correct album names that are only their track's name
  cleanup-by-subsonic   delete entries without listens that the music server does not know

  purge-artist-images   forget the stored artist pictures
  purge-album-images    forget the stored album covers
  purge-database        delete all listening data, keep users and keys
```

The delete commands ask for the word `DELETE`, the merge commands for `MERGE`,
the purge commands for `PURGE`; `-force` skips the question in all of them.

The HTML routes are served from `/`, the JSON API stays under `/apis/`, and the
UI talks to the server through small `/_/...` fragment endpoints (search) and
HTMX page reloads of `#content`.

The documentation site in `docs-hugo/` is a [Hugo](https://gohugo.io) project and needs no Node.js toolchain either: `hugo server --source docs-hugo` to preview it.
