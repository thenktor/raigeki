---
title: HTTP API
description: Every endpoint Raigeki offers, with the parameters it reads and the answers it gives.
weight: 20
---

Raigeki has two APIs:

- `/apis/web/v1` — the instance itself: reading artists, albums, tracks and
  statistics, editing metadata, managing the account.
- `/apis/listenbrainz/1` — the endpoint your scrobbler talks to, see the
  [scrobbler guide](/guides/scrobbler).

Both speak JSON. In the examples below `$RAIGEKI` is the address of your
instance (`http://localhost:4110` while developing) and `$KEY` is an API key
from the settings page.

## Authentication

| Way | How |
|---|---|
| API key | `Authorization: Token $KEY` |
| Session | sign in at `/login` in the web interface, the browser sends `raigeki_session` |
| Nothing | reading is public unless `RAIGEKI_LOGIN_GATE=true` is set |

Reading (`GET`) is open by default, so a dashboard or a widget can use it without
credentials. Everything that changes data needs an API key, or the session cookie
that the web interface got from its login form — that way the export link and the
pages can use the API without a key. With `RAIGEKI_LOGIN_GATE=true` reading needs
a credential as well; the answer is then `401 unauthorized`.

Errors always look like this, with the status code that fits:

```json
{"error": "invalid artist id"}
```

A complete call, here setting the MusicBrainz ID of artist 42:

```sh
export RAIGEKI=http://localhost:4110
export KEY=<your api key>

curl -H "Authorization: Token $KEY" -H "Content-Type: application/json" \
     -X PATCH "$RAIGEKI/apis/web/v1/artist/42" -d '{"mbid": "e9d4b3c0-…"}'
```

## Conventions

**IDs.** Paths use the numeric IDs Raigeki uses in its own URLs (`/artist/14`),
not MusicBrainz IDs. A MusicBrainz ID in a path is rejected with
`400 invalid … id` — the artist handler says `invalid album id`, which is a copy
and paste leftover, not a different endpoint. MusicBrainz IDs are only accepted
in payloads.

**`{kind}`** in the tables stands for `artist`, `album` or `track`.

**Timeframe.** The listing endpoints share one set of query parameters:

| Parameter | Meaning |
|---|---|
| `period` | `day`, `week`, `month`, `year` or `all_time` |
| `year`, `month`, `week` | a specific year, month or ISO week |
| `from`, `to` | unix timestamps, win over `period` |
| `tz` | IANA time zone, e.g. `Europe/Berlin`; also read from a `tz` cookie |
| `limit` | page size, default 100, anything above 500 falls back to 100 |
| `page` | 1-based page number |

If none of `period`, `year`, `month`, `week`, `from` or `to` is given, the
timeframe is empty and the answer contains nothing. Always pass one.

**Paging.** `top/*` and `/listens` answer with:

```json
{"items": [], "total_record_count": 0, "items_per_page": 100,
 "has_next_page": false, "current_page": 1}
```

## Reading

| Request | Answer |
|---|---|
| `GET /apis/web/v1/config` | `{"default_theme": "unto-others"}`, no authentication |
| `GET /apis/web/v1/health` | `200` when the instance is ready, `503` while it starts |
| `GET /apis/web/v1/artist/{id}` | the artist, `404` if there is none |
| `GET /apis/web/v1/artist/{id}/aliases` | all aliases with `source` and `is_primary` |
| `GET /apis/web/v1/artist/{id}/interest?buckets=N` | listen counts over `N` buckets |
| `GET /apis/web/v1/album/{id}` | the album, including `release_group_mbid` |
| `GET /apis/web/v1/album/{id}/artists` | the artists of the album |
| `GET /apis/web/v1/album/{id}/aliases` | its aliases |
| `GET /apis/web/v1/album/{id}/interest?buckets=N` | listen counts over `N` buckets |
| `GET /apis/web/v1/track/{id}` | the track, its artists and its `duration` |
| `GET /apis/web/v1/track/{id}/artists` | the artists of the track |
| `GET /apis/web/v1/track/{id}/aliases` | its aliases |
| `GET /apis/web/v1/track/{id}/interest?buckets=N` | listen counts over `N` buckets |
| `GET /apis/web/v1/top/artists` | ranked artists, `item` plus `rank` per entry |
| `GET /apis/web/v1/top/albums` | ranked albums |
| `GET /apis/web/v1/top/tracks` | ranked tracks |
| `GET /apis/web/v1/listens` | the listen feed, `artist_id`/`album_id`/`track_id` narrow it |
| `GET /apis/web/v1/listen-activity` | `{"activity": [{start_time, listens}], "streak": N}`, `range` and `step` control the buckets |
| `GET /apis/web/v1/first-activity` | `{"time": "2005-02-13T23:51:14Z"}`, the first listen ever |
| `GET /apis/web/v1/now-playing` | `{"currently_playing": bool, "track": {…}}` |
| `GET /apis/web/v1/stats` | listen, track, album and artist counts, minutes listened and the averages derived from them |
| `GET /apis/web/v1/summary` | the rewind summary: top artists, albums, tracks and totals |
| `GET /apis/web/v1/search?q=…` | artists, albums and tracks matching `q`; without `q` everything |
| `GET /apis/web/v1/user` | the account behind the key: `{"id", "username", "role"}` |
| `GET /apis/web/v1/user/apikeys` | all keys of that account |
| `GET /apis/web/v1/export` | the whole library as a JSON download, see [importing](/guides/importing) |

