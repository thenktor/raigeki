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

First, you need to install dependencies. Raigeki is written in pure Go: image processing (including WebP) needs no C libraries, so `make` and a Go toolchain are all that is required. The web UI is rendered by the Go binary itself, so no Node.js toolchain is required either.

```sh
sudo apt install make
```

You will need Go 1.27.1 or newer; that is the version the module declares (the WebP encoder relies on `golang.org/x/sys` and recent standard library features).

Then, clone the repository and execute the build command using the included Makefile:

```sh
git clone https://github.com/thenktor/raigeki && cd raigeki
make build
```

When the build is finished, the binary for your platform is in `bin/`:

```sh
./bin/linux-amd64/raigeki   # or darwin-arm64, freebsd-amd64
```

`make build` covers freebsd, linux and darwin; run `make windows` for the `.exe`.

Then, navigate your browser to `localhost:4110` to enter your Raigeki instance.
