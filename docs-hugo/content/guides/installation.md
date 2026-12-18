---
title: Installation
description: Guide on how to install Raigeki to start tracking your listening history.
weight: 10
---

## Build from source

**Note that no support is provided when running Raigeki built from source.**

Raigeki is written in pure Go: image processing (including WebP) needs no C libraries, and the web UI is rendered by the Go binary itself, so no Node.js toolchain is involved either. All you need is a Go toolchain and `make`:

- Go **1.27.1 or newer** — the version the module declares. Distro packages are usually older, so install it from [go.dev/dl](https://go.dev/dl/) or your language version manager of choice.
- `make` and a POSIX shell, both present on a normal build machine. On a minimal Debian/Ubuntu system `apt install make git` closes the gap.

Then, clone the repository and execute the build command using the included Makefile:

```sh
git clone https://github.com/thenktor/raigeki && cd raigeki
make build
```

When the build is finished, the binary for your platform is in `bin/`:

```sh
./bin/linux-amd64/raigeki server   # or darwin-arm64, freebsd-amd64
```

`make build` covers all four targets, including the Windows `.exe`; `make linux`, `make darwin`, `make freebsd` and `make windows` build a single one.

Then, navigate your browser to `localhost:4110` to enter your Raigeki instance.

## Release archives

The archives are built on a machine with the toolchain and then copied to the target host:

```sh
make tar                                        # vet, tests, all four builds, tar/raigeki-<os>-<arch>.tar.xz
scp tar/raigeki-linux-amd64.tar.xz server:      # or freebsd-amd64, darwin-arm64, windows-amd64
ssh server
tar -xf raigeki-linux-amd64.tar.xz
cd raigeki-linux-amd64
doas ./install.sh
```

The installer creates a dedicated `raigeki` user, puts the binary in
`/usr/local/bin`, creates `/var/db/raigeki` and sets up the service: on linux a
systemd unit that reads its environment from `/etc/default/raigeki` (or an
`init.d` script on OpenRC systems), on freebsd an `rc.d` script that reads
`/usr/local/etc/raigeki.env`. Enable the service with `systemctl enable --now
raigeki` or `sysrc raigeki_enable=YES && service raigeki start`.

## Reverse proxy

Raigeki itself speaks plain HTTP and has no TLS support. **If the instance is
reachable from a public network, it must run behind a reverse proxy** — there is
no safe way to expose the plain HTTP port directly:

- The proxy terminates TLS (HTTPS). Without it, the login session cookie and the
  API keys of your scrobblers travel unencrypted over the network.
- The proxy must pass the real client address in `X-Forwarded-For` (or
  `X-Real-IP`). With Caddy the whole site is a one-liner — TLS certificates are
  fetched automatically and the client address is forwarded by default:

  ```caddy
  # Caddy running on the same host as raigeki, most simple example
  raigeki.example.org {
  	reverse_proxy 127.0.0.1:4110
  }
  ```

  Without that header, `RAIGEKI_PRIVATE_GATE` can fail open: Raigeki sees the
  loopback or private proxy address and accepts the request as local. See
  [RAIGEKI_PRIVATE_GATE](/reference/configuration/#raigeki_private_gate).

  Raigeki's IP-based protections (login rate limit, access-log source IP) key
  on the client address. Behind a proxy that is the forwarded address. Raigeki
  trusts `X-Forwarded-For`/`X-Real-IP` only when the direct TCP peer is
  loopback (`127.0.0.0/8`, `::1`) or private — the RFC 1918 ranges
  `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, plus IPv6 unique local
  `fc00::/7` — that is, when the connection comes from your proxy on the same
  host or LAN. A client connecting directly from the internet has a public peer
  address, so its forwarded headers are ignored and it cannot forge its address
  to slip past the rate limit. Within `X-Forwarded-For` Raigeki uses the
  **last** entry: append-style proxies (nginx's `$proxy_add_x_forwarded_for`)
  put the address they actually saw at the end, so a client-supplied entry
  earlier in the list cannot win.
- Bind Raigeki to localhost so the port cannot be reached directly, bypassing
  the proxy: set `RAIGEKI_BIND_ADDR=127.0.0.1` (see
  [configuration](/reference/configuration/#raigeki_bind_addr)). With the
  systemd unit this goes into `/etc/default/raigeki`.

### Caddy examples

The examples use `192.168.1.100:4110` as Raigeki's address and port.

Caddy running on another host:

```caddy
raigeki.example.org {
	reverse_proxy 192.168.1.100:4110
}
```

Caddy running on another host, denying scrobble submission for clients outside your private LAN (the internet). Useful if only media servers in the private LAN scrobble (e.g. Navidrome, Lyrion), not mobile clients:

```caddy
raigeki.example.org {
	# Block clients in non-private address ranges
	@public_deny {
		path /apis/listenbrainz/*
		not remote_ip private_ranges
	}
	respond @public_deny 403

	reverse_proxy 192.168.1.100:4110
}
```

You may want to add logging to the examples, e.g.:
```caddy
raigeki.example.org {
	# ...
	# Enable logging:
	log {
		output file /var/log/caddy/raigeki.log {
			roll_size 10mb
		}
		format json
	}
}
```

## After the install

The binary carries a set of maintenance commands — deleting, merging, purging,
setting MusicBrainz IDs — next to `server`, the command that starts the server
the service files call. They are described in [Commands](/reference/commands).
