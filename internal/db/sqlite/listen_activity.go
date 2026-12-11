package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/thenktor/raigeki/internal/db"
)

func (s *Sqlite) GetListenActivity(ctx context.Context, opts db.ListenActivityOpts) ([]db.ListenActivityItem, error) {
	if opts.Month != 0 && opts.Year == 0 {
		return nil, errors.New("GetListenActivity: year must be specified with month")
	}
	if opts.Range == 0 {
		opts.Range = db.DefaultRange
	}

	t1, t2 := db.ListenActivityOptsToTimes(opts)

	loc := opts.Timezone

	var rows *sql.Rows
	var err error

	switch {
	case opts.ArtistID > 0:
		rows, err = s.db.QueryContext(ctx, `
			SELECT (l.listened_at / 3600) * 3600 AS hour_bucket, COUNT(*) AS listen_count
			FROM listens l
			JOIN artist_tracks at2 ON l.track_id = at2.track_id
			WHERE l.listened_at >= ? AND l.listened_at < ? AND at2.artist_id = ?
			GROUP BY hour_bucket`,
			t1.Unix(), t2.Unix(), opts.ArtistID,
		)
	case opts.AlbumID > 0:
		rows, err = s.db.QueryContext(ctx, `
			SELECT (l.listened_at / 3600) * 3600 AS hour_bucket, COUNT(*) AS listen_count
			FROM listens l
			JOIN tracks t ON l.track_id = t.id
			WHERE l.listened_at >= ? AND l.listened_at < ? AND t.release_id = ?
			GROUP BY hour_bucket`,
			t1.Unix(), t2.Unix(), opts.AlbumID,
		)
	case opts.TrackID > 0:
		rows, err = s.db.QueryContext(ctx, `
			SELECT (listened_at / 3600) * 3600 AS hour_bucket, COUNT(*) AS listen_count
			FROM listens
			WHERE listened_at >= ? AND listened_at < ? AND track_id = ?
			GROUP BY hour_bucket`,
			t1.Unix(), t2.Unix(), opts.TrackID,
		)
	default:
		rows, err = s.db.QueryContext(ctx, `
			SELECT (listened_at / 3600) * 3600 AS hour_bucket, COUNT(*) AS listen_count
			FROM listens
			WHERE listened_at >= ? AND listened_at < ?
			GROUP BY hour_bucket`,
			t1.Unix(), t2.Unix(),
		)
	}

	if err != nil {
		return nil, fmt.Errorf("GetListenActivity: %w", err)
	}
	defer rows.Close()

	countsByDay := make(map[time.Time]int)

	for rows.Next() {
		var hourUnix int64
		var count int
		if err := rows.Scan(&hourUnix, &count); err != nil {
			return nil, err
		}

		// Convert the UTC hour block to a Go time object localized to the user's timezone
		t := time.Unix(hourUnix, 0).In(loc)

		// Strip the hours/minutes/seconds to collapse it into a pure calendar day
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)

		countsByDay[day] += count
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Convert the map to the final slice and sort it chronologically
	activity := make([]db.ListenActivityItem, 0, len(countsByDay))
	for day, count := range countsByDay {
		activity = append(activity, db.ListenActivityItem{
			Start:   day,
			Listens: int64(count),
		})
	}

	sort.Slice(activity, func(i, j int) bool {
		return activity[i].Start.Before(activity[j].Start)
	})

	return activity, nil
}

