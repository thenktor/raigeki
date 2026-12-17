---
title: Importing Data
description: How to import your existing listening history from other services into Raigeki.
weight: 20
---

Raigeki currently supports the following sources to import data from:

- Spotify
- Maloja
- LastFM (using https://lastfm.ghan.nl/export/)
- ListenBrainz
- Raigeki itself, using the export from the settings page

{{< note >}}
ListenBrainz and LastFM imports can take a long time for large imports because MusicBrainz requests are throttled to 0.5 per second. If you want these imports to go faster, you can [disable MusicBrainz](/reference/configuration/#raigeki_disable_musicbrainz) in the config while running the importer.
However, this means that artist aliases will not be automatically fetched for imported artists.
You can also use [your own MusicBrainz mirror](https://musicbrainz.org/doc/MusicBrainz_Server/Setup) and [disable MusicBrainz rate limiting](/reference/configuration/#raigeki_musicbrainz_rate_limit) in the config if you want imports to be faster.
{{< /note >}}

## Where import files go

Every importer reads from the `import` directory inside the [database
directory](/reference/configuration/#raigeki_db_dir), which is
`/var/db/raigeki/import` by default. Raigeki creates that directory on start if
it is missing, so you can also create it yourself and drop the files in. The
settings page shows the path of your running instance under *Data*.

Put the file there and restart Raigeki. A file that has been imported is moved
to `import_complete` in the same directory, so it is not imported a second time
on the next start.

## Spotify

To get your data from Spotify, you first need to request your extended streaming history from [the Spotify privacy page](https://www.spotify.com/us/account/privacy/).
The export could take up to 30 days, according to Spotify. Then, all you have to do is put the `.json` files from your data export into the `import` folder in your database directory, and restart Raigeki. The data import will then start automatically.

Raigeki relies on file names to find files to import. If the files aren't being imported automatically, make sure they contain `Streaming_History_Audio` in the file name.

![The Spotify data export page](/images/spotify_export.png)

## Maloja

You can download your data from Maloja by clicking the `Export` button under Download Data on the `/admin_overview` page of your Maloja instance.
Then, put the resulting `.json` file into the `import` folder in your database directory, and restart Raigeki. The data import will then start automatically.

Raigeki relies on file names to find files to import. If the files aren't being imported automatically, make sure they contain `maloja` in the file name.

{{< note >}}
Maloja may have missing or inconsistent track duration information, which means that the 'Hours Listened' statistic may be incorrect after a Maloja import. However, track durations will be filled in as you submit listens using the API.
{{< /note >}}

## LastFM

First, create an export file using [this tool from ghan.nl](https://lastfm.ghan.nl/export/) in JSON format. Then, place the resulting file into the `import` folder in your database directory.
Once you restart Raigeki, it will automatically detect the file as a Last FM import, and begin adding your listen activity immediately.

Raigeki relies on file names to find files to import. If the files aren't being imported automatically, make sure they contain `recenttracks` in the file name.

{{< note >}}
LastFM exports do not include track duration information, which means that the 'Hours Listened' statistic may be incorrect after importing.
However, track durations will be filled in as you submit listens using the API.
{{< /note >}}

## ListenBrainz

Create a ListenBrainz export file using [the export tool on the ListenBrainz website](https://listenbrainz.org/settings/export/). Then, place the resulting `.zip` file into the `import`
folder in your database directory. Once you restart Raigeki, your ListenBrainz activity will immediately start being imported.

Raigeki relies on file names to find files to import. If the files aren't being imported automatically, make sure they contain `listenbrainz` in the file name.

## Raigeki

Raigeki can export its own data as JSON: open the settings page and use
**Export all data** under *Data*, or open `/settings/export` while signed in. It
is an action of the page, not an endpoint of the API: the file needs the session
cookie, and a scrobbler key cannot download the library. The resulting file
contains all listens, artists, albums and tracks.

To import such a file, place it into the `import` folder in your database
directory and restart Raigeki. Files exported by Koito before the rename work as
well, so an old backup stays usable.

Raigeki relies on file names to find files to import. If the file isn't being
imported automatically, make sure it contains `raigeki` in its name.