`buckets` is required by the `interest` endpoints; without it they answer
`400 parameter 'buckets' must be an integer`.

`/apis/web/v1/stats` needs a `period` or another timeframe. Without listens in
the timeframe it answers `200` with an **empty body**, not with zeros — the
average divides by zero and the JSON encoder gives up halfway through.

## Writing

All of these need an API key or a session.

| Request | Payload |
|---|---|
| `PATCH /apis/web/v1/album/{id}` | `{"is_various_artists": true}` |
| `PATCH /apis/web/v1/{kind}/{id}/aliases/primary` | `{"alias": "…"}` |
| `POST /apis/web/v1/track/{id}/artists` | `{"artist_ids": [1, 2]}` |
| `PATCH /apis/web/v1/track/{id}/artists/{artist_id}` | `{"is_primary": true}` |
| `PATCH /apis/web/v1/album/{id}/artists/{artist_id}` | `{"is_primary": true}` |
| `POST /apis/web/v1/listens` | `{"track_id": 446, "unix": 1700000000, "client": "…"}`, `201` |

`PATCH /album/{id}` answers `400 no updatable fields provided` when the body
carries nothing it knows. MusicBrainz IDs are set on the server, see
[Setting a MusicBrainz ID](/reference/commands#setting-a-musicbrainz-id).

Aliases are added and removed on the server — see
[Adding an alias](/reference/commands#adding-an-alias) and
[Removing an alias](/reference/commands#removing-an-alias). This API only decides
which of them is the display name.

`POST /listens` adds a listen with the timestamp you give it — the way to write
history that a scrobbler never reported. Posting the same track and timestamp
twice is accepted and changes nothing.

Removing or overwriting an item is not in this API at all: there is no `DELETE`
and no merge, and the MusicBrainz ID is set on the server as well. See
[Commands](/reference/commands) and [Editing Data](/guides/editing).

## Account

| Request | Payload / Answer |
|---|---|
| `PATCH /apis/web/v1/user/apikeys/{id}` | `{"label": "…"}` |

Signing in and out happens in the web interface — `/login` and `/logout` — and is
not part of this API. Nothing here changes the account itself: the name is
[renamed on the server](/reference/commands#renaming-the-user), the password is
[reset there](/reference/commands#resetting-the-password) or changed in the web
interface under *Settings*, which asks for the current one. Keys are created and
removed on the server too — `raigeki add-apikey`, `raigeki list-apikeys`,
`raigeki delete-apikey`, see
[Managing API keys](/reference/commands#managing-api-keys); this API lists them
and relabels them.

## Images

Stored pictures are served from `/image/{image_id}/{size}.webp`, where `image_id`
is the UUID from the `image` object of an artist or album. The sizes are
`64x64`, `128x128`, `300x300`, `640x640` and `1000x1000`; the JSON names them
`xs`, `small`, `medium`, `large` and `xl`.

Answers carry `Cache-Control: public, max-age=2592000`. A missing picture is
looked up again from the configured sources; if none delivers, a grey
placeholder SVG comes back with `no-store` instead of a `404`. An unknown size
name (`large.webp` instead of `640x640.webp`) is `500`, because the size is
parsed before the cache is asked.

Uploading a picture is not part of the API: the artwork forms on the artist and
album pages do that, and they need a session. The API only serves what is stored
there.

## ListenBrainz

| Request | Notes |
|---|---|
| `POST /apis/listenbrainz/1/submit-listens` | the usual ListenBrainz payload with `listen_type` `single`, `import` or `playing_now`, answers `{"status": "ok"}` |
| `GET /apis/listenbrainz/1/validate-token` | `{"code": 200, "message": "Token valid.", "valid": true, "user_name": "…"}` |

Raigeki reads `artist_name`, `track_name`, `release_name` and the MBIDs from
`additional_info` and `mbid_mapping`. See the [scrobbler guide](/guides/scrobbler)
for how to point a client at it.

## Status codes

| Code | When |
|---|---|
| `200` | read, replace, log in |
| `201` | created: alias, API key, listen |
| `204` | done: update, delete, logout |
| `400` | a path parameter or the payload does not fit |
| `401` | no or wrong credentials |
| `404` | the item does not exist (reads only, see above) |
| `500` | the database or the image cache failed |
