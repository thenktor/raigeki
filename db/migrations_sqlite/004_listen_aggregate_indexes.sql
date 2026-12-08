-- +goose Up
-- Two aggregates of the home page and of the rewind page group listens into a
-- day or an hour bucket. Grouping by an expression cannot use an index on the
-- column, so SQLite built a temporary b-tree over every listen: measured on
-- 500k listens that was 50 ms per query. With an index on the expression the
-- same grouping reads sorted data and takes 13 ms.
CREATE INDEX IF NOT EXISTS idx_listens_day_bucket ON listens(((listened_at / 86400) * 86400));
CREATE INDEX IF NOT EXISTS idx_listens_hour_bucket ON listens(((listened_at / 3600) * 3600));

-- The counters walk all listens of a time range and look up the track of each
-- one. This index covers the range scan and the join key, so the table is not
-- touched: 500k listens went from 447 ms to 340 ms for the seven queries of the
-- home page together. It replaces idx_listens_listened_at, whose column is a
-- prefix of this one — keeping both cost space and write time for nothing.
CREATE INDEX IF NOT EXISTS idx_listens_listened_at_track_id ON listens(listened_at, track_id);
DROP INDEX IF EXISTS idx_listens_listened_at;

-- +goose Down
DROP INDEX IF EXISTS idx_listens_listened_at_track_id;
CREATE INDEX IF NOT EXISTS idx_listens_listened_at ON listens(listened_at);
DROP INDEX IF EXISTS idx_listens_hour_bucket;
DROP INDEX IF EXISTS idx_listens_day_bucket;
