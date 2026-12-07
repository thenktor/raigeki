-- +goose Up
-- The release group groups all releases of an album (remasters, pressings,
-- different countries). Clients send it with every listen, but it was only used
-- for the Cover Art Archive lookup and then thrown away. It is stored now so the
-- image lookup can fall back to it without asking MusicBrainz again.
ALTER TABLE releases ADD COLUMN release_group_mbid TEXT;

-- +goose Down
ALTER TABLE releases DROP COLUMN release_group_mbid;
