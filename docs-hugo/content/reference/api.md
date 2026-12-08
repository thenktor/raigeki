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
| Session | `POST /apis/web/v1/login`, then send the cookie |
| Nothing | reading is public unless `RAIGEKI_LOGIN_GATE=true` is set |

Reading (`GET`) is open by default, so a dashboard or a widget can use it without
credentials. Everything that changes data needs an API key or a session. With
`RAIGEKI_LOGIN_GATE=true` reading needs one as well; the answer is then
`401 unauthorized`.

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
| `GET /apis/web/v1/stats` | listen, track, album and artist counts plus averages |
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
| `PATCH /apis/web/v1/artist/{id}` | `{"mbid": "…"}` |
| `PATCH /apis/web/v1/album/{id}` | `{"mbid": "…", "is_various_artists": true}` |
| `PATCH /apis/web/v1/track/{id}` | `{"mbid": "…"}` |
| `POST /apis/web/v1/{kind}/{id}/aliases` | `{"alias": "…"}`, `201` |
| `DELETE /apis/web/v1/{kind}/{id}/aliases` | `{"alias": "…"}` |
| `PATCH /apis/web/v1/{kind}/{id}/aliases/primary` | `{"alias": "…"}` |
| `POST /apis/web/v1/track/{id}/artists` | `{"artist_ids": [1, 2]}` |
| `DELETE /apis/web/v1/track/{id}/artists/{artist_id}` | — |
| `PATCH /apis/web/v1/track/{id}/artists/{artist_id}` | `{"is_primary": true}` |
| `PATCH /apis/web/v1/album/{id}/artists/{artist_id}` | `{"is_primary": true}` |
| `PATCH /apis/web/v1/{kind}/{id}/image` | multipart upload, field `image` |
| `POST /apis/web/v1/listens` | `{"track_id": 446, "unix": 1700000000, "client": "…"}`, `201` |
| `DELETE /apis/web/v1/listens?track_id=446&unix=1700000000` | — |

`PATCH {kind}/{id}` answers `400 no updatable fields provided` when the body
carries nothing it knows, and `400 provided musicbrainz id is invalid` for a
string that is not a UUID.

An alias that is already the display name can be posted again without an error,
a missing `alias` is `400 alias must be provided`.

`POST /listens` adds a listen with the timestamp you give it — the way to write
history that a scrobbler never reported. Posting the same track and timestamp
twice is accepted and changes nothing.

### Deleting and merging are not part of the API

Artists, albums and tracks are deleted and merged on the server, not over HTTP:

```sh
sudo -u raigeki raigeki delete-artist -id 42
sudo -u raigeki raigeki merge-artist  -into-id 42 -from-id 17
```

The family is `delete-artist`, `delete-album`, `delete-track`, `merge-artist`,
`merge-album` and `merge-track`; each command names the items and what goes with
them, asks for a word to confirm and takes `-force` to skip the question. See
[Deleting a single item](/guides/installation#deleting-a-single-item) and
[Merging two items](/guides/installation#merging-two-items).

That is not a limitation of the transport: neither is a single row.

- Deleting an **artist** also deletes every album where that artist is the last
  one, together with all of its tracks and their listens. A trigger
  (`trg_delete_orphan_releases`) does this, not the handler.
- Deleting an **album** removes its tracks and their listens.
- Deleting a **track** removes its listens; if it was the last track of the
  album, the album goes as well.
- A **merge** moves the children of one item to the other, deletes the first
  with its aliases and then cleans up across the whole database: tracks without
  listens and artists without tracks disappear, and albums that lose their last
  artist disappear with them. That is why a merge can remove items that have
  nothing to do with the two IDs in the request.

Only the deletes that belong to editing stay in the API: aliases, an artist on a
track and a single listen. Read [Editing Data](/guides/editing) before you use
them; there is no undo.

## Account

| Request | Payload / Answer |
|---|---|
| `POST /apis/web/v1/login` | `{"username": "…", "password": "…", "remember_me": false}`, sets the session cookie, `204` |
| `POST /apis/web/v1/logout` | `204` |
| `PATCH /apis/web/v1/user` | `{"username": "…", "password": "…"}`, both optional |
| `POST /apis/web/v1/user/apikeys` | `{"label": "…"}`, `201` with the new key in the answer |
| `PATCH /apis/web/v1/user/apikeys/{id}` | `{"label": "…"}` |
| `DELETE /apis/web/v1/user/apikeys/{id}` | `204` |

A wrong password is `401 invalid credentials`. The key is only shown in the
answer to `POST /user/apikeys` and in `GET /user/apikeys`.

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

`PATCH {kind}/{id}/image` uploads a new picture as `multipart/form-data` with the
field `image` (PNG, JPEG, WebP or GIF, at most 8 MB). The old file is deleted.
The answer is `{"success": true, "image": "<uuid>"}`.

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
