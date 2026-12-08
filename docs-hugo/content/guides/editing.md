---
title: Editing Data
description: How to change the artwork of an artist or album in your Raigeki instance.
weight: 40
---

Raigeki lets you correct what your music server got wrong: artwork, aliases,
artist associations, MusicBrainz IDs, and duplicate items.

This page covers the artwork. Alias spellings, MusicBrainz IDs, merging and
deleting are commands on the server, see [Commands](/reference/commands). Which
alias is the display name and which artist is the primary one are endpoints of
the [HTTP API](/reference/api). See
[Setting up the Scrobbler](/guides/scrobbler) if you need an account.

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