func (s *Sqlite) GetListenStreak(ctx context.Context, opts db.ListenActivityOpts) (int, error) {
	loc := opts.Timezone
	if loc == nil {
		loc = time.UTC
	}

	now := time.Now().In(loc)
	endOfToday := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 999999999, loc)

	var rows *sql.Rows
	var err error

	switch {
	case opts.ArtistID > 0:
		rows, err = s.db.QueryContext(ctx, `
			SELECT (l.listened_at / 3600) * 3600 AS hour_bucket
			FROM listens l
			JOIN artist_tracks at2 ON l.track_id = at2.track_id
			WHERE l.listened_at <= ? AND at2.artist_id = ?
			GROUP BY hour_bucket
			ORDER BY hour_bucket DESC`,
			endOfToday.Unix(), opts.ArtistID,
		)
	case opts.AlbumID > 0:
		rows, err = s.db.QueryContext(ctx, `
			SELECT (l.listened_at / 3600) * 3600 AS hour_bucket
			FROM listens l
			JOIN tracks t ON l.track_id = t.id
			WHERE l.listened_at <= ? AND t.release_id = ?
			GROUP BY hour_bucket
			ORDER BY hour_bucket DESC`,
			endOfToday.Unix(), opts.AlbumID,
		)
	case opts.TrackID > 0:
		rows, err = s.db.QueryContext(ctx, `
			SELECT (listened_at / 3600) * 3600 AS hour_bucket
			FROM listens
			WHERE listened_at <= ? AND track_id = ?
			GROUP BY hour_bucket
			ORDER BY hour_bucket DESC`,
			endOfToday.Unix(), opts.TrackID,
		)
	default:
		rows, err = s.db.QueryContext(ctx, `
			SELECT (listened_at / 3600) * 3600 AS hour_bucket
			FROM listens
			WHERE listened_at <= ?
			GROUP BY hour_bucket
			ORDER BY hour_bucket DESC`,
			endOfToday.Unix(),
		)
	}
	if err != nil {
		return 0, fmt.Errorf("GetListenStreak: %w", err)
	}
	defer rows.Close()

	daySet := make(map[time.Time]struct{})
	for rows.Next() {
		var hourUnix int64
		if err := rows.Scan(&hourUnix); err != nil {
			return 0, fmt.Errorf("GetListenStreak: %w", err)
		}
		t := time.Unix(hourUnix, 0).In(loc)
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		daySet[day] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	days := make([]time.Time, 0, len(daySet))
	for day := range daySet {
		days = append(days, day)
	}
	sort.Slice(days, func(i, j int) bool {
		return days[i].After(days[j])
	})

	if len(days) == 0 {
		return 0, nil
	}

	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1)
	if days[0].Before(yesterday) {
		return 0, nil
	}

	streak := 0
	expected := days[0]
	for _, day := range days {
		if !day.Equal(expected) {
			break
		}
		streak++
		expected = expected.AddDate(0, 0, -1)
	}

	return streak, nil
}

// GetListenYears returns every calendar year that has listens, newest first.
func (s *Sqlite) GetListenYears(ctx context.Context, tz *time.Location) ([]int, error) {
	if tz == nil {
		tz = time.UTC
	}
	// MIN/MAX come straight from idx_listens_listened_at; instead of evaluating
	// strftime on every row of the history, each candidate year between them is
	// probed with one index range scan that stops at the first row.
	var minL, maxL int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MIN(listened_at), 0), COALESCE(MAX(listened_at), 0) FROM listens WHERE listened_at > 0`).
		Scan(&minL, &maxL)
	if err != nil {
		return nil, fmt.Errorf("GetListenYears: %w", err)
	}
	if minL <= 0 || maxL < minL {
		return nil, nil
	}

	first := time.Unix(minL, 0).In(tz).Year()
	last := time.Unix(maxL, 0).In(tz).Year()
	years := make([]int, 0, last-first+1)
	for y := last; y >= first; y-- {
		from := time.Date(y, 1, 1, 0, 0, 0, 0, tz).Unix()
		to := time.Date(y+1, 1, 1, 0, 0, 0, 0, tz).Unix()
		var one int
		err := s.db.QueryRowContext(ctx,
			`SELECT 1 FROM listens WHERE listened_at >= ? AND listened_at < ? LIMIT 1`, from, to).Scan(&one)
		if err == nil {
			years = append(years, y)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("GetListenYears: probe year %d: %w", y, err)
		}
	}
	return years, nil
}
