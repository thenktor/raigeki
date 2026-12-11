---
title: Setting up the Scrobbler
description: How to log in, get an API key and configure your music server to scrobble to Raigeki.
weight: 30
---

Scrobbles reach Raigeki through a ListenBrainz-compatible API, so any client or
music server that can submit to a custom ListenBrainz server can submit here.

## Log in

Raigeki has no separate admin area: the left sidebar carries the navigation, and
**Settings** sits at its bottom, above **Log in**. The login form is also
reachable directly at `/login`.

On a fresh instance the account is `admin` with the password `changeme`, unless
you set `RAIGEKI_DEFAULT_USERNAME` and `RAIGEKI_DEFAULT_PASSWORD` before the first
start.

{{< caution >}}
Change the password right after the first login if you kept the default, under
*Settings → Account*.
{{< /caution >}}

## Create an API key

The API key is what you hand to your music server as the ListenBrainz token.
Raigeki does not generate one on its own — you create as many as you need, which
makes it easy to tell them apart later.

1. Open **Settings** and find the *API keys* section.
2. Enter a label, for example `navidrome`, and press **Create key**.
3. The new key appears in the list and is shown in full. There is no copy
   button; select the key and copy it with your usual shortcut (on a plain
   `http://` connection the browser blocks the clipboard API anyway).

[![The API keys section of the settings page](/images/api-keys.png)](/images/api-keys.png)

The list keeps every key with its label and creation date, so a key you no
longer need can be deleted without affecting the others.

## Point your client at Raigeki

Use the API key as the token, and as the ListenBrainz API URL the address that
your application expects:

- `{your_raigeki_address}/apis/listenbrainz/1` — what most applications want
- `{your_raigeki_address}/apis/listenbrainz` — the same without the version, for
  the few applications that want the path without it, e.g.
  [Lyrion](https://lyrion.org/)

The [Navidrome quickstart](/quickstart/navidrome) walks through this for a concrete server.

## Set up a relay

Raigeki can forward every listen it receives to another ListenBrainz-compatible
server, which lets you try it without replacing your current scrobbler.

Set `RAIGEKI_ENABLE_LBZ_RELAY=true` and `RAIGEKI_LBZ_RELAY_TOKEN` in your
environment, then restart Raigeki. Once enabled, submissions to
`/apis/listenbrainz/1` are forwarded to the relay target.

{{< note >}}
`RAIGEKI_LBZ_RELAY_URL` needs the full path to the ListenBrainz API of the server
you relay to, including the version segment, because Raigeki appends
`/submit-listens` to it. It defaults to `https://api.listenbrainz.org/1`, so
relaying to the main ListenBrainz instance only needs
`RAIGEKI_ENABLE_LBZ_RELAY=true` and `RAIGEKI_LBZ_RELAY_TOKEN`.
{{< /note >}}
