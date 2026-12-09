-- +goose Up
-- Where the duration of a track came from.
--
-- Until now a track only knew its duration, not who told it: a scrobble may carry
-- one, MusicBrainz knows the authoritative length, a Subsonic server has the file's
-- own tags, and an export brings whichever value its source had. That matters
-- because the write path only fills a duration when it is still 0 — the first
-- answer wins, forever. With the source stored, a wrong value can be traced back,
-- and a rule like "a lookup may replace what a client guessed" becomes possible.
--
-- Existing rows keep 'unknown': they were written before anything recorded this,
-- and guessing retroactively would be worse than saying so. Everything that writes
-- a duration from now on states its origin.
--
-- The source is a label, not a URL — unlike image_source, which holds the address
-- the picture came from. The values live in internal/models/duration.go.
ALTER TABLE tracks ADD COLUMN duration_source TEXT NOT NULL DEFAULT 'unknown';

-- +goose Down
ALTER TABLE tracks DROP COLUMN duration_source;
