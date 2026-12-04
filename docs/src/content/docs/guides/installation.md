---
title: Installation
description: Guide on how to install Koito to start tracking your listening history.
---

## Docker

By far the easiest way to get up and running with Koito is using docker. Here is an example Docker Compose file to get you up and running in minutes:

```yaml title="compose.yaml"
services:
  koito:
    image: gabehf/koito:latest
    container_name: koito
    ports:
      - "4110:4110"
    volumes:
      - ./koito:/etc/koito
    restart: unless-stopped
```

:::note
Koito uses SQLite for all new installations as of `v0.2.1`. If you are running a version older than that, you will need to set `KOITO_SQLITE_ENABLED=true`.
:::

You can find a full list of configuration options in the [configuration reference](/reference/configuration).

## Build from source

If you don't want to use docker, you can also build the application from source.

**Note that no support is provided when running Koito built from source.**

First, you need to install dependencies. Koito is written in pure Go: image processing (including WebP) needs no C libraries, so `make` and a Go toolchain are all that is required. The web UI is rendered by the Go binary itself, so no Node.js toolchain is required either.

```sh
sudo apt install make
```

You will need Go 1.27 or newer, since the WebP encoder relies on `golang.org/x/sys` and recent standard library features.

Then, clone the repository and execute the build command using the included Makefile:

```sh
git clone https://github.com/gabehf/koito && cd koito
make build
```

When the build is finished, you can run the executable at the root of the directory.

```sh
./koito
```

Then, navigate your browser to `localhost:4110` to enter your Koito instance.
