<div align="center">

<img src="web/static/favicon.svg" width="32" align="top" alt=""> _Raigeki (雷撃) takes its name from a song by [Unto Others](https://musicbrainz.org/release-group/de2514f0-44e2-4f50-92e9-67b409e9409c). It is Japanese for a lightning strike._

</div>

Raigeki is a modern, themeable ListenBrainz-compatible scrobbler for self-hosters who want control over their data and insights into their listening habits.
It supports relaying to other compatible scrobblers, so you can try it safely without replacing your current setup.

Raigeki is a renamed fork of [Koito](https://github.com/gabehf/koito), originally written by [@gabehf](https://github.com/gabehf). The fork tries to be pure Go, no dependencies to node or cgo. I made the fork for my own needs: the goal was a plain cross-platform build on my development notebook, without relying on a GitHub Actions Docker build pipeline (CI). The documentation is a Hugo site.

Raigeki is primarily made for myself, so it is built on the tools I use anyway (Go, Hugo) and kept simple on purpose — I prefer plain tools, so no feature creep is planned. Code and the images are made with every technical tool available these days.

> This project is under active development and still considered "unstable", which means the main branch can be unusable at times, and some breaking changes may occur. If you don't want to replace your current scrobbler
> with Raigeki quite yet, you can [set up a relay](https://github.com/thenktor/raigeki/blob/main/docs-hugo/content/guides/scrobbler.md#set-up-a-relay) from Raigeki to another ListenBrainz-compatible
> scrobbler. Or, you can always use something like [multi-scrobbler](https://github.com/FoxxMD/multi-scrobbler).

## Features

- Easy to build: one command builds every platform, thanks to pure Go
- Sleek UI
- Compatible with anything that scrobbles to ListenBrainz
- Easy relay to your existing setup
- Import support for Maloja, ListenBrainz, LastFM, and Spotify
- A small API on purpose: it takes scrobbles, validates tokens and answers a
  health check, nothing else. Deleting, merging, purging and setting MusicBrainz
  IDs are commands on the server; artwork is uploaded through the web interface,
  which needs a session.
- Library cleanup & care via command line, e.g. automatic merging of duplicate
  artists, albums and tracks
- Ignore artists: their scrobbles are dropped instead of stored, so an artist
  you deleted cannot come back

## Demo

There is no public demo instance for this fork yet.

## Installation

Raigeki is pure Go — no cgo, no Node toolchain — so releasing needs nothing but
the development machine: one command builds the archives for every platform, and
a build for another system is the same command with GOOS and GOARCH set. No cross
compiler to install, no libraries for the target — the part of a C build that
costs an afternoon:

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
doas ./install.sh
```

`doas` runs the script in the working directory, so it finds the unpacked
`files/` next to it. Any way of running it as root works the same.

On linux and freebsd the installer creates a dedicated user and group, installs
the binary to `/usr/local/bin/raigeki` and sets up the service: on linux a
systemd unit plus logrotate (or an init.d script on systems without systemd), on
freebsd an rc.d script plus newsyslog. The systemd unit reads its environment
from `/etc/default/raigeki`, so that is where the `RAIGEKI_*` variables go.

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

The [installation guide](https://github.com/thenktor/raigeki/blob/main/docs-hugo/content/guides/installation.md#reverse-proxy)
has a proxy configuration example.

## Importing Data

See the [data importing guide](https://github.com/thenktor/raigeki/blob/main/docs-hugo/content/guides/importing.md) in the docs.

Before importing, set up the metadata sources you want enabled — images and
durations are fetched from MusicBrainz, Deezer, the Cover Art Archive, or a
Subsonic music server such as [Navidrome](https://github.com/thenktor/raigeki/blob/main/docs-hugo/content/quickstart/navidrome.md).
For large imports a music server pays off: it answers many more requests per
second than MusicBrainz, especially over a local network, so covers and
durations fill without the long waits.

## Full list of configuration options

See the [configuration reference](https://github.com/thenktor/raigeki/blob/main/docs-hugo/content/reference/configuration.md) in the docs.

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

Besides starting the server the binary knows a few commands for everything
that changes the library — deleting, merging, aliases, MusicBrainz IDs, keys, and
the artists whose scrobbles it drops instead of storing them. `raigeki help` lists
them, the [command reference](https://github.com/thenktor/raigeki/blob/main/docs-hugo/content/reference/commands.md)
explains each one.

The HTML routes are served from `/`, and `/apis/` holds only scrobbling, token
validation and the health check. The UI talks to the server through small
`/_/...` fragment endpoints (sidebar search, the playing track on the home page) and HTMX
page reloads of `#content`.

The documentation site in `docs-hugo/` is a [Hugo](https://gohugo.io) project and needs no Node.js toolchain either: `hugo server --source docs-hugo` to preview it.
