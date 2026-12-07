---
title: Installation
description: Guide on how to install Raigeki to start tracking your listening history.
weight: 10
---

## Docker

By far the easiest way to get up and running with Raigeki is using docker. Here is an example Docker Compose file to get you up and running in minutes:

```yaml {title="compose.yaml"}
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

{{< note >}}
SQLite is the only supported database since `v0.2.1`. If you are still on an older version with PostgreSQL, upgrade to `v0.2.1` first so your data is migrated to SQLite.
{{< /note >}}

You can find a full list of configuration options in the [configuration reference](/reference/configuration).

## Build from source

If you don't want to use docker, you can also build the application from source.

**Note that no support is provided when running Raigeki built from source.**

Raigeki is written in pure Go: image processing (including WebP) needs no C libraries, and the web UI is rendered by the Go binary itself, so no Node.js toolchain is involved either. All you need is a Go toolchain and `make`:

- Go **1.27.1 or newer** — the version the module declares. Distro packages are usually older, so install it from [go.dev/dl](https://go.dev/dl/) or your language version manager of choice.
- `make` and a POSIX shell, both present on a normal build machine. On a minimal Debian/Ubuntu container `apt install make git` closes the gap.

Then, clone the repository and execute the build command using the included Makefile:

```sh
git clone https://github.com/thenktor/raigeki && cd raigeki
make build
```

When the build is finished, the binary for your platform is in `bin/`:

```sh
./bin/linux-amd64/raigeki   # or darwin-arm64, freebsd-amd64
```

`make build` covers all four targets, including the Windows `.exe`; `make linux`, `make darwin`, `make freebsd` and `make windows` build a single one.

Then, navigate your browser to `localhost:4110` to enter your Raigeki instance.

## Release archives

The archives are built on a machine with the toolchain and then copied to the target host:

```sh
make release                                   # vet, tests, all four builds, tar/raigeki-<os>-<arch>.tar.xz
scp tar/raigeki-linux-amd64.tar.xz server:      # or freebsd-amd64, darwin-arm64, windows-amd64
ssh server
tar -xf raigeki-linux-amd64.tar.xz
cd raigeki-linux-amd64
sudo ./install.sh
```

The installer creates a dedicated `raigeki` user, puts the binary in
`/usr/local/bin`, creates `/var/db/raigeki` and sets up the service: on linux a
systemd unit that reads its environment from `/etc/default/raigeki` (or an
`init.d` script on OpenRC systems), on freebsd an `rc.d` script that reads
`/usr/local/etc/raigeki.env`. Enable the service with `systemctl enable --now
raigeki` or `sysrc raigeki_enable=YES && service raigeki start`.

## Resetting the password

If you lose the admin password, run the binary with the `reset-password`
argument on the server, as the user that owns the database directory:

```sh
sudo -u raigeki raigeki reset-password
```

It generates a new random password, prints it to the log and invalidates all
existing sessions.
