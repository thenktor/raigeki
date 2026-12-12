-- +goose Up

-- Artists whose scrobbles the server drops instead of storing. No foreign key: a
-- rule has to outlive the artist it names, otherwise deleting the artist it was
-- made for would quietly delete the rule as well and the next scrobble would
-- bring the artist straight back.
CREATE TABLE ignored_artists (
    id         INTEGER PRIMARY KEY,
    name       TEXT NOT NULL CHECK (name <> ''),
    note       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);

-- Comparison is case-insensitive in Go, not here: SQLite's lower() only folds
-- ASCII. This index keeps the table from collecting the same spelling exactly
-- twice; two spellings that differ only in capitalisation are caught by the
-- comparison in Go, which runs before the insert.
CREATE UNIQUE INDEX idx_ignored_artists_name ON ignored_artists(name);

-- +goose Down
DROP TABLE ignored_artists;
