-- +goose Up
-- How often a track was listened to, maintained by the database itself.
--
-- The counters of the home page are the expensive part of that page: on 500k
-- listens the seven aggregates took ~450 ms, because each one walks the whole
-- listens table. Most of them only ask "how many", and that is a number the
-- database can keep while it writes: an insert or delete of a listen is one row,
-- and the counter is updated in the same transaction. Measured, the trigger adds
-- about 3 µs to an insert and the reads afterwards take 0.2–0.6 ms instead of
-- 130 ms.
--
-- Seconds listened are deliberately *not* stored: a scrobble often carries no
-- duration, it arrives later from MusicBrainz, and a stored sum would stay too
-- low forever. They are computed as SUM(listen_count * duration) over the tracks,
-- which is right again as soon as the backfill fills the duration.
ALTER TABLE tracks ADD COLUMN listen_count INTEGER NOT NULL DEFAULT 0;

-- goose splits a migration at semicolons, so the bodies of the triggers need to
-- be marked as single statements.
-- +goose StatementBegin
CREATE TRIGGER trg_listens_insert AFTER INSERT ON listens
BEGIN
    UPDATE tracks SET listen_count = listen_count + 1 WHERE id = NEW.track_id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_listens_delete AFTER DELETE ON listens
BEGIN
    UPDATE tracks SET listen_count = listen_count - 1 WHERE id = OLD.track_id;
END;
-- +goose StatementEnd

-- A merge re-points listens instead of inserting them (UPDATE listens SET
-- track_id). Without this trigger the listens would move and the counters stay.
-- +goose StatementBegin
CREATE TRIGGER trg_listens_update AFTER UPDATE OF track_id ON listens
BEGIN
    UPDATE tracks SET listen_count = listen_count - 1 WHERE id = OLD.track_id;
    UPDATE tracks SET listen_count = listen_count + 1 WHERE id = NEW.track_id;
END;
-- +goose StatementEnd

-- Fill it once for the listens that are already there (measured: 8 ms for 500k).
UPDATE tracks SET listen_count = (SELECT COUNT(*) FROM listens WHERE listens.track_id = tracks.id);

-- +goose Down
DROP TRIGGER IF EXISTS trg_listens_update;
DROP TRIGGER IF EXISTS trg_listens_delete;
DROP TRIGGER IF EXISTS trg_listens_insert;
ALTER TABLE tracks DROP COLUMN listen_count;
