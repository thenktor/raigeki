package sqlite

import (
	"context"
	"errors"
	"fmt"

	"github.com/thenktor/raigeki/internal/db"
)

// isAllTime reports whether a timeframe covers the whole history, and whether the
// counters that tracks carries (listen_count) can answer for it.
func isAllTime(tf db.Timeframe) bool {
	if tf.Year != 0 || tf.Month != 0 || tf.Week != 0 || tf.FromUnix != 0 || tf.ToUnix != 0 {
		return false
	}
	if !tf.From.IsZero() || !tf.To.IsZero() {
		return false
	}
	return tf.Period.IsZero() || tf.Period == db.PeriodAllTime
}

func (s *Sqlite) CountListens(ctx context.Context, timeframe db.Timeframe) (int64, error) {
	if isAllTime(timeframe) {
		// tracks.listen_count is maintained by triggers, so this is one row scan
		// over the library instead of one over the history.
		var count int64
		err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(listen_count), 0) FROM tracks`).Scan(&count)
		return count, err
	}
	t1, t2 := db.TimeframeToTimeRange(timeframe)
	var count int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM listens WHERE listened_at BETWEEN ? AND ?`,
		t1.Unix(), t2.Unix()).Scan(&count)
	return count, err
}

// ListenCountTotals returns what the per-track counters say and what the listens
// table actually holds. Both are cheap: a sum over the library and a count over
// the history.
func (s *Sqlite) ListenCountTotals(ctx context.Context) (counted, total int64, err error) {
	if err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(listen_count), 0) FROM tracks`).Scan(&counted); err != nil {
		return 0, 0, fmt.Errorf("ListenCountTotals: counted: %w", err)
	}
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM listens`).Scan(&total); err != nil {
		return 0, 0, fmt.Errorf("ListenCountTotals: total: %w", err)
	}
	return counted, total, nil
}

// RepairListenCounts rewrites every listen_count from the listens table and
// returns how many rows were touched.
func (s *Sqlite) RepairListenCounts(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE tracks
		   SET listen_count = (SELECT COUNT(*) FROM listens WHERE listens.track_id = tracks.id)
		 WHERE listen_count <> (SELECT COUNT(*) FROM listens WHERE listens.track_id = tracks.id)`)
	if err != nil {
		return 0, fmt.Errorf("RepairListenCounts: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("RepairListenCounts: rows affected: %w", err)
	}
	return n, nil
}

func (s *Sqlite) CountListensToItem(ctx context.Context, opts db.TimeListenedOpts) (int64, error) {
	t1, t2 := db.TimeframeToTimeRange(opts.Timeframe)
	var count int64
	var err error
	switch {
	case opts.ArtistID > 0:
		err = s.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM listens l
			JOIN artist_tracks at2 ON l.track_id = at2.track_id
			WHERE l.listened_at BETWEEN ? AND ? AND at2.artist_id = ?`,
			t1.Unix(), t2.Unix(), opts.ArtistID).Scan(&count)
	case opts.AlbumID > 0:
		err = s.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM listens l
			JOIN tracks t ON l.track_id = t.id
			WHERE l.listened_at BETWEEN ? AND ? AND t.release_id = ?`,
			t1.Unix(), t2.Unix(), opts.AlbumID).Scan(&count)
	case opts.TrackID > 0:
		err = s.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM listens
			WHERE listened_at BETWEEN ? AND ? AND track_id = ?`,
			t1.Unix(), t2.Unix(), opts.TrackID).Scan(&count)
	default:
		return 0, errors.New("CountListensToItem: an id must be provided")
	}
	if err != nil {
		return 0, fmt.Errorf("CountListensToItem: %w", err)
	}
	return count, nil
}

func (s *Sqlite) CountTimeListened(ctx context.Context, timeframe db.Timeframe) (int64, error) {
	if isAllTime(timeframe) {
		// Derived from the *current* durations on purpose: a track that got its
		// duration from MusicBrainz after the listens were stored corrects the
		// sum by itself. A stored sum would stay wrong for ever.
		var seconds int64
		err := s.db.QueryRowContext(ctx,
			`SELECT COALESCE(SUM(listen_count * duration), 0) FROM tracks`).Scan(&seconds)
		return seconds, err
	}
	t1, t2 := db.TimeframeToTimeRange(timeframe)
	var seconds int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(t.duration), 0)
		FROM listens l JOIN tracks t ON l.track_id = t.id
		WHERE l.listened_at BETWEEN ? AND ?`,
		t1.Unix(), t2.Unix()).Scan(&seconds)
	return seconds, err
}

func (s *Sqlite) CountTimeListenedToItem(ctx context.Context, opts db.TimeListenedOpts) (int64, error) {
	t1, t2 := db.TimeframeToTimeRange(opts.Timeframe)
	var seconds int64
	var err error
	switch {
	case opts.ArtistID > 0:
		err = s.db.QueryRowContext(ctx, `
			SELECT COALESCE(SUM(t.duration), 0)
			FROM listens l JOIN tracks t ON l.track_id = t.id
			JOIN artist_tracks at2 ON t.id = at2.track_id
			WHERE l.listened_at BETWEEN ? AND ? AND at2.artist_id = ?`,
			t1.Unix(), t2.Unix(), opts.ArtistID).Scan(&seconds)
	case opts.AlbumID > 0:
		err = s.db.QueryRowContext(ctx, `
			SELECT COALESCE(SUM(t.duration), 0)
			FROM listens l JOIN tracks t ON l.track_id = t.id
			WHERE l.listened_at BETWEEN ? AND ? AND t.release_id = ?`,
			t1.Unix(), t2.Unix(), opts.AlbumID).Scan(&seconds)
	case opts.TrackID > 0:
		err = s.db.QueryRowContext(ctx, `
			SELECT COALESCE(SUM(t.duration), 0)
			FROM listens l JOIN tracks t ON l.track_id = t.id
			WHERE l.listened_at BETWEEN ? AND ? AND t.id = ?`,
			t1.Unix(), t2.Unix(), opts.TrackID).Scan(&seconds)
	default:
		return 0, errors.New("CountTimeListenedToItem: an id must be provided")
	}
	if err != nil {
		return 0, fmt.Errorf("CountTimeListenedToItem: %w", err)
	}
	return seconds, nil
}
