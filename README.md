<div align="center">
  
![Raigeki logo](https://github.com/user-attachments/assets/bd69a050-b40f-4da7-8ff1-4607554bfd6d)

_Raigeki (雷撃) is Japanese for a lightning strike. It is also the name of a song by [Unto Others](https://musicbrainz.org/release-group/de2514f0-44e2-4f50-92e9-67b409e9409c)._

</div>

Raigeki is a modern, themeable ListenBrainz-compatible scrobbler for self-hosters who want control over their data and insights into their listening habits.
It supports relaying to other compatible scrobblers, so you can try it safely without replacing your current setup.

Raigeki is a renamed fork of [Koito](https://github.com/gabehf/koito), originally written by [@gabehf](https://github.com/gabehf).

> This project is under active development and still considered "unstable", which means the main branch can be unusable at times, and some breaking changes may occur. If you don't want to replace your current scrobbler
> with Raigeki quite yet, you can [set up a relay](https://raigeki.io/guides/scrobbler/#set-up-a-relay) from Raigeki to another ListenBrainz-compatible
> scrobbler. This is what I've been doing for the entire development of this app and it hasn't failed me once. Or, you can always use something
> like [multi-scrobbler](https://github.com/FoxxMD/multi-scrobbler).

## Features

- ⚡ More performant than similar software
- 🖌️ Sleek UI
- 🔁 Compatible with anything that scrobbles to ListenBrainz
- 🔌 Easy relay to your existing setup
- 📂 Import support for Maloja, ListenBrainz, LastFM, and Spotify

## Demo

There is no public demo instance for this fork yet.

## Screenshots

![screenshot one](assets/screenshot1_2.png)
![screenshot two](assets/screenshot2.png)
![screenshot three](assets/screenshot3.png)

## Installation

See the [installation guide](https://raigeki.io/guides/installation/), or, if you just want to cut to the chase, use this docker compose file with a minimal configuration:

```yaml
services:
  raigeki:
    image: thenktor/raigeki:latest
    container_name: raigeki
    ports:
      - "4110:4110"
    volumes:
      - ./raigeki:/etc/raigeki
    restart: unless-stopped
```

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
make api.debug   # run the server (http://localhost:4110)
make api.build   # build ./raigeki
make test        # go test ./...
```

The HTML routes are served from `/`, the JSON API stays under `/apis/`, and the
UI talks to the server through small `/_/...` fragment endpoints (search) and
HTMX page reloads of `#content`.

Only the documentation site (`docs/`) still uses Node.js/Yarn.

## Contributing

There are currently some known issues that I am actively working on, in addition to adding new features. If you want to contribute (especially more and more robust testing) feel free to fork the repository and make a pull request with your changes.

If you have any feature ideas, open a GitHub issue to let me know. I'm sorting through ideas to decide which data visualizations and customization options to add next.

## Albums that fueled development + notes

More relevant here than any of my other projects...

#### Random notes

- I find it a little annoying when READMEs use emoji but everyone else is doing it so I felt like I had to...
- About 50% of the reason I built this was minor/not-so-minor greivances with Maloja. Could I have just contributed to Maloja? Maybe, but I like building stuff and I like Raigeki's UI a lot more anyways.
