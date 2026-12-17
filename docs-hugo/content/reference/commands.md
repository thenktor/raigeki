---
title: Commands
description: What the raigeki binary does besides starting the server, and how the maintenance commands behave.
weight: 15
---

`raigeki server` starts the server. The same binary also carries the maintenance
commands: everything that removes or overwrites data lives here, not in the API,
so it can only be reached with access to the server and its database. Called
without a command it prints the overview; `raigeki help` prints it as well:

```
  raigeki server           start the server
  raigeki <command> [flags]

commands:
  version               print the version and the commit it was built from
  check                 report rows the cleanup missed and check the listen counters
  backup                write a copy of the database into a directory
  restore               replace the database with a backup, needs -file

  reset-password        generate a new admin password and invalidate the sessions
  rename-user           rename the admin user

  add-apikey            create an api key and print it
  list-apikeys          list the api keys with their id
  rename-apikey         change the label of an api key
  delete-apikey         delete an api key, needs -id

  add-alias             add a spelling to an artist, album or track
  set-primary-alias     make an alias the name that is shown
  delete-alias          delete one alias of an artist, album or track

  ignore-artist         drop the scrobbles of an artist instead of storing them
  list-ignored-artists  list the artists whose scrobbles are dropped
  unignore-artist       store the scrobbles of an artist again, needs -id
  add-track-artist      link artists to a track, and to its album
  set-primary-artist    credit an artist first on a track or an album
  move-to-artist        move a track or an album to one artist
  remove-track-artist   take one artist off a track
  remove-album-artist   take one artist off an album and its tracks

  set-duration          overwrite the duration of a track
  set-mbid              set the MusicBrainz ID of an artist, album or track
  set-various-artists   mark an album as a various artists release
  move-to-album         move a track to another album

  add-listen            add one listen, needs -track-id and -timestamp
  delete-listen         delete one listen, needs -track-id and -timestamp
  delete-listen-range   delete the listens of a track in a range, needs -track-id, -after, -before

  delete-artist         delete an artist, its albums and their listens, needs -id
  delete-album          delete an album with its tracks and their listens, needs -id
  delete-track          delete a track with its listens, needs -id

  merge-artist          merge the artist -from-id into -into-id and delete the former
  merge-album           merge the album -from-id into -into-id and delete the former
  merge-track           merge the track -from-id into -into-id and delete the former

  find-duplicates       report entries that differ only in spelling
  fix-album-titles      correct album names that are only their track's name
  cleanup-by-subsonic   delete entries without listens that the music server does not know

  purge-artist-images   forget the stored artist pictures
  purge-album-images    forget the stored album covers
  purge-database        delete all listening data, keep users and keys
```

Call a command without a flag it needs, and it prints what it takes: the call
with the flags it cannot do without, and every flag with its meaning.

A command that changes data names what it is about to do and asks for a word:
`DELETE` for the delete commands, `MERGE` for a merge, `SET` for setting a
MusicBrainz ID, `PURGE` for the commands that wipe whole tables. `-force` skips
the question, which is what you want in a script. Nothing here has an undo.

Run the commands as the user that owns the database directory. Raigeki refuses
to open a database that belongs to someone else and names the owner: SQLite writes
the write-ahead log next to it, those files inherit the ownership of the process,
and one run as root is enough to leave the service user locked out of its own
library.

```sh
doas -u raigeki raigeki <command>
```

That needs one line in `doas.conf`, for example `permit :wheel as raigeki`.

They work while the server runs: SQLite runs in WAL mode, so a second process may
write while the server reads, and the pages that show counts read them from the
database on every request. The one place that does not notice a command is the
JSON `/stats` endpoint, which keeps its answer for 30 minutes.

## Checking the version

The binary knows what it was built from. `server` starts the server; with
`version` it prints one line and exits:

```sh
raigeki version
Raigeki v0.10.0 (f27d824)
```

The commit is appended only when it tells you something the version does not
already say, so a release built from the tag prints just `Raigeki v0.10.0`. The
same line is the first entry in the log at every start, which makes it easy to
compare what a running instance uses with the file in `/usr/local/bin`.

## Checking the library

Merging and deleting clean up after themselves, but only the rows they know about.
`check` reports what is left over, and whether the per-track listen counters still
agree with the listens table:

```sh
doas -u raigeki raigeki check
ORPHANS
tracks without an artist    0
albums without an artist    0
albums without a track      0
artists without a track     0
tracks without a listen     0

LISTEN COUNTERS
sum of tracks.listen_count  18888
listens in the table        18888

Nothing to report.
```

With `-verbose` the report also lists the rows behind those numbers, with the
little that decides what to do with one — the album a track belongs to, the listens
that hang on it:

```sh
doas -u raigeki raigeki check -verbose
…
TRACKS WITHOUT AN ARTIST
LISTENS  ID   TRACK                        ALBUM
272      510  Alles was Dein Herz begehrt  Etwas kommt in deine Welt
250      511  Schatten                     Etwas kommt in deine Welt
```

The empty albums are the ones a submission left behind: it named one release and
carried the recording of another, so the album was created and never received a
track. The list names the artist too, because an empty album titled like a
compilation looks like every other empty album titled like that:

```
ALBUMS WITHOUT A TRACK
ID     ALBUM                                   ARTIST
7400   A Fist in Your Face                     Sepultura
10342  Live on Air Tonight                     B.B. King
```

