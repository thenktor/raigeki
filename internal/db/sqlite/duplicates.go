package sqlite

import (
	"context"
	"fmt"

	"github.com/thenktor/raigeki/internal/db"
)

// DuplicateArtists lists every artist with the name the report compares and how
// often it was listened to.
func (s *Sqlite) DuplicateArtists(ctx context.Context) ([]db.DuplicateItem, error) {
	return s.duplicateItems(ctx, `
		SELECT a.id, awn.name, '', '', a.musicbrainz_id IS NOT NULL,
		       COALESCE((SELECT SUM(t.listen_count) FROM artist_tracks at2
		                  JOIN tracks t ON t.id = at2.track_id
		                 WHERE at2.artist_id = a.id), 0),
		       0
		FROM artists a
		JOIN artists_with_name awn ON awn.id = a.id`)
}

// DuplicateAlbums lists albums together with their artist's name, because the same
// title under another artist is not a duplicate.
func (s *Sqlite) DuplicateAlbums(ctx context.Context) ([]db.DuplicateItem, error) {
	return s.duplicateItems(ctx, `
		SELECT r.id, r.title,
		       COALESCE((SELECT awn.name FROM artist_releases ar
		                  JOIN artists_with_name awn ON awn.id = ar.artist_id
		                 WHERE ar.release_id = r.id AND ar.is_primary = 1 LIMIT 1), ''),
		       '',
		       r.musicbrainz_id IS NOT NULL,
		       COALESCE((SELECT SUM(t.listen_count) FROM tracks t WHERE t.release_id = r.id), 0),
		       r.various_artists
		FROM releases_with_title r`)
}

// DuplicateTracks lists tracks with the album they are on: the same title on two
// albums is a live version as often as it is a duplicate.
func (s *Sqlite) DuplicateTracks(ctx context.Context) ([]db.DuplicateItem, error) {
	return s.duplicateItems(ctx, `
		SELECT t.id, twt.title,
		       COALESCE((SELECT awn.name FROM artist_tracks at2
		                  JOIN artists_with_name awn ON awn.id = at2.artist_id
		                 WHERE at2.track_id = t.id AND at2.is_primary = 1 LIMIT 1), ''),
		       COALESCE((SELECT rw.title FROM releases_with_title rw WHERE rw.id = t.release_id LIMIT 1), ''),
		       t.musicbrainz_id IS NOT NULL,
		       t.listen_count,
		       0
		FROM tracks t
		JOIN tracks_with_title twt ON twt.id = t.id`)
}

// duplicateItems runs a query shaped for the duplicate report.
func (s *Sqlite) duplicateItems(ctx context.Context, query string) ([]db.DuplicateItem, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("duplicateItems: %w", err)
	}
	defer rows.Close()
	var out []db.DuplicateItem
	for rows.Next() {
		var item db.DuplicateItem
		var hasMbz, various int
		if err := rows.Scan(&item.ID, &item.Name, &item.Artist, &item.Group, &hasMbz, &item.Listens, &various); err != nil {
			return nil, fmt.Errorf("duplicateItems: scan: %w", err)
		}
		item.HasMbz = hasMbz == 1
		item.VariousArtists = various == 1
		out = append(out, item)
	}
	return out, rows.Err()
}
