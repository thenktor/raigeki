---
title: Setting up the Scrobbler
description: How to relay listens submitted to Raigeki to another ListenBrainz compatible server.
weight: 30
---

To use the ListenBrainz API, you need to get your generated API key from the UI. The API key is what you will use as the ListenBrainz token.

First, open the settings in your Raigeki instance by clicking on the settings icon or pressing `\`.

Then, you can navigate to the account tab and log in using the default credentials `admin` and `changeme`, or the credentials you supplied when first running Raigeki using the `RAIGEKI_DEFAULT_USERNAME` and `RAIGEKI_DEFAULT_PASSWORD` environment variables.

{{< caution >}}
Be sure to change the username and password after logging in for the first time if you used the defaults.
{{< /caution >}}

After logging in, open the settings menu again and find the `API Keys` tab. On this tab, you will find the automatically generated API key.

{{< note >}}
If you are not running Raigeki on an `https://` connection or `localhost`,  the click-to-copy button will not work. Instead, just click on the key itself to highlight and copy it.
{{< /note >}}

Then, direct any application you want to scrobble data from to `{your_raigeki_address}/apis/listenbrainz/1` (or `{your_raigeki_address}/apis/listenbrainz` for some applications) and provide the API key from the UI as the token.

## Set up a relay

Raigeki allows you to relay listens submitted via the ListenBrainz-compatible API to another ListenBrainz-compatible server.
In order to use this feature, all you need to do is set the `RAIGEKI_ENABLE_LBZ_RELAY`, `RAIGEKI_LBZ_RELAY_URL`, and `RAIGEKI_LBZ_RELAY_TOKEN` variables in your environment.
After setting these variables, be sure to restart your Raigeki instance to apply the settings.

Once the relay is configured, Raigeki will automatically forward any requests it receives on `/apis/listenbrainz/1` to the URL provided in the configuration.

{{< note >}}
`RAIGEKI_LBZ_RELAY_URL` needs the full path to the ListenBrainz API of the server you relay to, including the version segment, because Raigeki appends `/submit-listens` to it.
It defaults to `https://api.listenbrainz.org/1`, so relaying to the main ListenBrainz instance only needs `RAIGEKI_ENABLE_LBZ_RELAY=true` and `RAIGEKI_LBZ_RELAY_TOKEN`.
{{< /note >}}

