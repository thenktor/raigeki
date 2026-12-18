---
title: HTTP API
description: The three API endpoints Raigeki serves — scrobbles, token validation and a health check.
weight: 20
---

Raigeki has three API endpoints:

- `POST /apis/listenbrainz/1/submit-listens` — the endpoint your scrobbler
  talks to, see the [scrobbler guide](/guides/scrobbler).
- `GET /apis/listenbrainz/1/validate-token` — validates a scrobbler key and
  returns the associated user name.
- `GET /apis/web/v1/health` — `200` while the instance is up, `503` while it
  starts, for a monitor.

Apart from these endpoints, `/apis/` offers no library reads, metadata editing or
other writes. Artwork is served from `/image/…`, described below. What would be an
API elsewhere is a page of the web interface or a command here — the pages
render the library on the server, and the command line owns everything that
changes it, see [Commands](/reference/commands). A scrobbler key can only be used
to submit listens and validate the token, but cannot read or change the library.

In the examples below `$RAIGEKI` is the address of your instance
(`http://localhost:4110` while developing) and `$KEY` is an API key from the
settings page.

## Authentication

| Way | How |
|---|---|
| API key | `Authorization: Token $KEY` |

Both endpoints under `/apis/listenbrainz/1` need the key; the health check
answers without one, because a monitor has no credential to send. The session
cookie of the web interface (`raigeki_session`) is not a way into the API — it
belongs to the pages, which resolve it themselves.

Errors always look like this, with the status code that fits:

```json
{"error": "unauthorized"}
```

## ListenBrainz

| Request | Notes |
|---|---|
| `POST /apis/listenbrainz/1/submit-listens` | the usual ListenBrainz payload with `listen_type` `single`, `import` or `playing_now`, answers `{"status": "ok"}` |
| `GET /apis/listenbrainz/1/validate-token` | `{"code": 200, "message": "Token valid.", "valid": true, "user_name": "…"}` |

Raigeki reads `artist_name`, `track_name`, `release_name` and the MBIDs from
`additional_info` and `mbid_mapping`. See the [scrobbler guide](/guides/scrobbler)
for how to point a client at it.

A `playing_now` listen shows up on the home page for as long as the track lasts;
it is not stored. For `single` and `import`, a missing `listened_at` defaults to
the current time and is stored. A `playing_now` of an artist on the ignore list
is dropped like any other listen.

## Health

```sh
curl -i "$RAIGEKI/apis/web/v1/health"
```

`200` with an empty body once migrations and the import are done, `503` with
`not ready` before that. It answers to `HEAD` as well, because that is what a
monitor sends.

## Images

Stored pictures are served from `/image/{image_id}/{size}.webp`, where `image_id`
is the UUID of the artist or album. The sizes are `64x64`, `128x128`, `300x300`,
`640x640` and `1000x1000`; the pages ask for them as `xs`, `small`, `medium`,
`large` and `xl`.

Answers carry `Cache-Control: public, max-age=2592000`. A missing picture is
looked up again from the configured sources; if none delivers, a grey
placeholder SVG comes back with `no-store` instead of a `404`. An unknown size
name (`large.webp` instead of `640x640.webp`) is `500`, because the size is
parsed before the cache is asked.

## Exporting and importing

The library leaves the instance as JSON from the settings page
(`/private/export`, signed in) and comes back through the `import` folder, see
[Importing](/guides/importing). Neither is an endpoint of this API: the file
belongs to the account, and a scrobbler key must not be able to download
everything.