A kind without rows is left out of the lists. What to do with a listed row: credit
an artist again with [Linking an artist to a track](#linking-an-artist-to-a-track),
or delete the track with `delete-track -id` — which takes its listens with it. An
empty album goes the same way, with `delete-album -id`.

The command changes nothing and exits `0` when everything is in order, `1` when a
row is orphaned or the counters disagree. A track without a listen is not an
error: it is waiting for one, or a merge has yet to pick it up. The other four
counts should stay at `0` — a leftover is not repaired by itself.

## Finding duplicates

Two spellings of one band are two artists in the database, because a listen matches
an artist by its name: "StormWarrior" and "Stormwarrior" are separate rows, and their
albums and listens are separate too. `find-duplicates` reports the groups, one kind
per run:

```sh
doas -u raigeki raigeki find-duplicates -kind artist
Artists, spelling differs (14 groups)
ID    NAME             MBID  LISTENS
2558  VAST             yes       459
1179  Vast             -           1

282   StormWarrior     yes       418
283   Stormwarrior     -          16

14 groups in total.
```

`-kind` is required. A group is resolved by `merge-artist`, `merge-album` or
`merge-track`, so a report over all three would ask for one word over three
different commands and three different cascades. What a run reports is the same
either way: the production library's 655 groups are 14 artists and 621 albums at
`-loose 0`, the rest tracks.

Two kinds of group, because they need different confidence: **same spelling** is a
duplicate for sure, **spelling differs** is a case or space difference that a human
should look at. Within a group the entry with the most listens comes first — that is
the one to keep. What distinguishes an entry is part of the comparison: an album by
its artist, a track by its artist *and* its album. "Heresy" on an album called
"Heresy" by another band is a cover, not a duplicate.

How much of a spelling is ignored is `-loose`, and it decides what counts as the
same name:

| `-loose` | ignores | example that is one group |
|---|---|---|
| `0` (default) | case and surrounding spaces | `StormWarrior` / `Stormwarrior` |
| `1` | also punctuation | `Oomph!` / `Oomph`, `Paul Di’Anno` / `Paul Di'anno` |
| `2` | also diacritics | `Motörhead` / `Motorhead` |

A space inside a name is not punctuation: `Test band` and `Testband` stay apart at
every level, and so does `ß` (`Testbaß` / `Testbass`), because it is a letter of its
own and not a letter with a mark.

### Various Artists releases

The artist of a compilation says nothing: it is whichever scrobble happened to create
the release. Two copies of the same compilation, or a compilation next to the
single-artist releases whose titles it also carries, therefore share nothing but the
title and never form a group. `-various` compares them by title alone, and only where
the release that would be kept is marked as a Various Artists release:

```sh
doas -u raigeki raigeki find-duplicates -kind album -various
```

```
Various Artists releases are compared by title alone: the artist of a
compilation is an artefact, not the name to group by.

Albums, spelling differs (10 groups)
ID     NAME                               ARTIST               MBID  LISTENS
10469  Rockin' Around the Christmas Tree  Kathy and Jimmy Zee  yes   42
10499  Rockin' Around the Christmas Tree  The Cadillacs        -     9
10516  Rockin' Around the Christmas Tree  Judy Brown           yes   9
```

That group holds nine releases that carry the title as their only track — the
compilation with the most listens is what they collapse into. The flag is off by
default and only applies to `-kind album`; the report says so when it is given for
another kind. Its groups are reported under "spelling differs" because the artists
differ, which is the honest heading: same title is not the same record.

In the production library the flag adds nine groups to the album report — 29 become
38 — and no artist or track group.

The numbers for the production library, artists: 14 groups at `0`, 27 at `1`, 28 at
`2`; albums 621, 667 and 668. Level 1 is where the typographic variants live — the
curly apostrophe against the straight one, the hyphen from a word processor against
the ASCII one. Level 2 found exactly one more artist (`Drunkards` / `Drünkards`).

The report still separates what is certain from what needs an eye, and punctuation
brings the case that makes that necessary: `In the Flesh` and `In the Flesh?` are two
different songs on *The Wall*, and they land in the same group at level 1. Merge
nothing without looking.

The command exits `1` when it found a group, like `check`.

### Resolving groups automatically

`-fix-by` merges the groups on the way, with two methods:

```sh
doas -u raigeki raigeki find-duplicates -kind artist -loose 1 -fix-by mbid
```

| `-fix-by` | keeps | refuses when |
|---|---|---|
| `mbid` | the only member that has a MusicBrainz ID | nobody has one, or several do |
| `listens` | the member with the most listens | the most listens are shared |

Each group shows what would happen, or why not:

```
282   StormWarrior     yes       418
283   Stormwarrior     -          16
                        merge [283] into 282 (mbid)
```

Merging is not undoable, so the command asks for the word `MERGE` (`-force` skips it)
and names how many merges it is about to do. Groups without a clear winner are left
alone: the summary counts them but does not list them, because they are not part of
what the question is about. `-show-all` lists the whole report, with the reason a
group stays untouched:

```
1 group is left alone and not listed; -show-all shows it.

This applies 1 merge by listens; groups without a clear winner stay untouched (1).
```

The command exits `1` when something is left, because there is a decision to make by
hand.

`listens` is the method that decides by a number instead of by a name: a group that
only shares the spelling loses its listens to the entry that has more. The command
says so in front of the question, and adds a second line when `-loose` widened what
counts as the same spelling:

```
ATTENTION: Fixing by listens is dangerous!
WARNING: Fixing by listens with -loose > 0 is very dangerous!
This applies 1 merge by listens; groups without a clear winner stay untouched (17).
Type MERGE to continue:
```

Resolving a group is a merge, which is not undoable — for artists:

```sh
doas -u raigeki raigeki merge-artist -into-id 282 -from-id 283
```

The merged-in name stays as an alias, so a client that sends the other spelling keeps
matching the same artist.

### Choosing the entry yourself

`mbid` and `listens` decide from what is in the row. When neither is what you mean —
both copies carry a MusicBrainz ID, or the one to keep is the one with fewer listens —
name it instead:

```sh
doas -u raigeki raigeki find-duplicates -kind album -various -merge-into 10469
```

```
Albums, spelling differs (1 group)
ID     NAME                               ARTIST               MBID  LISTENS
10469  Rockin' Around the Christmas Tree  Kathy and Jimmy Zee  yes   42
10499  Rockin' Around the Christmas Tree  The Cadillacs        -     9
                                                               merge [10499 …] into 10469 (chosen)

38 groups in total.
37 groups are left alone and not listed; -show-all shows them.
This merges the groups of 10469 into it; the other 37 groups stay untouched.
Type MERGE to continue:
```

Only the group that holds the id is merged; every other group is left alone and
counted, so one run touches one decision. It is the counterpart to `-fix-by`, not a
third method: the two are refused together. An id that is in no group is an error
rather than a run that quietly merges nothing — the report above it shows which groups
there are.

## Backing up the database

`backup` writes a copy of the database — the whole library, the users, the keys and
the image ids — and nothing else:

```sh
doas -u raigeki raigeki backup -dir /var/backups
Wrote /var/backups/raigeki-2026-12-09-085901.db
      4.9 MiB, schema 6, 18888 listens

Restore: stop Raigeki, then
  raigeki restore -file /var/backups/raigeki-2026-12-09-085901.db
```

`-dir` is the directory to write into, the current one by default; it has to exist,
so a typo does not scatter backups somewhere unexpected. The name carries the date
and time, and an existing name is refused instead of overwritten.

The copy is made with SQLite's `VACUUM INTO`, not with `cp`: it reads through the
database engine, so a copy taken while Raigeki runs contains what the write-ahead
log holds. A plain file copy would miss the last transactions. The file is compacted
and verified (`PRAGMA integrity_check`) before the command reports it.

Not included, on purpose: `image_cache` (226 MB in the test data, everything in it
can be fetched again) and `import`/`import_complete` (the files you imported, already
read and recorded as listens).

## Restoring a backup

```sh
doas -u raigeki raigeki restore -file /var/backups/raigeki-2026-12-09-085901.db
Raigeki must be stopped. This destroys the current database in /var/db/raigeki and
replaces it with /var/backups/raigeki-2026-12-09-085901.db (18888 listens, schema 6).
Type DESTROY_AND_RESTORE to continue:
```

The command asks for that whole word, not for a `y`, and `-force` skips it. It
checks the file first: a truncated file, a file that is not a database and a
database without the Raigeki tables are refused before anything is touched.

The command also checks whether the server really is gone instead of believing you.
`-pidfile` defaults to `/var/run/raigeki.pid`, the file the shipped service files
write — and it is only consulted when that file exists:

```sh
doas -u raigeki raigeki restore -file /var/backups/raigeki-2026-12-09-085901.db
Restore: Raigeki is still running (pid 94131 from /var/run/raigeki.pid); stop it
first, or pass -force if that file is out of date
```

A missing file counts as "not running", so a system without one needs no flag; a
file without a number in it is an error; and `-force` overrides a process that is
still alive (it then warns instead of refusing). Under systemd the unit is
`Type=simple` and keeps the pid in memory, so there is no file to point at — add
`PIDFile=` where your unit writes one, or pass `-pidfile` yourself.

Three things happen, in this order: the file is copied next to the target and only
renamed over it when the copy is complete, so an interrupted restore leaves the old
database in place; the old `raigeki.db-wal` and `raigeki.db-shm` are removed; and the
file mode of the old database is taken over. The old files have to go — SQLite
answers `database disk image is malformed` when it finds a write-ahead log from a
different database next to the file.

**Raigeki has to be stopped.** The command trusts you to do that; if the server is
still running it keeps its own handles on the file it just lost, and the next writes
go nowhere. A backup with an older schema is migrated on the next start.

{{< danger >}}
There is no undo. Everything that was written after the backup was taken is gone,
including listens, accounts and API keys created since.
{{< /danger >}}

## Resetting the password

If you lose the admin password, run the binary with the `reset-password`
argument on the server, as the user that owns the database directory:

```sh
doas -u raigeki raigeki reset-password
```

It generates a new random password, prints it to the log and invalidates all
existing sessions.

## Renaming the user

The instance has one account. Its name is what you type into the login field:

```sh
doas -u raigeki raigeki rename-user -name thenktor
Renamed the user "admin" to "thenktor"
```

Names are stored in lower case, so `-name Thenktor` becomes `thenktor`. The
password is not touched — that is `reset-password` above, or *Settings* in the web
interface, which asks for the current password.

Existing sessions and API keys keep working: they belong to the account, not to
its name.

## Deleting a single item

Artists, albums and tracks are deleted on the server — a delete takes their
albums, tracks and listens with it:

```sh
doas -u raigeki raigeki delete-artist -id 42
doas -u raigeki raigeki delete-album -id 153
doas -u raigeki raigeki delete-track -id 446
```

`-id` is the number in the URL of the page in the web interface. Each command
names the item and what goes with it, asks for the word `DELETE`, and takes
`-force` to skip the question:

```sh
doas -u raigeki raigeki delete-track -id 446 -force
```

What it takes with it is more than the item, and none of it is done by the
command itself — the database does it:

- Deleting an **artist** also deletes every album where that artist is the last
  one, together with all of its tracks and their listens. A trigger
  (`trg_delete_orphan_releases`) fires when the last artist of a release goes.
- Deleting an **album** removes its tracks and their listens.
- Deleting a **track** removes its listens; if it was the last track of the
  album, the album goes as well.

A track that keeps its listens but loses its only artist stays: deleting it would
throw listening data away. The command says so afterwards, and
[`raigeki check`](#checking-the-library) lists it.

{{< danger >}}
There is no undo.
{{< /danger >}}

The server can keep running while you do this — SQLite runs in WAL mode, so a
second process may write while the server reads. What the server caches in
memory is not touched: the numbers on `/stats` may stay old for up to 30 minutes.

## Ignoring an artist

An artist that a client keeps pushing — an advertisement, a podcast, a track your
music server mis-tags — can be deleted, but the next scrobble recreates it. The
ignore list is what keeps it out: a listen whose artist is on the list is answered
with `{"status": "ok"}` and dropped before anything is stored, so no artist, album
or track is created for it, and a `playing_now` of that artist does not show up on
the home page either.

```sh
doas -u raigeki raigeki ignore-artist -name "Spotify Ads"
doas -u raigeki raigeki delete-artist -id 42 -ignore
```

`-ignore` on `delete-artist` is the usual way to get there: the command adds the
rule while it deletes the artist, using the name it just removed, so the two
cannot disagree. `-note` explains to your future self why the artist is on the
list:

```sh
doas -u raigeki raigeki ignore-artist -name "Die drei ??? Kids" -note "Hörspiele, keine Musik"
```

The name is compared **case-insensitively and otherwise exactly**: no punctuation
is folded away, no diacritics are dropped. A rule for `Die drei ??? Kids` is about
that name and not about `Die drei Kids`, and a rule for `Motörhead` does not
silence `Motorhead`. Every artist a listen names is looked at — the combined
`artist_name`, the `artist_names` list a client sends next to it and the credit
names of the `mbid_mapping` — so a guest artist that only appears in the mapping is
caught as well.

```sh
doas -u raigeki raigeki list-ignored-artists
```

```
ID  ARTIST       CREATED (UTC)        NOTE
2   Spotify Ads  2026-12-12 21:20:48  Werbung
```

A change takes effect with the next scrobble: every submission reads the list, so
no restart is needed. Imports are the exception — they write what the export says
and do not consult the list, so an artist you ignored on purpose comes back with
an import.

Removing a rule asks for the word `UNIGNORE`, because listens of that artist are
stored again afterwards:

```sh
doas -u raigeki raigeki unignore-artist -id 2
```

A rule never touched the listening history; it only decided what happens to future
scrobbles. Deleting an artist's history stays with
[`delete-artist`](#deleting-a-single-item).

## Merging two items

A merge keeps the item in `-into-id` and deletes the one in `-from-id`, after
moving what hangs on it over:

```sh
doas -u raigeki raigeki merge-artist -into-id 42 -from-id 17
doas -u raigeki raigeki merge-album  -into-id 153 -from-id 210
doas -u raigeki raigeki merge-track  -into-id 446 -from-id 512
```

For artists and albums `-replace-image` takes the artwork of the merged-in item
instead of keeping the one of the target. The command asks for the word `MERGE`;
`-force` skips it.

The aliases of the merged-in item are **not** moved — they are deleted with it.
If the other spellings should stay, add them to the target first. Merging an item
into itself is refused, because that deletes it.

A merge then cleans up what it itself emptied: the merged-in track or album
disappears, an artist that is no longer on any track of the album loses its link,
and artists that have no track left are removed. Only the items of the two IDs you
passed are touched — rows of unrelated artists stay where they are, which matters
while an import is running.

An import that is running at the same time still has a way to collide: it creates
an album and a track before it writes the listen, and a delete that runs in that
moment may take the half-written row away. The write then fails on the foreign key
and Raigeki resolves album and track again and retries once, so the listen is
stored with its own artists instead of being dropped with an error in the log.

{{< danger >}}
There is no undo. Check both IDs before you run it.
{{< /danger >}}

## Adding an alias

An alias is a spelling under which an item is also found: when a listen arrives
with that name, it is matched to this artist, album or track instead of creating a
new one.

```sh
doas -u raigeki raigeki add-alias -kind artist -id 14 -alias "Gamma Strahl"
```

`-kind` is `artist`, `album` or `track`, `-alias` the spelling you want. Leading
and trailing spaces are removed, and a name the item already has changes nothing.
The new alias does not become the display name — that is
[Choosing the display name](#choosing-the-display-name) below.

With `-primary` it does, which makes the two commands one:

```sh
doas -u raigeki raigeki add-alias -kind track -id 167 -alias "Hell Patrol (Remastered)" -primary
Added the alias "Hell Patrol (Remastered)" to the track "Hell Patrol" (167)
The track "Hell Patrol" (167) is shown as "Hell Patrol (Remastered)" from now on, "Hell Patrol" stays an alias
```

That is the rename. The old spelling stays an alias, so a client that still sends
it keeps matching this track instead of creating a second one. If the old spelling
should disappear, remove it afterwards with
[`delete-alias`](#removing-an-alias) — a rename does not do that on its own, because
it cannot know whether some client still uses the old name.

{{< note >}}
The match is exact, including upper and lower case. A client that sends "gamma
strahl" instead still creates a new artist, so add the spellings your clients
actually send.
{{< /note >}}

## Choosing the display name

The name Raigeki shows for an artist, album or track is one of its aliases, the
primary one:

```sh
doas -u raigeki raigeki set-primary-alias -kind artist -id 15 -alias "オジー・オズボーン"
The artist "Ozzy Osbourne" (15) is shown as "オジー・オズボーン" from now on
```

The alias has to exist already — this only decides which one is shown, so
`add-alias` comes first if the spelling is new. Exactly one alias stays primary:
the one that had it loses the flag in the same transaction. Setting the alias that
is already primary changes nothing and is not an error.

All aliases keep matching incoming listens; this is about the label, not the
matching.

## Removing an alias

Aliases are what Raigeki shows and what it matches submitted listens against.
One can be removed on the server:

```sh
doas -u raigeki raigeki delete-alias -kind artist -id 42 -alias "Gamma Ray"
```

`-kind` is `artist`, `album` or `track`, `-alias` the spelling exactly as it is
stored — the aliases are listed on the page of the item (`/artist/{id}` and so
on) if you are unsure about the characters. The command asks for the word
`DELETE`, `-force` skips it.

The display name is not an alias that can be removed; make another alias primary
first with [Choosing the display name](#choosing-the-display-name), or the entry
would be left without a name.

{{< danger >}}
The alias is gone. A client that sends that spelling no longer matches this item,
so the next listen under it may create a new artist, album or track.
{{< /danger >}}

## Linking an artist to a track

A track can have several artists; one of them is the primary one:

```sh
doas -u raigeki raigeki add-track-artist -track-id 944 -artist-id 224
Added "Gamma Ray" to the track "Rebellion in Dreamland" (944), and to its album
```

Repeat `-artist-id` to link several at once. Every artist is checked before the
first one is written, so a typo in the list links nothing — the API answered `500`
here and could leave half of a list behind.

New artists are always secondary, so the displayed artist of the track does not
change. The album the track belongs to gets the same links, which is how an album
learns about its artists.

## Crediting an artist first

The artist a track or an album is credited to is the primary one; the pages show
it first, followed by the rest in alphabetical order:

```sh
doas -u raigeki raigeki set-primary-artist -kind track -id 944 -artist-id 224
The track "Rebellion in Dreamland" (944) is credited to "Gamma Ray" first from now on
```

`-kind` is `track` or `album`, `-id` the item, `-artist-id` an artist that is
already linked to it. Exactly one stays primary: the one that had it loses the
place in the same transaction. `-primary=false` clears the flag instead, which
leaves the item with no primary artist at all — only do that if another command is
about to set one.

## Moving a track or an album to one artist

When an item is credited to the wrong set of artists, this command keeps the one
that is right and removes the rest:

```sh
doas -u raigeki raigeki move-to-artist -kind track -id 944 -artist-id 224
Moved the track "Rebellion in Dreamland" (944) to "Gamma Ray"; removed "Helloween" from it
```

`-kind` is `track` or `album`, `-id` the item, `-artist-id` the artist that stays.
The artist is linked if it was not on the item yet, becomes the primary one, and
every other artist link of the item is removed. The command asks for the word
`DELETE`, `-force` skips it.

On a track the album learns the artist too, as `add-track-artist` does; a track
link without an album link would be half a credit. On an album every track of it
is moved to the artist as well: each track loses its other artists and credits
the artist as its primary one. `-not-tracks` leaves the tracks as they are, so
only the album credit changes; for a track the flag has no effect, the track is
moved on its own anyway. An artist that the move leaves without any track is
deleted with the link, like the cleanup after a merge.

{{< danger >}}
The removed links are gone. An artist that loses its last track disappears with
the move, and with it its aliases and picture.
{{< /danger >}}

## Moving a track to another album

A track that was imported under the wrong release moves with:

```sh
doas -u raigeki raigeki move-to-album -track-id 944 -album-id 153
Moved the track "Rebellion in Dreamland" (944) from the album "Power Plant" (12) to the album "Somewhere Out in Space" (153)
```

The track keeps its artists and its listens; the target album learns its artists
as secondary credits. The command asks for the word `DELETE`, `-force` skips it.

If the track was the last one of its album, that album is deleted with its name,
its picture and its links; the track and its listens stay.

{{< danger >}}
The source album is gone when it had no other track. Its aliases and picture go
with it.
{{< /danger >}}

## Marking an album as a various artists release

Compilations are flagged so the album page says so:

```sh
doas -u raigeki raigeki set-various-artists -id 421
The album "Metallic Assault: A Tribute to Metallica" (421) is now a various artists release
```

`-various=false` clears the flag. Raigeki sets it on its own when MusicBrainz
reports the credit as "Various Artists"; the command is for the albums where that
went wrong. Nothing else in the library depends on it.

## Taking an artist off a track

```sh
doas -u raigeki raigeki remove-track-artist -track-id 944 -artist-id 224
```

The primary artist cannot be removed — make another one primary with
[Crediting an artist first](#crediting-an-artist-first), otherwise the track would
be left without a name. The command asks for the word `DELETE`, `-force` skips it.
It removes the link from the track only; the album keeps the artist.

{{< danger >}}
If that was the artist's last track, the artist itself is deleted with the link —
the same cleanup that runs after a merge.
{{< /danger >}}

## Taking an artist off an album

```sh
doas -u raigeki raigeki remove-album-artist -album-id 153 -artist-id 224
```

The same credit, one level up: the artist goes from the album and from every
track of it, since a track link without an album link would be half a credit. The
command asks for the word `DELETE`, `-force` skips it.

Two artists are refused. The one credited **first** on the album, or on any of its
tracks, because the item would be left without a name — make another one primary
with [Crediting an artist first](#crediting-an-artist-first). And the only artist
of the album: removing it would delete the album with its tracks and their
listens, which is what `delete-album` is for and what it says.

{{< danger >}}
Beneath the two refusals the cleanup is the one after a merge: a track the removal
leaves without any artist is deleted unless it has listens, and the artist itself
goes when no track credits them any more.
{{< /danger >}}

## Setting a MusicBrainz ID

Raigeki learns MusicBrainz IDs from the listens it receives. To set one by hand —
because the client sends none, or because it sent the wrong one:

```sh
doas -u raigeki raigeki set-mbid -kind album -id 153 -mbid fb96a21d-1558-46b7-be4e-cd69317e1bad
```

`-kind` is `artist`, `album` or `track`, `-mbid` must be a UUID. The command names
the item and the value it currently has, asks for the word `SET`, and refuses an
ID that another item of the same kind already carries — MusicBrainz IDs are
unique per kind.

For an album this sets the **release** ID, not the release group. The stored
release group belongs to the old release, so it is dropped; the backfill looks up
the group of the new release on the next start (only if MusicBrainz is enabled).
Sending the same ID again changes nothing and keeps the group.

{{< danger >}}
A wrong ID sends every lookup for this item to the wrong entry — cover art,
release group, duration, the matching of incoming listens. There is no way to
clear it again, only to overwrite it with the right one.
{{< /danger >}}

## Correcting album names

An import that carries no release name gives the album the name of its track — that
is what Raigeki does, because otherwise the listen would lose its album. The result
is an "album" called like one song, and both MusicBrainz and the music server usually
know better:

```sh
doas -u raigeki raigeki fix-album-titles -source musicbrainz
Source                          MusicBrainz
RAIGEKI_MUSICBRAINZ_RATE_LIMIT  0.5/s

Rename (2)
  ID     NOW                   FOUND         ARTIST         LISTENS  NOTE
  5678   Here I Am             Keep in Touch Dominoe             35
  8166   Creep                 Pablo Honey   Radiohead           21

Merge (needs -merge) (1)
  ID     NOW                   FOUND         ARTIST         LISTENS  NOTE
  7452   Lightning Rod Avenger Exodus to Hell Helvetets Port      19  into id 7451

Skipped (9)
  8190   Hotel California      Hotel California Gipsy Kings      26  single, nothing to do

12 checked: 2 to rename, 7 already correct, 1 with an existing target, 0 suspicious, 0 without an album name, 0 not found, 0 failed
```

`-source` says where the name comes from and has to be given: `musicbrainz` looks up
the albums that carry a release ID, `subsonic` asks the music server about the ones
that do not. Without the flag the command prints its own help and exits `2`, so a run
cannot pick a source by accident.

Before it starts, the command prints what it will use — the source and its rate
limit. With `-source subsonic` that is `RAIGEKI_SUBSONIC_URL`,
`RAIGEKI_SUBSONIC_PARAMS` and `RAIGEKI_SUBSONIC_RATE_LIMIT`; the credentials are
masked, only the name of the authentication parameter survives. During a run it says
every five seconds how far it is, because a thousand albums take a minute.

The report has a table per outcome: what can be renamed, what would be a merge, and
what is skipped — with the reason in the last column. Without `-fix-it` that is the
whole picture, because the report is all the command does.

With `-fix-it` the summary in front of the question is what the run changes: the
skipped rows are counted in the closing line but not listed, and the rows with an
existing target stay out unless `-merge` is given. `-show-all` lists them anyway:

```
Skipped (9)
  not listed, -show-all shows them

12 checked: 2 to rename, 7 already correct, 1 with an existing target, 0 suspicious, 0 without an album name, 0 not found, 0 failed
```

The closing line always counts every outcome, so nothing that was looked at goes
unmentioned.

### Albums with a MusicBrainz ID

The default source. Every album that has a release ID and is named after its only
track is looked up, most listened to first, and only these outcomes leave it alone:

- `single, nothing to do`: MusicBrainz agrees. These are singles, legitimately named
  after their track, and the majority.
- `another artist, not renamed`: the release names other artists, so the ID on the
  album is probably wrong. Nothing is renamed on that.
- `with an existing target` (the merge table): an album of the same artist already
  carries the correct title. Renaming would create a duplicate, so `-merge` folds the
  two together instead.

### Albums without a MusicBrainz ID

Most of these albums never got an ID, because the import carried none — MusicBrainz
cannot help there, but the music server can, since it knows which album each of its
files belongs to:

```sh
doas -u raigeki raigeki fix-album-titles -source subsonic
ID     NOW                        FOUND          ARTIST          LISTENS  RESULT
6083   Love to blame (DJ Lee …)   Cambodia       Apoptygma Ber…       28  rename
5044   Bierstein                                 Katzenpisse          99  the source has no album for the track
6184   StarLight                                4tune8               27  the source does not know the track
```

`-source subsonic` switches source and selection: albums *without* a MusicBrainz ID. The
track is looked up by its recording ID when it has one, otherwise by title and artist
with the album as tie-breaker — the same rules as for durations — and the album name
of the hit is what counts. `the source has no album for the track` means the file
behind that track carries no album tag, so there is nothing to rename to.

The numbers from a production library: of 1 324 albums, 160 have a different album in
the music server, 329 have a name an album of the same artist already carries (a
merge), 85 carry no album tag and 745 are not in the library at all. A run takes about
a minute at 25 requests per second.

### Applying

Without `-fix-it` the command only reports and exits `1` when something is to do. With
it, it asks for the word `FIX` and applies; `-limit N` looks at the first N albums
only, which is handy for trying it out.

Renaming goes through the alias path: the corrected title becomes the display name
with the source `MusicBrainz` or `subsonic`, and the old one stays an alias — a client
that still sends the track title as album name keeps matching this album instead of
creating a third one.

## Setting the duration of a track

A duration is only ever filled in, never replaced: the first source that knows one
wins, and that is right for the noise a client can report. It is wrong for the one
track whose first scrobble came from a broken file, and that is what this command
is for:

```sh
doas -u raigeki raigeki set-duration -track-id 446 -seconds 278
This overwrites the duration of the track "Land of the Free": it is 5m 24s from a
scrobble, it becomes 4m 38s.
Type SET to continue:
```

`-seconds` is the whole length in seconds. The command asks for the word `SET` and
takes `-force`. It also says where the old value came from, because the database
records that: `scrobble`, `musicbrainz`, `subsonic`, `import`, `manual` — or
`unknown` for everything that was there before Raigeki recorded it.

When a duration is missing, Raigeki asks the configured music server first — the
Subsonic API of your Navidrome, Gonic or Airsonic — and MusicBrainz afterwards, see
[RAIGEKI_SUBSONIC_URL](/reference/configuration#raigeki_subsonic_url).

## Adding a listen

For history a scrobbler never reported — a record played on a turntable, a concert
you were at:

```sh
doas -u raigeki raigeki add-listen -track-id 446 -timestamp 1700000000
Added the listen of the track "Seele" (446) at 2023-11-14 22:13:20 UTC as "Command line"
```

`-timestamp` is seconds since the epoch, in UTC; the exact second is the identity
of the listen, so the same track at the same second is not added twice — the
command says that it already exists and changes nothing. `-client` records what
reported it and defaults to `Command line`. The listen belongs to the admin user.

This is the only way to write a listen by track id: a scrobbler reports through
[`POST /apis/listenbrainz/1/submit-listens`](/reference/api), which knows the
artist and the title but not the id.

The track id is the one in the URL of the track page; there is no search here. A
timestamp in the future is refused.

## Deleting a single listen

One listen is identified by its track and its timestamp:

```sh
doas -u raigeki raigeki delete-listen -track-id 446 -timestamp 1135024438
```

`-timestamp` is in seconds since the epoch, exactly as stored — no rounding, no time
zone. The listen list (`/listens`) and the JSON export both show the timestamp
of every listen. The command names the track and the time in UTC, asks for the
word `DELETE`, and refuses when there is no such listen. `-force` skips the
question.

{{< danger >}}
There is no undo. The track stays, even when its last listen goes.
{{< /danger >}}

## Deleting a range of listens

Everything a track has in a time range is deleted with both bounds given:

```sh
doas -u raigeki raigeki delete-listen-range -track-id 446 \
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

{{< danger >}}
There is no undo, and a wide enough range removes the whole history of the track.
The command tells you how many listens it found — read that number before you
confirm.
{{< /danger >}}

## Managing API keys

A key is created on the server and printed once — this output is the only time you
see it. Raigeki does not hand out a key on the first start; until one exists, no
scrobbler can submit:

```sh
doas -u raigeki raigeki add-apikey -label navidrome
ID  LABEL      USER  CREATED (UTC)        KEY
4   navidrome  1     2026-12-08 15:22:08  50fcDpbTbiqwjlQOw7TcV3NC-QdAT1uIIpXnVyKiH6e5D0gX
```

`-label` is what the key is for, usually the client that will use it; without it
the key is called "API key". The key belongs to the admin user — the commands work
without a session, and that is the only account whose keys they can list.

All keys are listed with their id, which is what the delete command needs:

```sh
doas -u raigeki raigeki list-apikeys
ID  LABEL      USER  CREATED (UTC)        KEY
1   Lyrion     1     2026-12-04 10:23:21  RYVkhhU2Qn2kvilvHTOxCUhR0iEJzA7tOVT4SXV4cunS7ctS
2   Navidrome  1     2026-12-04 14:31:47  HLtfmFmo6f8Qt8fzln1IbJPMFSVjg9e3y2sEEB7WB--vebf8
```

The label is what identifies a key, so it is worth keeping it current when a
client moves:

```sh
doas -u raigeki raigeki rename-apikey -id 2 -label "Navidrome (kitchen)"
Renamed the api key 2 from "Navidrome" to "Navidrome (kitchen)"
```

`-label` is required here; leading and trailing spaces are removed. The key
itself does not change, so the client keeps working.

To revoke one — for example because a device is gone — delete it by that id:

```sh
doas -u raigeki raigeki delete-apikey -id 2
```

The command names the label, asks for the word `DELETE` and takes `-force`. A key
can also be created — and its label changed — in the web interface under
*Settings → API keys*.

{{< danger >}}
The client that uses this key stops working immediately. No data is lost — create
a new key and configure the client with it.
{{< /danger >}}

## Deleting all listening data

To start over, delete the listens and with them every track, album and artist:

```sh
doas -u raigeki raigeki purge-database
```

It tells you how many listens are about to go and asks for the word `PURGE`.
With `-force` it does not ask, which is what you want in a script:

```sh
doas -u raigeki raigeki purge-database -force
```

Users, password hashes, API keys and settings are kept, so you do not have to
log in again afterwards. The ignore list survives as well: a rule is a decision
about future scrobbles, not a row of the library, so a purge that drops the
library the rule was made for keeps the rule. Remove one with
[`unignore-artist`](#ignoring-an-artist). Stop the server first if you want the
web UI to notice the empty library right away; it picks the data up again on the
next start.

{{< danger >}}
Everything you have ever scrobbled is gone, and so is the library that was derived
from it. There is no undo; the only copy left is a backup or an export
(see [Importing Data](/guides/importing#raigeki)).
{{< /danger >}}

## Deleting what the music server does not know

A wrong scrobble, a client that sends a mangled name, an import of a listening
history that never had a library behind it: the leftovers are entries with a listen
or two that no file exists for. The music server is the instance's own library, so it
is the one place that can say whether a name is real:

```sh
doas -u raigeki raigeki cleanup-by-subsonic -kind artist
```

`-kind` is required and names what is deleted: `artist`, `album` or `track`. Each
kind is its own run because each one deletes differently — an artist takes the albums
and listens that only it carries with it, an album its tracks and their listens — and
the question in front of the deletion has to say which of those the reader is
confirming. Start with `artist`, where most of the leftovers are and where a name is
the strongest evidence; then `album` and `track` go one level down:

```sh
doas -u raigeki raigeki cleanup-by-subsonic -kind album -max-listens 1
```

An album or track title alone says nothing — server searches for "Ghosts" or
"Schatten" return a dozen hits from other artists — so the artist has to match as
well. Compilations are the exception: Raigeki credits such an album to its many
artists, the server to "Various Artists", so there the title decides alone. That can
only keep an album, never delete one.

`-max-listens` is the threshold, one by default; `0` keeps only entries without any
listen. Every candidate costs one request, and the music server is asked at most 25
times a second unless `RAIGEKI_SUBSONIC_RATE_LIMIT` says otherwise: a few hundred
entries take seconds, ten thousand take minutes. The run reports where it is every
five seconds.

`-limit N` checks only the first N entries of that list, the ones with the fewest
listens, and says how many it did not reach: a first run on a large library can be
looked at in pieces instead of confirming a list of thousands. Those entries stay
untouched and are candidates again on the next run, so repeating the command
continues where the last one stopped. `0`, the default, checks all of them.

`-loose` decides how much of a spelling is ignored when the answer is compared, with
the levels of [Finding duplicates](#finding-duplicates): `0` (the default) ignores
case and surrounding spaces, `1` also punctuation, `2` also diacritics. Loosening it
can only keep an entry, never delete one — "Oomph!" and "Oomph" are the same artist at
level `1`.

What the server does not know is printed with its listen count and then deleted, with
the cascade of the matching `delete-…` command:

```
...
LISTENS  ID     ARTIST
     26  8190   Ghosts

1 of 2 artists is unknown to the music server.
```

That list is the deletion list: the entries the server knows are counted, not printed.
`-show-all` lists them too and adds a `STATE` column, `delete` for a leftover and
`kept, the music server knows it` for the rest:

```
LISTENS  ID     ARTIST   STATE
     26  8190   Ghosts   delete
      3  9139   Ghost    kept, the music server knows it
```

The command asks for `DELETE`, and
above ten listens for `DELETE_MORE_THAN_10`. `-force` skips the question. Five failed
requests in a row stop the run before anything is deleted, so a server that is down
cannot turn the library into candidates.

{{< danger >}}
The check is a name comparison, not a guarantee. A band released under two spellings,
a server that lists a compilation differently, or an artist that this history knows
and the library does not, can all end up on the list — look at it before you confirm.
The listens of what you delete go with it; run `check` afterwards to see whether
something was left behind.
{{< /danger >}}

## Deleting the stored pictures

If you want to get rid of the artwork without touching the listening data, there
are two commands for that:

```sh
doas -u raigeki raigeki purge-artist-images
doas -u raigeki raigeki purge-album-images
```

Each one forgets the pictures in the database and deletes the files from the
image cache, so Raigeki looks them up again the next time they are needed. They
ask for the word `PURGE` as well, and take `-force` to skip the question:

```sh
doas -u raigeki raigeki purge-album-images -force
```

Pictures you have uploaded yourself are forgotten by this too — they are not
stored anywhere else.

{{< danger >}}
There is no undo for an upload: the files are deleted and the next lookup starts
from the configured image sources, which know nothing about your own artwork.
{{< /danger >}}
