---
title: Editing Data
description: How to edit artist, album, and track information in your Raigeki instance.
weight: 40
---

Raigeki lets you correct what your music server got wrong: artwork, aliases,
artist associations, MusicBrainz IDs, and duplicate items.

You have to be logged in either way. See the [Setting up the Scrobbler](/guides/scrobbler) guide if you need an account.

{{< note >}}
The artwork forms are part of the web interface. Everything else — aliases,
artist associations, MusicBrainz IDs, merging and deleting — is only exposed by
the JSON API at the moment, so those parts of this page use `curl`. The
[endpoints](/guides/editing#metadata-via-the-api) take your API key from the settings page.
{{< /note >}}

## Artwork

Open an artist or album page while logged in and scroll to the bottom: a
collapsed **Edit** section holds the artwork forms. Open it, drag an image file
onto the drop area or pick one with the file chooser, then press **Upload**.

[![The opened Edit section at the bottom of an artist page, with the drop area, the Upload button and the Reset image button](/images/artist-page-botttom.webp)](/images/artist-page-botttom.webp)

The **Reset image** button removes the current artwork and asks the enabled
image sources (Deezer, Cover Art Archive, Last.fm, Subsonic) for a fresh one. If
none of them returns an image, the item falls back to a placeholder.

PNG, JPEG, WebP and GIF up to 8 MB are accepted; Raigeki converts the upload to
WebP and stores it in the local image cache. Artwork can only be changed on
artist and album pages, because the image of a track is the image of its album.

## Metadata via the API

The editing endpoints live under `/apis/web/v1` and authenticate with the API
key from the settings page. The [HTTP API reference](/reference/api) lists every
endpoint with its parameters:

```sh
export RAIGEKI=http://localhost:4110
export KEY=<your api key>

curl -H "Authorization: Token $KEY" -H "Content-Type: application/json" \
     -X PATCH "$RAIGEKI/apis/web/v1/artist/42" -d '{"mbid": "e9d4b3c0-…"}'
```

The same endpoints exist for `album` and `track`; replace the path segment
accordingly.

| What | Request |
|---|---|
| Set the MusicBrainz ID | `PATCH /apis/web/v1/{kind}/{id}` with `{"mbid": "…"}` |
| Add an alias | `POST /apis/web/v1/{kind}/{id}/aliases` with `{"alias": "…"}` |
| Make an alias the display name | `PATCH /apis/web/v1/{kind}/{id}/aliases/primary` with `{"alias": "…"}` |
| Add an artist to a track | `POST /apis/web/v1/track/{id}/artists` with `{"artist_ids": [1, 2]}` |
| Make an artist the primary one | `PATCH /apis/web/v1/track/{id}/artists/{artist_id}` with `{"is_primary": true}` |

Aliases are what the interface shows and what Raigeki matches submitted listens
against, so they are also the way to make non-latin titles searchable. Removing
one is a command on the server:
[Removing an alias]({{< relref "/guides/installation#removing-an-alias" >}}).
Taking an artist off a track is one as well:
[Taking an artist off a track]({{< relref "/guides/installation#taking-an-artist-off-a-track" >}}).

MusicBrainz IDs must be unique among items of the same kind; reusing one that
already belongs to another artist, album or track is rejected.

## Merging

Merging assigns every child of one item (artists: albums, tracks and listens;
albums: tracks and listens; tracks: listens) to another item and deletes the
former. It runs on the server, not over the API:

```sh
# merge track 17 into track 12; 12 keeps its own artwork
sudo -u raigeki raigeki merge-track -into-id 12 -from-id 17
```

`merge-artist` and `merge-album` take `-replace-image` if the artwork of the
merged-in item should win. Each command asks for the word `MERGE`, `-force` skips
it. See [Merging two items]({{< relref "/guides/installation#merging-two-items" >}}).

The aliases of the merged-in item are deleted with it, not moved over. And a
merge cleans up afterwards across the whole database: tracks without listens and
albums that lost their last artist disappear with it — the
[HTTP API reference](/reference/api#deleting-and-merging-are-not-part-of-the-api)
spells that out.

{{< danger >}}
Merging cannot be undone. Check both IDs before you run it.
{{< /danger >}}

## Deleting

Artists, albums and tracks are deleted on the server, not over the API:

```sh
sudo -u raigeki raigeki delete-artist -id 42
```

`delete-album` and `delete-track` work the same way. Each one names the item and
what goes with it, asks for the word `DELETE` and takes `-force`. See
[Deleting a single item]({{< relref "/guides/installation#deleting-a-single-item" >}}).

This removes the item together with all of its children and their listens — and
with more than you may expect: deleting an artist also deletes every album where
that artist was the last one. The
[HTTP API reference](/reference/api#deleting-and-merging-are-not-part-of-the-api)
spells out what a delete and a merge take with them.

{{< danger >}}
Deleting cannot be undone. If you want to delete all listening data instead of a
single item, run `raigeki purge-database` on the server — see
[Deleting all listening data]({{< relref "/guides/installation#deleting-all-listening-data" >}}).
{{< /danger >}}
