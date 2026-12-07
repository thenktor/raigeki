---
title: Navidrome Quickstart
description: How to set up Raigeki to work with your Navidrome instance.
weight: 10
---

## Configure Raigeki

Raigeki needs the address of your Navidrome instance and credentials for its Subsonic API. Both are environment variables:

```sh
RAIGEKI_SUBSONIC_URL=https://navidrome.mydomain.com # the url to your navidrome instance
RAIGEKI_SUBSONIC_PARAMS=apiKey=<navidrome_api_key>
```

How you set them depends on how you run Raigeki: on a systemd host the service reads
`/etc/default/raigeki`, on FreeBSD `/usr/local/etc/raigeki.env`. Restart Raigeki afterwards.
Optional settings such as `RAIGEKI_DEFAULT_THEME=black` go into the same file, the
[configuration reference](/reference/configuration) lists all of them.

### How do I get the Subsonic params?

Navidrome accepts an API key, and that is the least fragile way to let Raigeki in: an
API key does not expire, and it does not break when you change your password. Open
the user menu in Navidrome and go to **Players & API keys**, create a key (it starts
with `nds_`) and hand it to Raigeki:

```
RAIGEKI_SUBSONIC_PARAMS=apiKey=nds_XXXXXXXXXXXXXXXXXXXXXX
```

Do not add `u`, `t` or `s` next to `apiKey`, Navidrome rejects the request with
error 43 if more than one authentication method is present.

Without an API key, you can copy a token and salt instead. Sign into Navidrome, press
F12 to get to the developer options and navigate to the **Network** tab. Find a
`getCoverArt` request (there should be a lot on the home page) and look for the part
of the URL that looks like `u=<username>&t=<random_string>&s=<small_random_string>`.
This is what you need to copy and provide to Raigeki. The token depends on the salt,
so both parts are needed and the pair stops working once your password changes.
{{< note >}}
If you don't want to use Navidrome to provide images to Raigeki, you can skip the `RAIGEKI_SUBSONIC_URL` and `RAIGEKI_SUBSONIC_PARAMS`
variables entirely.
{{< /note >}}

## Configure Navidrome

You have to provide Navidrome with the environment variables `ND_LISTENBRAINZ_ENABLED=true` and
`ND_LISTENBRAINZ_BASEURL=<your_raigeki_url>/apis/listenbrainz/1`. The place where you edit these environment variables will change
depending on how you have chosen to deploy Navidrome.

## Enable ListenBrainz in Navidrome

In Navidrome, click on **Settings** in the top right, then click **Personal**.

Here, you will see that **Scrobble to ListenBrainz** is turned off. Flip that switch on.
![navidrome listenbrainz switch screenshot](/images/navidrome_lbz_switch.png)

When you flip it on, Navidrome will prompt you for a ListenBrainz token. To get this token, open your Raigeki page and sign in.
Open the settings from the sidebar and use the **API keys** section: enter a label, press **Create key** and copy the key
that appears. Raigeki does not create a key on its own.

After hitting **Save** in Navidrome, your listen activity will start being sent to Raigeki as you listen to tracks.

Happy scrobbling!
