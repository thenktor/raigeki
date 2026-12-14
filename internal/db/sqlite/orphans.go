package sqlite

import (
	"context"
	"fmt"

	"github.com/thenktor/raigeki/internal/db"
)

// OrphanCounts counts the rows the cleanup after a merge or a delete removes.
// It looks at the whole library, which is the point: a cascade that missed
// something is invisible otherwise.
func (s *Sqlite) OrphanCounts(ctx context.Context) (db.Orphans, error) {
	var o db.Orphans
	queries := []struct {
		dst  *int64
		name string
		stmt string
	}{
		{&o.TracksWithoutArtists, "tracks without an artist", `
			SELECT COUNT(*) FROM tracks t
			WHERE NOT EXISTS (SELECT 1 FROM artist_tracks at2 WHERE at2.track_id = t.id)`},
		{&o.AlbumsWithoutArtists, "albums without an artist", `
			SELECT COUNT(*) FROM releases r
			WHERE NOT EXISTS (SELECT 1 FROM artist_releases ar WHERE ar.release_id = r.id)`},
		{&o.AlbumsWithoutTracks, "albums without a track", `
			SELECT COUNT(*) FROM releases r
			WHERE NOT EXISTS (SELECT 1 FROM tracks t WHERE t.release_id = r.id)`},
		{&o.ArtistsWithoutTracks, "artists without a track", `
			SELECT COUNT(*) FROM artists a
			WHERE NOT EXISTS (SELECT 1 FROM artist_tracks at2 WHERE at2.artist_id = a.id)`},
		{&o.TracksWithoutListens, "tracks without a listen", `
			SELECT COUNT(*) FROM tracks WHERE listen_count = 0`},
	}
	for _, q := range queries {
		if err := s.db.QueryRowContext(ctx, q.stmt).Scan(q.dst); err != nil {
			return o, fmt.Errorf("OrphanCounts: %s: %w", q.name, err)
		}
	}
	return o, nil
}

// OrphanRows lists what OrphanCounts counts, in the same order and with the same
// criterion: a track of an album that still has an artist is an orphan track, and a
// track whose counter says 0 is listed as without a listen.
func (s *Sqlite) OrphanRows(ctx context.Context) (db.OrphanRows, error) {
	var rows db.OrphanRows
	var err error
	if rows.TracksWithoutArtists, err = s.orphanRows(ctx, "tracks without an artist", `
		SELECT t.id, twt.title, rwt.title, t.listen_count
		FROM tracks t
		JOIN tracks_with_title twt ON twt.id = t.id
		JOIN releases_with_title rwt ON rwt.id = t.release_id
		WHERE NOT EXISTS (SELECT 1 FROM artist_tracks at2 WHERE at2.track_id = t.id)
		ORDER BY t.listen_count DESC, twt.title`); err != nil {
		return rows, err
	}
	if rows.AlbumsWithoutArtists, err = s.orphanRows(ctx, "albums without an artist", `
		SELECT r.id, rwt.title, '', (SELECT COUNT(*) FROM tracks t WHERE t.release_id = r.id)
		FROM releases r
		JOIN releases_with_title rwt ON rwt.id = r.id
		WHERE NOT EXISTS (SELECT 1 FROM artist_releases ar WHERE ar.release_id = r.id)
		ORDER BY rwt.title`); err != nil {
		return rows, err
	}
	// The artist is what tells one empty album from another: a compilation and the
	// single-artist album a scrobble made for the same title look alike otherwise.
	if rows.AlbumsWithoutTracks, err = s.orphanRows(ctx, "albums without a track", `
		SELECT r.id, rwt.title,
		       COALESCE((SELECT awn.name FROM artist_releases ar
		                  JOIN artists_with_name awn ON awn.id = ar.artist_id
		                 WHERE ar.release_id = r.id
		                 ORDER BY ar.is_primary DESC, awn.name LIMIT 1), ''),
		       0
		FROM releases r
		JOIN releases_with_title rwt ON rwt.id = r.id
		WHERE NOT EXISTS (SELECT 1 FROM tracks t WHERE t.release_id = r.id)
		ORDER BY rwt.title`); err != nil {
		return rows, err
	}
	if rows.ArtistsWithoutTracks, err = s.orphanRows(ctx, "artists without a track", `
		SELECT a.id, awn.name, '', 0
		FROM artists a
		JOIN artists_with_name awn ON awn.id = a.id
		WHERE NOT EXISTS (SELECT 1 FROM artist_tracks at2 WHERE at2.artist_id = a.id)
		ORDER BY awn.name`); err != nil {
		return rows, err
	}
	if rows.TracksWithoutListens, err = s.orphanRows(ctx, "tracks without a listen", `
		SELECT t.id, twt.title, rwt.title, 0
		FROM tracks t
		JOIN tracks_with_title twt ON twt.id = t.id
		JOIN releases_with_title rwt ON rwt.id = t.release_id
		WHERE t.listen_count = 0
		ORDER BY twt.title`); err != nil {
		return rows, err
	}
	return rows, nil
}

// orphanRows runs one of the four queries above; they all answer the same four
// columns.
func (s *Sqlite) orphanRows(ctx context.Context, what, stmt string) ([]db.OrphanRow, error) {
	rows, err := s.db.QueryContext(ctx, stmt)
	if err != nil {
		return nil, fmt.Errorf("OrphanRows: %s: %w", what, err)
	}
	defer rows.Close()
	var out []db.OrphanRow
	for rows.Next() {
		var r db.OrphanRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Group, &r.Count); err != nil {
			return nil, fmt.Errorf("OrphanRows: %s: %w", what, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("OrphanRows: %s: %w", what, err)
	}
	return out, nil
}
