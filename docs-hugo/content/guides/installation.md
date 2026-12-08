---
title: Installation
description: Guide on how to install Raigeki to start tracking your listening history.
weight: 10
---

## Build from source

**Note that no support is provided when running Raigeki built from source.**

Raigeki is written in pure Go: image processing (including WebP) needs no C libraries, and the web UI is rendered by the Go binary itself, so no Node.js toolchain is involved either. All you need is a Go toolchain and `make`:

- Go **1.27.1 or newer** — the version the module declares. Distro packages are usually older, so install it from [go.dev/dl](https://go.dev/dl/) or your language version manager of choice.
- `make` and a POSIX shell, both present on a normal build machine. On a minimal Debian/Ubuntu system `apt install make git` closes the gap.

Then, clone the repository and execute the build command using the included Makefile:

```sh
git clone https://github.com/thenktor/raigeki && cd raigeki
make build
```

When the build is finished, the binary for your platform is in `bin/`:

```sh
./bin/linux-amd64/raigeki   # or darwin-arm64, freebsd-amd64
```

`make build` covers all four targets, including the Windows `.exe`; `make linux`, `make darwin`, `make freebsd` and `make windows` build a single one.

Then, navigate your browser to `localhost:4110` to enter your Raigeki instance.

## Release archives

The archives are built on a machine with the toolchain and then copied to the target host:

```sh
make release                                   # vet, tests, all four builds, tar/raigeki-<os>-<arch>.tar.xz
scp tar/raigeki-linux-amd64.tar.xz server:      # or freebsd-amd64, darwin-arm64, windows-amd64
ssh server
tar -xf raigeki-linux-amd64.tar.xz
cd raigeki-linux-amd64
sudo ./install.sh
```

The installer creates a dedicated `raigeki` user, puts the binary in
`/usr/local/bin`, creates `/var/db/raigeki` and sets up the service: on linux a
systemd unit that reads its environment from `/etc/default/raigeki` (or an
`init.d` script on OpenRC systems), on freebsd an `rc.d` script that reads
`/usr/local/etc/raigeki.env`. Enable the service with `systemctl enable --now
raigeki` or `sysrc raigeki_enable=YES && service raigeki start`.

## Commands

Without an argument the binary starts the server. `raigeki help` lists what else
it can do:

```
  raigeki [serve]          start the server
  raigeki <command> [flags]

commands:
  version               print the version and the commit it was built from
  reset-password        generate a new admin password and invalidate the sessions
  set-mbid              set the MusicBrainz ID of an artist, album or track
  list-apikeys          list the api keys with their id
  delete-apikey         delete an api key, needs -id
  delete-artist         delete an artist, its albums and their listens, needs -id
  delete-album          delete an album with its tracks and their listens, needs -id
  delete-track          delete a track with its listens, needs -id
  delete-alias          delete one alias of an artist, album or track
  remove-track-artist   take one artist off a track
  delete-listen         delete one listen, needs -track-id and -timestamp
  delete-listen-range   delete the listens of a track in a range, needs -track-id, -after, -before
  merge-artist          merge the artist -from-id into -into-id and delete the former
  merge-album           merge the album -from-id into -into-id and delete the former
  merge-track           merge the track -from-id into -into-id and delete the former
  purge-artist-images   forget the stored artist pictures
  purge-album-images    forget the stored album covers
  purge-database        delete all listening data, keep users and keys
```

## Checking the version

The binary knows what it was built from. Without arguments it starts the
server; with `version` it prints one line and exits:

```sh
raigeki version
Raigeki v0.4.0 (f820fbb-dirty)
```

The commit is appended only when it tells you something the version does not
already say, so a release built from the tag prints just `Raigeki v0.4.0`. The
same line is the first entry in the log at every start, which makes it easy to
compare what a running instance uses with the file in `/usr/local/bin`.

## Resetting the password

If you lose the admin password, run the binary with the `reset-password`
argument on the server, as the user that owns the database directory:

```sh
sudo -u raigeki raigeki reset-password
```

It generates a new random password, prints it to the log and invalidates all
existing sessions.

## Deleting a single item

Artists, albums and tracks are deleted on the server, not over the API — a delete
takes their albums, tracks and listens with it:

```sh
sudo -u raigeki raigeki delete-artist -id 42
sudo -u raigeki raigeki delete-album -id 153
sudo -u raigeki raigeki delete-track -id 446
```

`-id` is the number in the URL of the page in the web interface. Each command
names the item and what goes with it, asks for the word `DELETE`, and takes
`-force` to skip the question:

```sh
sudo -u raigeki raigeki delete-track -id 446 -force
```

The server can keep running while you do this — SQLite runs in WAL mode, so a
second process may write while the server reads. What the server caches in
memory is not touched: the numbers on `/stats` may stay old for up to 30 minutes.

## Removing an alias

Aliases are what Raigeki shows and what it matches submitted listens against.
One can be removed on the server:

```sh
sudo -u raigeki raigeki delete-alias -kind artist -id 42 -alias "Gamma Ray"
```

`-kind` is `artist`, `album` or `track`, `-alias` the spelling exactly as it is
stored — fetch it with `GET /apis/web/v1/{kind}/{id}/aliases` if you are unsure
about the characters. The command asks for the word `DELETE`, `-force` skips it.

The display name is not an alias that can be removed; make another alias primary
first, or the entry would be left without a name.

## Taking an artist off a track

A track can have several artists; one of them is the primary one. An artist is
taken off a track on the server:

```sh
sudo -u raigeki raigeki remove-track-artist -track-id 944 -artist-id 224
```

The primary artist cannot be removed — make another one primary first
(`PATCH /apis/web/v1/track/{id}/artists/{artist_id}` with `{"is_primary": true}`),
otherwise the track would be left without a name. If the artist had no other
track, the artist itself is deleted with the last link. The command asks for the
word `DELETE`, `-force` skips it.

## Deleting a single listen

One listen is identified by its track and its timestamp:

```sh
sudo -u raigeki raigeki delete-listen -track-id 446 -timestamp 1135024438
```

`-timestamp` is in seconds since the epoch, exactly as stored — no rounding, no time
zone. `GET /apis/web/v1/listens` and the JSON export both show the timestamp of
every listen. The command names the track and the time in UTC, asks for the word
`DELETE`, and refuses when there is no such listen. `-force` skips the question.

## Setting a MusicBrainz ID

Raigeki learns MusicBrainz IDs from the listens it receives. To set one by hand —
because the client sends none, or because it sent the wrong one:

```sh
sudo -u raigeki raigeki set-mbid -kind album -id 153 -mbid fb96a21d-1558-46b7-be4e-cd69317e1bad
```

`-kind` is `artist`, `album` or `track`, `-mbid` must be a UUID. The command names
the item and the value it currently has, asks for the word `SET`, and refuses an
ID that another item of the same kind already carries — MusicBrainz IDs are
unique per kind.

For an album this sets the **release** ID, not the release group. The stored
release group belongs to the old release, so it is dropped; the backfill looks up
the group of the new release on the next start (only if MusicBrainz is enabled).
Sending the same ID again changes nothing and keeps the group.

## Managing API keys

The keys are listed with their id, which is what the delete command needs:

```sh
sudo -u raigeki raigeki list-apikeys
ID  LABEL      USER  CREATED (UTC)        KEY
1   Default    1     2026-12-04 10:23:21  RYVkhhU2Qn2kvilvHTOxCUhR0iEJzA7tOVT4SXV4cunS7ctS
2   Navidrome  1     2026-12-04 14:31:47  HLtfmFmo6f8Qt8fzln1IbJPMFSVjg9e3y2sEEB7WB--vebf8
```

To revoke one — for example because a device is gone — delete it by that id:

```sh
sudo -u raigeki raigeki delete-apikey -id 2
```

The command names the label and warns that a client using the key stops working,
asks for the word `DELETE` and takes `-force`. New keys are created in the web
interface under *Settings → API keys*, a session is needed for that.

## Deleting a range of listens

Everything a track has in a time range is deleted with both bounds given:

```sh
sudo -u raigeki raigeki delete-listen-range -track-id 446 \
    -after 2005-12-01 -before 2006-01-01
```

`-after` and `-before` are **both required** — an open end would delete the whole
history of the track on a typo. Both bounds are **included**, `-before 2006-01-01`
therefore removes everything up to and including `2006-01-01 00:00:00`.

**Times are UTC.** The bounds accept three notations, all read as UTC unless an
offset is given:

| Notation | Example |
|---|---|
| date | `2005-12-01` (means `2005-12-01 00:00:00 UTC`) |
| date and time | `"2005-12-01 20:33:58"` |
| RFC 3339 with offset | `2005-12-01T20:33:58Z` or `2005-12-01T21:33:58+01:00` |

The command says how many listens it is about to delete, asks for the word
`DELETE` and takes `-force`. A range without a listen in it is refused, a reversed
range (`-after` later than `-before`) as well.

## Merging two items

A merge keeps the item in `-into-id` and deletes the one in `-from-id`, after
moving what hangs on it over:

```sh
sudo -u raigeki raigeki merge-artist -into-id 42 -from-id 17
sudo -u raigeki raigeki merge-album  -into-id 153 -from-id 210
sudo -u raigeki raigeki merge-track  -into-id 446 -from-id 512
```

For artists and albums `-replace-image` takes the artwork of the merged-in item
instead of keeping the one of the target. The command asks for the word `MERGE`;
`-force` skips it.

The aliases of the merged-in item are **not** moved — they are deleted with it.
If the other spellings should stay, add them to the target first. Merging an item
into itself is refused, because that deletes it.

## Deleting all listening data

To start over, delete the listens and with them every track, album and artist:

```sh
sudo -u raigeki raigeki purge-database
```

It tells you how many listens are about to go and asks for the word `PURGE`.
With `-force` it does not ask, which is what you want in a script:

```sh
sudo -u raigeki raigeki purge-database -force
```

Users, password hashes, API keys and settings are kept, so you do not have to
log in again afterwards. Stop the server first if you want the web UI to notice
the empty library right away; it picks the data up again on the next start.

## Deleting the stored pictures

If you want to get rid of the artwork without touching the listening data, there
are two commands for that:

```sh
sudo -u raigeki raigeki purge-artist-images
sudo -u raigeki raigeki purge-album-images
```

Each one forgets the pictures in the database and deletes the files from the
image cache, so Raigeki looks them up again the next time they are needed. They
ask for the word `PURGE` as well, and take `-force` to skip the question:

```sh
sudo -u raigeki raigeki purge-album-images -force
```

Pictures you have uploaded yourself are forgotten by this too — they are not
stored anywhere else.
