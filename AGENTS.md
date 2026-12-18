# AGENTS.md

Raigeki is a self-hosted, ListenBrainz-compatible scrobbler in Go: one SQLite file,
a server-rendered web interface, and a command line that owns everything destructive.
The repository is English throughout — identifiers, comments, documentation, commit
messages.

## Build, test, run

```sh
go build ./...                       # does everything compile
make check                           # the gate: go vet ./... and go test ./... -timeout 60s
go test ./engine/ -run TestName -count=1 -v   # one test
make build                           # cross-compiles into bin/ for freebsd, linux, darwin, windows
make debug                           # go run the server
make docs                            # build the Hugo site in docs-hugo/ (output is gitignored)
```

`make build` does not test anything; `make check` is what has to pass. Tests need no
database of their own — they create one (see below).

The binary embeds `web/static`, `web/templates` and `db/migrations_sqlite/*.sql` with
`//go:embed`. The Makefile lists those files in `SRCS` and `FILES_WEB` so an edit
rebuilds the binary; a new embedded directory has to be added there, or `make build`
ships the old assets without a word.

## Layout

| Path | What lives there |
|---|---|
| `main.go` | the subcommand table `commands()`: one entry per command with `section`, `usage`, flags and `run` |
| `engine/` | command logic plus the server (`engine.Run`, routes in `engine/routes.go`, handlers in `engine/handlers/`, middleware in `engine/middleware/`) |
| `internal/db/` | the `db.DB` interface and its option structs; `internal/db/sqlite/` is the only implementation |
| `internal/models/`, `internal/catalog/` | shared structs, lookups, image lists |
| `internal/metasrc/` | the external metadata and artwork sources (Deezer, Last.fm, Cover Art Archive, a Subsonic music server, including its song lookups) and the shared request queues that enforce the rate limits |
| `internal/mbz/`, `internal/cfg/`, `internal/summary/` | MusicBrainz client, configuration, per-period aggregates for the web UI |
| `web/` | the server-rendered interface (`html/template` + htmx), assets in `web/static`, templates in `web/templates` |
| `db/migrations_sqlite/` | goose migrations, `NNN_name.sql`, embedded and applied on every start |
| `docs-hugo/` | the documentation site; `content/reference/commands.md` is the user-facing command reference |
| `system-files/`, `Dockerfile`, `make-*-tar.sh` | packaging for FreeBSD, Linux, macOS and Windows |

## Project conventions

* The API writes exactly one thing: `POST /apis/listenbrainz/1/submit-listens`.
  Its only read endpoints are `GET /apis/listenbrainz/1/validate-token` and
  `GET /apis/web/v1/health`. Everything else that changes the
  library — deleting, merging, aliases, MBIDs, keys, accounts — is a CLI command, so
  a scrobble key can never rewrite the library.
* Destructive commands ask for a word before they act (`DELETE`, `MERGE`, `PURGE`,
  `SET`, `FIX`, `DESTROY_AND_RESTORE`; `cleanup-by-subsonic` asks for
  `DELETE_MORE_THAN_10` above ten listens) and `-force` skips the question. New
  commands that delete follow that pattern instead of inventing their own.
* A command that touches many rows shows only what it changes in the summary before
  the confirmation: what it leaves alone is counted. `-show-all` brings those entries
  back, so the question stays about the change and the whole picture stays reachable.
* A new command needs three places: an entry in `commands()` in `main.go`, the
  overview pasted at the top of `docs-hugo/content/reference/commands.md` — it is the
  output of `raigeki help` and has to stay identical to it — and a section explaining
  it further down the same file. The `README.md` only points at both.
* Commands are wired the same way: `engine.Thing(getenv, w, version, commit, …)` opens
  the store through `initLogger`/`connectDB`. One that asks before it acts takes
  `confirm io.Reader` before `version` and a `force bool` after its ids. The database
  work sits in a `thingData(ctx, l, store, …)` function — the deletes and the merges
  share one parameterised helper — so a test can hand in its own store.
