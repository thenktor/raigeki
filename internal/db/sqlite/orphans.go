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
		{&o.ReleasesWithoutArtists, "releases without an artist", `
			SELECT COUNT(*) FROM releases r
			WHERE NOT EXISTS (SELECT 1 FROM artist_releases ar WHERE ar.release_id = r.id)`},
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