* Commits: `<area>: <imperative summary>` with `cli:`, `web:`, `api:`, `db:`, `make:`,
  `docs:`, `images:`, `catalog:`, `engine:`, `cfg:`, `system:`, `notices:`. Keep the
  message short: a subject and two or three sentences saying why this is the change
  — the case that broke, the refusal, the measurement when it carries the decision.
  Not a list of touched files, not an essay.
* Numbers in the UI, documentation and commit messages are measured, not estimated.
  If a claim cannot be backed by a measurement, leave it out.

## Getting the database right

* SQLite with `foreign_keys=ON`. Triggers delete a release when its last artist link
  goes, which cascades to its tracks and their listens — a delete of "one artist" can
  therefore take listening history with it. Commands that remove artist links refuse
  when the item would be left without a name or the release would vanish.
* A duration can only be written together with its source (`duration_source`, see
  `internal/models/duration.go` and `db.UpdateTrackOpts`): `scrobble`, `musicbrainz`,
  `subsonic`, `import`, `manual` or `unknown`.
* goose needs `-- +goose StatementBegin/End` around triggers, and every migration is a
  new numbered file — never edit one that has shipped.

## Gotchas that cost time

* `sqlite.NewInMemory()` uses `SetMaxOpenConns(1)`. A store method that reads or
  writes through `s.db` while its own transaction is open deadlocks, because the
  transaction holds the only connection; on a file database the same code fails
  with `SQLITE_BUSY` after the 5 s `busy_timeout` as soon as the transaction has
  written. Inside a transaction, use `tx` for every statement. `MergeAlbums` still
  reads the artists through `s.db`, so the merge path of `fix-album-titles` runs
  against a file database (`long_test.go`, `TestFixAlbumTitlesMerges`); `UpdateTrack`
  writes the artist links with its transaction and is covered in memory
  (`internal/db/sqlite/track_test.go`).
* `cfg.Load` is backed by a `sync.Once`: `engine.Run` and every CLI command reach it
  through `initLogger`, the tests in `TestMain`. Do not add a second loader, and keep
  helpers that tests need free of configuration reads.
* The `db.DB` interface in `internal/db/db.go` is the seam for tests; a new store
  method belongs there, in `internal/db/sqlite`, and not as a package-level function.
* Rate limits come from the environment (`RAIGEKI_MUSICBRAINZ_RATE_LIMIT`,
  `RAIGEKI_SUBSONIC_RATE_LIMIT`) and are enforced by one shared queue per client, so a
  long run has to log progress instead of looking stuck.

## Tests

* A test database lies in `test_db_dir/`, its environment variables in `test.env`.
  If either is missing, ask for it instead of building a substitute.
* `internal/db/sqlite/*_test.go` — in-memory database, one test per behaviour; the
  table of the store is the thing under test.
* `engine/*_test.go` — two kinds: unit tests that call the `…Data` function with an
  in-memory store and a stub for the outside world, and `long_test.go`, which starts
  the whole engine on a temporary directory and a free port. It talks HTTP where a
  request is the thing under test — scrobbling — and reads the library through the
  store, because the API does not hand it out.
* `web/web_test.go` — `httptest` against the rendered pages.
* Assertions use `testify` (`require` for the setup, `assert` for the checks). Test
  names say what happens, not which function is called.

## Working on this repository

* Change what the task asks for, in the place it belongs. Do not reformat untouched
  code, and do not touch the `Makefile`, the packaging or the CI unless the task is
  about them.
* Commit only when asked to — never on my own initiative, not even when a task
  looks finished or `make check` is green. Implementing a change and committing it
  are two separate steps: after the work is done and tested, stop and wait for an
  explicit "commit". The same goes for `git push` and for rewriting already pushed
  history (`amend`, `rebase`, `--force`): only on an explicit request.
* When something does not work, find the cause in the code and fix that; do not
  remove the test or the check that noticed it.
