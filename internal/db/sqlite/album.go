package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
)

func (s *Sqlite) GetAlbum(ctx context.Context, opts db.GetAlbumOpts) (*models.Album, error) {
	if opts.MusicBrainzID != uuid.Nil {
		var id int32
		err := s.db.QueryRowContext(ctx,
			`SELECT id FROM releases WHERE musicbrainz_id = ? LIMIT 1`, opts.MusicBrainzID.String()).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("GetAlbum: by MbzID: %w", db.ErrNotFound)
		}
		if err != nil {
			return nil, fmt.Errorf("GetAlbum: by MbzID: %w", err)
		}
		opts.ID = id
	} else if opts.ArtistID != 0 && opts.Title != "" {
		var id int32
		err := s.db.QueryRowContext(ctx, `
			SELECT r.id FROM releases_with_title r
			JOIN artist_releases ar ON r.id = ar.release_id
			WHERE r.title = ? AND ar.artist_id = ? LIMIT 1`,
			opts.Title, opts.ArtistID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("GetAlbum: by artist+title: %w", db.ErrNotFound)
		}
		if err != nil {
			return nil, fmt.Errorf("GetAlbum: by artist+title: %w", err)
		}
		opts.ID = id
	} else if opts.ArtistID != 0 && len(opts.Titles) > 0 {
		id, err := s.releaseByArtistAndTitles(ctx, opts.ArtistID, opts.Titles, false)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("GetAlbum: by artist+titles: %w", db.ErrNotFound)
		}
		if err != nil {
			return nil, fmt.Errorf("GetAlbum: by artist+titles: %w", err)
		}
		opts.ID = id
	}

	return s.getAlbumByID(ctx, opts.ID)
}

func (s *Sqlite) getAlbumByID(ctx context.Context, id int32) (*models.Album, error) {
	var ret models.Album
	var mbzID, rgMbzID, image, imageSrc sql.NullString
	var variousArtists int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, musicbrainz_id, release_group_mbid, image, image_source, various_artists, title
		FROM releases_with_title WHERE id = ? LIMIT 1`, id).
		Scan(&ret.ID, &mbzID, &rgMbzID, &image, &imageSrc, &variousArtists, &ret.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("getAlbumByID: %w", db.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("getAlbumByID: %w", err)
	}
	ret.MbzID = parseNullableUUID(mbzID)
	ret.ReleaseGroupMbzID = parseNullableUUID(rgMbzID)
	ret.Image = catalog.BuildImageList(parseNullableUUID(image))
	ret.VariousArtists = variousArtists == 1

	artists, err := s.artistsForRelease(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("getAlbumByID: artists: %w", err)
	}
	ret.Artists = artists

	// From the per-track counters: one scan over the release's tracks instead of
	// one over the listens table.
	s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(t.listen_count), 0), COALESCE(SUM(t.listen_count * t.duration), 0)
		FROM tracks t WHERE t.release_id = ?`,
		id).Scan(&ret.ListenCount, &ret.TimeListened)

	var firstListenUnix int64
	err = s.db.QueryRowContext(ctx, `
		SELECT l.listened_at FROM listens l JOIN tracks t ON l.track_id = t.id
		WHERE t.release_id = ? ORDER BY l.listened_at ASC LIMIT 1`, id).Scan(&firstListenUnix)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("getAlbumByID: first listen: %w", err)
	}
	ret.FirstListen = firstListenUnix

	var rank int64
	s.db.QueryRowContext(ctx, `
		SELECT rank FROM (
			SELECT release_id,
			       RANK() OVER (ORDER BY SUM(listen_count) DESC) AS rank
			FROM tracks GROUP BY release_id
			HAVING SUM(listen_count) > 0
		) WHERE release_id = ?`, id).Scan(&rank)
	ret.AllTimeRank = rank

	return &ret, nil
}

func (s *Sqlite) releaseByArtistAndTitles(ctx context.Context, artistID int32, titles []string, requireNoMbzID bool) (int32, error) {
	if len(titles) == 0 {
		return 0, errors.New("releaseByArtistAndTitles: no titles provided")
	}
	placeholders := strings.Repeat("?,", len(titles))
	placeholders = placeholders[:len(placeholders)-1]

	noMbz := ""
	if requireNoMbzID {
		noMbz = " AND r.musicbrainz_id IS NULL"
	}
	query := fmt.Sprintf(`
		SELECT r.id FROM releases_with_title r
		JOIN artist_releases ar ON r.id = ar.release_id
		WHERE r.title IN (%s) AND ar.artist_id = ?%s LIMIT 1`, placeholders, noMbz)

	args := make([]any, len(titles)+1)
	for i, t := range titles {
		args[i] = t
	}
	args[len(titles)] = artistID

	var id int32
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&id)
	return id, err
}

func (s *Sqlite) GetAlbumWithNoMbzIDByTitles(ctx context.Context, artistId int32, titles []string) (*models.Album, error) {
	if artistId == 0 || len(titles) == 0 {
		return nil, errors.New("GetAlbumWithNoMbzIDByTitles: insufficient information")
	}
	id, err := s.releaseByArtistAndTitles(ctx, artistId, titles, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("GetAlbumWithNoMbzIDByTitles: %w", db.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("GetAlbumWithNoMbzIDByTitles: %w", err)
	}
	return s.getAlbumByID(ctx, id)
}

func (s *Sqlite) SaveAlbum(ctx context.Context, opts db.SaveAlbumOpts) (*models.Album, error) {
	if len(opts.ArtistIDs) < 1 {
		return nil, errors.New("SaveAlbum: required parameter 'ArtistIDs' missing")
	}
	if slices.Contains(opts.ArtistIDs, 0) {
		return nil, errors.New("SaveAlbum: none of 'ArtistIDs' may be 0")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("SaveAlbum: BeginTx: %w", err)
	}
	defer tx.Rollback()

	variousArtistsInt := 0
	if opts.VariousArtists {
		variousArtistsInt = 1
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO releases (musicbrainz_id, release_group_mbid, various_artists, image, image_source) VALUES (?,?,?,?,?)`,
		nullableUUID(&opts.MusicBrainzID), nullableUUID(&opts.ReleaseGroupMbzID), variousArtistsInt,
		nullableUUID(&opts.Image),
		sql.NullString{String: opts.ImageSrc, Valid: opts.ImageSrc != ""},
	)
	if err != nil {
		return nil, fmt.Errorf("SaveAlbum: insert: %w", err)
	}
	id64, _ := res.LastInsertId()
	id := int32(id64)

	for i, artistID := range opts.ArtistIDs {
		isPrimary := 0
		if i == 0 {
			isPrimary = 1
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO artist_releases (artist_id, release_id, is_primary) VALUES (?,?,?)`,
			artistID, id, isPrimary); err != nil {
			return nil, fmt.Errorf("SaveAlbum: associate artist: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO release_aliases (release_id, alias, source, is_primary) VALUES (?,?,?,1)`,
		id, opts.Title, "Canonical"); err != nil {
		return nil, fmt.Errorf("SaveAlbum: canonical alias: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("SaveAlbum: commit: %w", err)
	}

	if len(opts.Aliases) > 0 {
		s.SaveAlbumAliases(ctx, id, opts.Aliases, "MusicBrainz")
	}

	ret := &models.Album{
		ID:             id,
		Title:          opts.Title,
		VariousArtists: opts.VariousArtists,
	}
	if opts.MusicBrainzID != uuid.Nil {
		u := opts.MusicBrainzID
		ret.MbzID = &u
	}
	if opts.Image != uuid.Nil {
		u := opts.Image
		ret.Image = catalog.BuildImageList(&u)
	}
	return ret, nil
}

func (s *Sqlite) SaveAlbumAliases(ctx context.Context, id int32, aliases []string, source string) error {
	if id == 0 {
		return errors.New("SaveAlbumAliases: album id not specified")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("SaveAlbumAliases: BeginTx: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `SELECT alias FROM release_aliases WHERE release_id = ?`, id)
	if err != nil {
		return fmt.Errorf("SaveAlbumAliases: fetch existing: %w", err)
	}
	for rows.Next() {
		var a string
		rows.Scan(&a)
		aliases = append(aliases, a)
	}
	rows.Close()

	utils.Unique(&aliases)
	for _, alias := range aliases {
		alias = strings.TrimSpace(alias)
		if alias == "" {
			return errors.New("SaveAlbumAliases: aliases cannot be blank")
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO release_aliases (release_id, alias, source, is_primary) VALUES (?,?,?,0)`,
			id, alias, source); err != nil {
			return fmt.Errorf("SaveAlbumAliases: insert: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Sqlite) UpdateAlbum(ctx context.Context, opts db.UpdateAlbumOpts) error {
	if opts.ID == 0 {
		return errors.New("UpdateAlbum: missing album id")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("UpdateAlbum: BeginTx: %w", err)
	}
	defer tx.Rollback()

	if opts.MusicBrainzID != uuid.Nil {
		// A different release belongs to a different release group, so a stored
		// group has to go: the backfill looks the new one up. The CASE reads the
		// old row, so an unchanged id keeps the group it already has.
		if _, err := tx.ExecContext(ctx,
			`UPDATE releases
			    SET musicbrainz_id = ?,
			        release_group_mbid = CASE WHEN musicbrainz_id = ? THEN release_group_mbid ELSE NULL END
			  WHERE id = ?`,
			opts.MusicBrainzID.String(), opts.MusicBrainzID.String(), opts.ID); err != nil {
			return fmt.Errorf("UpdateAlbum: mbzid: %w", err)
		}
	}
	if opts.ReleaseGroupMbzID != uuid.Nil {
		// Only fill, never replace: another release of the same group may
		// already have taught us the value.
		if _, err := tx.ExecContext(ctx,
			`UPDATE releases SET release_group_mbid = ? WHERE id = ? AND release_group_mbid IS NULL`,
			opts.ReleaseGroupMbzID.String(), opts.ID); err != nil {
			return fmt.Errorf("UpdateAlbum: release group: %w", err)
		}
	}
	if opts.ClearImage && opts.Image == uuid.Nil {
		if _, err := tx.ExecContext(ctx,
			`UPDATE releases SET image = NULL, image_source = NULL WHERE id = ?`,
			opts.ID); err != nil {
			return fmt.Errorf("UpdateAlbum: clear image: %w", err)
		}
	}
	if opts.Image != uuid.Nil {
		if opts.ImageSrc == "" {
			return errors.New("UpdateAlbum: image source must be provided when updating an image")
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE releases SET image = ?, image_source = ? WHERE id = ?`,
			opts.Image.String(), opts.ImageSrc, opts.ID); err != nil {
			return fmt.Errorf("UpdateAlbum: image: %w", err)
		}
	}
	if len(opts.RemoveArtists) > 0 {
		for _, aid := range opts.RemoveArtists {
			// The tracks first: the album must not keep an artist that none of
			// its tracks names any more.
			if _, err := tx.ExecContext(ctx, `
				DELETE FROM artist_tracks
				WHERE artist_id = ?
				  AND is_primary = false
				  AND track_id IN (SELECT id FROM tracks WHERE release_id = ?)`,
				aid, opts.ID); err != nil {
				return fmt.Errorf("UpdateAlbum: RemoveArtists: track links: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `
				DELETE FROM artist_releases
				WHERE artist_id = ? AND release_id = ? AND is_primary = false`,
				aid, opts.ID); err != nil {
				return fmt.Errorf("UpdateAlbum: RemoveArtists: album link: %w", err)
			}
		}
		// A track the removal left without any artist is a leftover, unless it
		// has listens: those are a history somebody wants to keep.
		if err := cleanReleaseTracks(ctx, tx, opts.ID); err != nil {
			return fmt.Errorf("UpdateAlbum: %w", err)
		}
		for _, aid := range opts.RemoveArtists {
			if err := cleanArtist(ctx, tx, aid); err != nil {
				return fmt.Errorf("UpdateAlbum: %w", err)
			}
		}
	}
	if opts.VariousArtistsUpdate {
		v := 0
		if opts.VariousArtistsValue {
			v = 1
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE releases SET various_artists = ? WHERE id = ?`, v, opts.ID); err != nil {
			return fmt.Errorf("UpdateAlbum: various_artists: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Sqlite) DeleteAlbum(ctx context.Context, id int32) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("DeleteAlbum: BeginTx: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx,
		`SELECT artist_id FROM artist_releases WHERE release_id = ?`, id)
	if err != nil {
		return fmt.Errorf("DeleteAlbum: read artists: %w", err)
	}
	var artistIDs []int32
	for rows.Next() {
		var artistID int32
		if err := rows.Scan(&artistID); err != nil {
			rows.Close()
			return fmt.Errorf("DeleteAlbum: scan artist: %w", err)
		}
		artistIDs = append(artistIDs, artistID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("DeleteAlbum: read artists: %w", err)
	}

	// Tracks and their listens go with the album through the cascade.
	if _, err := tx.ExecContext(ctx, `DELETE FROM releases WHERE id = ?`, id); err != nil {
		return fmt.Errorf("DeleteAlbum: delete: %w", err)
	}
	for _, artistID := range artistIDs {
		if err := cleanArtist(ctx, tx, artistID); err != nil {
			return fmt.Errorf("DeleteAlbum: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Sqlite) DeleteAlbumAlias(ctx context.Context, id int32, alias string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM release_aliases WHERE release_id = ? AND alias = ? AND is_primary = 0`,
		id, alias)
	return err
}

func (s *Sqlite) GetAllAlbumAliases(ctx context.Context, id int32) ([]models.Alias, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT alias, source, is_primary FROM release_aliases WHERE release_id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("GetAllAlbumAliases: %w", err)
	}
	defer rows.Close()
	var aliases []models.Alias
	for rows.Next() {
		var a models.Alias
		var isPrimary int
		if err := rows.Scan(&a.Alias, &a.Source, &isPrimary); err != nil {
			return nil, err
		}
		a.ID = id
		a.Primary = isPrimary == 1
		aliases = append(aliases, a)
	}
	return aliases, rows.Err()
}

func (s *Sqlite) SetPrimaryAlbumAlias(ctx context.Context, id int32, alias string) error {
	if id == 0 {
		return errors.New("SetPrimaryAlbumAlias: album id not specified")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("SetPrimaryAlbumAlias: BeginTx: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx,
		`SELECT alias, is_primary FROM release_aliases WHERE release_id = ?`, id)
	if err != nil {
		return fmt.Errorf("SetPrimaryAlbumAlias: fetch: %w", err)
	}
	var primary, exists string
	for rows.Next() {
		var a string
		var isPrimary int
		rows.Scan(&a, &isPrimary)
		if isPrimary == 1 {
			primary = a
		}
		if a == alias {
			exists = a
		}
	}
	rows.Close()

	if primary == alias {
		return nil
	}
	if exists == "" {
		return errors.New("SetPrimaryAlbumAlias: alias does not exist")
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE release_aliases SET is_primary = 1 WHERE release_id = ? AND alias = ?`, id, alias); err != nil {
		return fmt.Errorf("SetPrimaryAlbumAlias: set new: %w", err)
	}
	if primary != "" {
		if _, err := tx.ExecContext(ctx,
			`UPDATE release_aliases SET is_primary = 0 WHERE release_id = ? AND alias = ?`, id, primary); err != nil {
			return fmt.Errorf("SetPrimaryAlbumAlias: clear old: %w", err)
		}
	}
	return tx.Commit()
}

// ArtistOnAlbum counts the tracks of an album that credit an artist and names the
// ones that credit them first.
func (s *Sqlite) ArtistOnAlbum(ctx context.Context, albumID, artistID int32) (int, []string, error) {
	var tracks int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM artist_tracks at2
		JOIN tracks t ON t.id = at2.track_id
		WHERE t.release_id = ? AND at2.artist_id = ?`,
		albumID, artistID).Scan(&tracks); err != nil {
		return 0, nil, fmt.Errorf("ArtistOnAlbum: count: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT twt.title
		FROM artist_tracks at2
		JOIN tracks t ON t.id = at2.track_id
		JOIN tracks_with_title twt ON twt.id = t.id
		WHERE t.release_id = ? AND at2.artist_id = ? AND at2.is_primary = 1
		ORDER BY twt.title`, albumID, artistID)
	if err != nil {
		return 0, nil, fmt.Errorf("ArtistOnAlbum: primary: %w", err)
	}
	defer rows.Close()
	var primary []string
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			return 0, nil, fmt.Errorf("ArtistOnAlbum: primary: %w", err)
		}
		primary = append(primary, title)
	}
	if err := rows.Err(); err != nil {
		return 0, nil, fmt.Errorf("ArtistOnAlbum: primary: %w", err)
	}
	return tracks, primary, nil
}

func (s *Sqlite) AddArtistsToAlbum(ctx context.Context, opts db.AddArtistsToAlbumOpts) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("AddArtistsToAlbum: BeginTx: %w", err)
	}
	defer tx.Rollback()
	for _, artistID := range opts.ArtistIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO artist_releases (artist_id, release_id, is_primary) VALUES (?,?,0)`,
			artistID, opts.AlbumID); err != nil {
			return fmt.Errorf("AddArtistsToAlbum: insert: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Sqlite) GetTopAlbumsPaginated(ctx context.Context, opts db.GetItemsOpts) (*db.PaginatedResponse[db.RankedItem[*models.Album]], error) {
	if opts.Limit == 0 {
		opts.Limit = defaultItemsPerPage
	}
	offset := (opts.Page - 1) * opts.Limit
	t1, t2 := db.TimeframeToTimeRange(opts.Timeframe)

	const finalSelect = `
		SELECT r.release_id, rwt.title, rwt.musicbrainz_id, rwt.image, rwt.various_artists, r.listen_count, r.time_listened, r.rank, r.total_count
		FROM RankedAlbums r
		JOIN releases_with_title rwt ON rwt.id = r.release_id
		ORDER BY r.rank, r.release_id`

	var rows *sql.Rows
	var err error
	var query string
	var args []any

	if opts.ArtistID != 0 {
		if isAllTime(opts.Timeframe) {
			// at all time the per-track listen counter answers directly, the
			// listens table is not scanned at all
			query = counterGroupedCTE("RankedAlbums",
				"tracks t JOIN artist_releases ar ON ar.release_id = t.release_id",
				"ar.artist_id = ? AND t.listen_count > 0", "t.release_id", "release_id") + finalSelect
			args = []any{opts.ArtistID, opts.Limit, offset}
		} else {
			query = trackListensCTE +
				periodAggCTE("AlbumCounts", "t.release_id", " JOIN artist_releases ar ON ar.release_id = t.release_id WHERE ar.artist_id = ?") +
				rankedPeriodCTE("AlbumCounts", "RankedAlbums", "release_id") +
				finalSelect
			args = []any{t1.Unix(), t2.Unix(), opts.ArtistID, opts.Limit, offset}
		}
	} else {
		if isAllTime(opts.Timeframe) {
			query = counterGroupedCTE("RankedAlbums",
				"tracks t", "t.listen_count > 0", "t.release_id", "release_id") + finalSelect
			args = []any{opts.Limit, offset}
		} else {
			query = trackListensCTE +
				periodAggCTE("AlbumCounts", "t.release_id", "") +
				rankedPeriodCTE("AlbumCounts", "RankedAlbums", "release_id") +
				finalSelect
			args = []any{t1.Unix(), t2.Unix(), opts.Limit, offset}
		}
	}

	rows, err = s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("GetTopAlbumsPaginated: %w", err)
	}
	// Closed explicitly below before the per-item lookups (an open result set
	// holds a connection); the defer covers the error paths. Rows.Close is
	// idempotent, the double close is harmless.
	defer rows.Close()

	// Pre-allocate slice
	albums := make([]db.RankedItem[*models.Album], 0, opts.Limit)
	var totalCount int64

	for rows.Next() {
		var a models.Album
		var mbzID, image sql.NullString
		var variousArtists int
		var item db.RankedItem[*models.Album]

		if err := rows.Scan(&a.ID, &a.Title, &mbzID, &image, &variousArtists, &a.ListenCount, &a.TimeListened, &item.Rank, &totalCount); err != nil {
			return nil, err
		}

		a.MbzID = parseNullableUUID(mbzID)
		a.Image = catalog.BuildImageList(parseNullableUUID(image))
		a.VariousArtists = variousArtists == 1

		item.Item = &a
		albums = append(albums, item)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Close before the per-item lookups. The loop above already exhausted the
	// rows (which releases the connection), but the lookups used to run inside
	// the loop — on the in-memory store with its single connection that
	// deadlocks. The explicit Close keeps the ordering invariant visible.
	rows.Close()

	// Fetch artists per release (still an N+1 query; batching via
	// JSON_GROUP_ARRAY in SQL would be the next step).
	for _, item := range albums {
		var err error
		item.Item.Artists, err = s.artistsForRelease(ctx, item.Item.ID)
		if err != nil {
			return nil, err
		}
	}

	return &db.PaginatedResponse[db.RankedItem[*models.Album]]{
		Items:        albums,
		TotalCount:   totalCount,
		ItemsPerPage: int32(opts.Limit),
		HasNextPage:  int64(offset+len(albums)) < totalCount,
		CurrentPage:  int32(opts.Page),
	}, nil
}

// AlbumsWithoutImages lists albums the image backfill still has to look at.
//
// Albums whose name is only the name of their single track are left out when they
// have no MusicBrainz ID: that name was not a release name at all, the import had
// none and Raigeki used the track title instead. There is no cover for such an
// album, and the providers can only return the artwork of some other release with
// that name — Deezer matches the album title exactly, so what it finds is a single
// that happens to be called like the track. Skipping them takes two thirds of the
// work away and stops it from inventing wrong covers; the albums that already got
// one keep it.
// AlbumsNamedAfterTheirTrack lists albums that were named after their only track,
// most listened to first: those are the ones worth looking at.
func (s *Sqlite) AlbumsNamedAfterTheirTrack(ctx context.Context, limit int32, requireMbz bool) ([]db.AlbumNamedAfterTrack, error) {
	if limit <= 0 {
		limit = math.MaxInt32 // "all of them"
	}
	mbzFilter := "r.musicbrainz_id IS NULL"
	if requireMbz {
		mbzFilter = "r.musicbrainz_id IS NOT NULL"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.title, r.musicbrainz_id,
		       COALESCE((SELECT ar.artist_id FROM artist_releases ar
		                  WHERE ar.release_id = r.id AND ar.is_primary = 1 LIMIT 1), 0),
		       COALESCE((SELECT awn.name FROM artist_releases ar
		                  JOIN artists_with_name awn ON awn.id = ar.artist_id
		                 WHERE ar.release_id = r.id AND ar.is_primary = 1 LIMIT 1), ''),
		       (SELECT COUNT(*) FROM listens l JOIN tracks t ON l.track_id = t.id
		         WHERE t.release_id = r.id),
		       COALESCE((SELECT twt.title FROM tracks t
		                  JOIN tracks_with_title twt ON twt.id = t.id
		                 WHERE t.release_id = r.id LIMIT 1), ''),
		       (SELECT t.musicbrainz_id FROM tracks t
		         WHERE t.release_id = r.id AND t.musicbrainz_id IS NOT NULL LIMIT 1)
		FROM releases_with_title r
		WHERE `+mbzFilter+`
		  AND (SELECT COUNT(*) FROM tracks t WHERE t.release_id = r.id) = 1
		  AND EXISTS (SELECT 1 FROM tracks t JOIN tracks_with_title twt ON twt.id = t.id
		               WHERE t.release_id = r.id AND twt.title = r.title)
		ORDER BY 6 DESC, r.id
		LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("AlbumsNamedAfterTheirTrack: %w", err)
	}
	defer rows.Close()
	var out []db.AlbumNamedAfterTrack
	for rows.Next() {
		var item db.AlbumNamedAfterTrack
		var mbzID, trackMbzID sql.NullString
		if err := rows.Scan(&item.ID, &item.Title, &mbzID, &item.ArtistID, &item.Artist, &item.Listens,
			&item.TrackTitle, &trackMbzID); err != nil {
			return nil, fmt.Errorf("AlbumsNamedAfterTheirTrack: scan: %w", err)
		}
		if parsed, err := uuid.Parse(mbzID.String); err == nil {
			item.MbzID = parsed
		}
		if parsed, err := uuid.Parse(trackMbzID.String); err == nil {
			item.TrackMbzID = &parsed
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Sqlite) AlbumsWithoutImages(ctx context.Context, from int32) ([]*models.Album, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, musicbrainz_id, release_group_mbid, image, image_source, various_artists, title
		FROM releases_with_title r
		WHERE image IS NULL AND id > ?
		  AND NOT (
			r.musicbrainz_id IS NULL
			AND (SELECT COUNT(*) FROM tracks t WHERE t.release_id = r.id) = 1
			AND EXISTS (
				SELECT 1 FROM tracks t
				JOIN tracks_with_title twt ON twt.id = t.id
				WHERE t.release_id = r.id AND twt.title = r.title)
		  )
		ORDER BY id ASC LIMIT 20`,
		from)
	if err != nil {
		return nil, fmt.Errorf("AlbumsWithoutImages: %w", err)
	}
	type albumRow struct {
		album          models.Album
		variousArtists int
	}
	var raw []albumRow
	for rows.Next() {
		var r albumRow
		var mbzID, rgMbzID, image, imageSrc sql.NullString
		if err := rows.Scan(&r.album.ID, &mbzID, &rgMbzID, &image, &imageSrc, &r.variousArtists, &r.album.Title); err != nil {
			rows.Close()
			return nil, err
		}
		r.album.MbzID = parseNullableUUID(mbzID)
		r.album.ReleaseGroupMbzID = parseNullableUUID(rgMbzID)
		r.album.Image = catalog.BuildImageList(parseNullableUUID(image))
		raw = append(raw, r)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var albums []*models.Album
	for _, r := range raw {
		a := r.album
		a.VariousArtists = r.variousArtists == 1
		a.Artists, err = s.artistsForRelease(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		albums = append(albums, &a)
	}
	return albums, rows.Err()
}

func (s *Sqlite) MergeAlbums(ctx context.Context, fromId, toId int32, replaceImage bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("MergeAlbums: BeginTx: %w", err)
	}
	defer tx.Rollback()

	// fetch artists from fromId before moving tracks (for re-association)
	fromArtists, err := s.artistsForRelease(ctx, fromId)
	if err != nil {
		return fmt.Errorf("MergeAlbums: fetch from artists: %w", err)
	}

	if replaceImage {
		var image, imageSrc sql.NullString
		tx.QueryRowContext(ctx, `SELECT image, image_source FROM releases WHERE id = ?`, fromId).
			Scan(&image, &imageSrc)
		if image.Valid {
			if _, err := tx.ExecContext(ctx,
				`UPDATE releases SET image = ?, image_source = ? WHERE id = ?`,
				image, imageSrc, toId); err != nil {
				return fmt.Errorf("MergeAlbums: update image: %w", err)
			}
		}
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE tracks SET release_id = ? WHERE release_id = ?`, toId, fromId); err != nil {
		return fmt.Errorf("MergeAlbums: move tracks: %w", err)
	}

	for _, artist := range fromArtists {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO artist_releases (artist_id, release_id, is_primary) VALUES (?,?,0)`,
			artist.ID, toId); err != nil {
			return fmt.Errorf("MergeAlbums: associate artist: %w", err)
		}
	}

	// The merged-in album has no track left after the move above.
	if err := cleanReleaseTracks(ctx, tx, fromId); err != nil {
		return fmt.Errorf("MergeAlbums: %w", err)
	}
	if err := cleanRelease(ctx, tx, fromId); err != nil {
		return fmt.Errorf("MergeAlbums: %w", err)
	}
	return tx.Commit()
}

// MoveTrackToAlbum moves one track to another album. The track keeps its artists
// and its listens; the target album gets the artists as links, and the source
// album is cleaned up the way a merge cleans up after itself. An album that loses
// its last track is deleted with its aliases and picture.
func (s *Sqlite) MoveTrackToAlbum(ctx context.Context, trackID, albumID int32) error {
	if trackID == 0 {
		return errors.New("MoveTrackToAlbum: track id not specified")
	}
	if albumID == 0 {
		return errors.New("MoveTrackToAlbum: album id not specified")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("MoveTrackToAlbum: BeginTx: %w", err)
	}
	defer tx.Rollback()

	var sourceID int32
	if err := tx.QueryRowContext(ctx,
		`SELECT release_id FROM tracks WHERE id = ?`, trackID).Scan(&sourceID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("MoveTrackToAlbum: %w", db.ErrNotFound)
		}
		return fmt.Errorf("MoveTrackToAlbum: read the source album: %w", err)
	}
	if sourceID == albumID {
		return nil
	}

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM releases WHERE id = ?`, albumID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("MoveTrackToAlbum: %w", db.ErrNotFound)
		}
		return fmt.Errorf("MoveTrackToAlbum: read the target album: %w", err)
	}

	artistIDs, err := artistIDsOfTrack(ctx, tx, trackID)
	if err != nil {
		return fmt.Errorf("MoveTrackToAlbum: %w", err)
	}
	var primaryArtistID int32
	if err := tx.QueryRowContext(ctx,
		`SELECT artist_id FROM artist_tracks WHERE track_id = ? AND is_primary = 1 LIMIT 1`, trackID).
		Scan(&primaryArtistID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("MoveTrackToAlbum: read the primary artist: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE tracks SET release_id = ? WHERE id = ?`, albumID, trackID); err != nil {
		return fmt.Errorf("MoveTrackToAlbum: move the track: %w", err)
	}
	for _, artistID := range artistIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO artist_releases (artist_id, release_id, is_primary) VALUES (?,?,0)`,
			artistID, albumID); err != nil {
			return fmt.Errorf("MoveTrackToAlbum: link the artist to the album: %w", err)
		}
	}
	// An album without any primary artist takes the primary artist of the track
	// instead of staying without a name order.
	if primaryArtistID != 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE artist_releases SET is_primary = 1
			WHERE artist_id = ? AND release_id = ?
			  AND NOT EXISTS (SELECT 1 FROM artist_releases WHERE release_id = ? AND is_primary = 1)`,
			primaryArtistID, albumID, albumID); err != nil {
			return fmt.Errorf("MoveTrackToAlbum: make the artist primary: %w", err)
		}
	}

	// The source album has lost its track and every artist link that no track of
	// it carries any more; the release itself goes when no track is left.
	if err := cleanReleaseTracks(ctx, tx, sourceID); err != nil {
		return fmt.Errorf("MoveTrackToAlbum: %w", err)
	}
	if err := cleanRelease(ctx, tx, sourceID); err != nil {
		return fmt.Errorf("MoveTrackToAlbum: %w", err)
	}
	return tx.Commit()
}

func (s *Sqlite) CountAlbums(ctx context.Context, timeframe db.Timeframe) (int64, error) {
	if isAllTime(timeframe) {
		var count int64
		err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(DISTINCT release_id) FROM tracks WHERE listen_count > 0`).Scan(&count)
		return count, err
	}
	t1, t2 := db.TimeframeToTimeRange(timeframe)
	var count int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT t.release_id)
		FROM listens l JOIN tracks t ON l.track_id = t.id
		WHERE l.listened_at BETWEEN ? AND ?`,
		t1.Unix(), t2.Unix()).Scan(&count)
	return count, err
}

func (s *Sqlite) CountNewAlbums(ctx context.Context, timeframe db.Timeframe) (int64, error) {
	if isAllTime(timeframe) {
		// New in all time is ever listened, so this is CountAlbums: see
		// CountNewTracks.
		return s.CountAlbums(ctx, timeframe)
	}
	t1, t2 := db.TimeframeToTimeRange(timeframe)
	// Same shape as CountNewTracks: candidates from the period range scan, then
	// one "no earlier listen" probe per release instead of a group-by over all
	// listens.
	var count int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM (
			SELECT DISTINCT t.release_id
			FROM listens l JOIN tracks t ON t.id = l.track_id
			WHERE l.listened_at BETWEEN ? AND ?
		) p
		WHERE NOT EXISTS (SELECT 1 FROM listens l2 JOIN tracks t2 ON t2.id = l2.track_id
		                  WHERE t2.release_id = p.release_id AND l2.listened_at < ?)`,
		t1.Unix(), t2.Unix(), t1.Unix()).Scan(&count)
	return count, err
}

// AlbumsWithoutReleaseGroupID returns the releases that have a MusicBrainz
// release ID but no release group yet, so the group can be looked up once
// instead of on every image request.
func (s *Sqlite) AlbumsWithoutReleaseGroupID(ctx context.Context, from int32) ([]db.AlbumMbzIDs, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, musicbrainz_id FROM releases
		WHERE musicbrainz_id IS NOT NULL AND release_group_mbid IS NULL AND id > ?
		ORDER BY id ASC LIMIT 100`,
		from)
	if err != nil {
		return nil, fmt.Errorf("AlbumsWithoutReleaseGroupID: %w", err)
	}
	defer rows.Close()

	var out []db.AlbumMbzIDs
	for rows.Next() {
		var id int32
		var releaseMbzID string
		if err := rows.Scan(&id, &releaseMbzID); err != nil {
			return nil, err
		}
		parsed, err := uuid.Parse(releaseMbzID)
		if err != nil {
			continue
		}
		out = append(out, db.AlbumMbzIDs{ID: id, ReleaseMbzID: parsed})
	}
	return out, rows.Err()
}

// AlbumsWithAtMostListens counts the listens of each album from the listens table
// and keeps the ones under the threshold. The artist is the one the album is
// credited to; the music server comparison needs it, since album titles are rarely
// unique.
func (s *Sqlite) AlbumsWithAtMostListens(ctx context.Context, max int64) ([]db.CleanupCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, artist, listens, compilation FROM (
			SELECT r.id AS id,
			       rwt.title AS name,
			       r.various_artists AS compilation,
			       COALESCE((SELECT awn.name
			                 FROM artist_releases ar
			                 JOIN artists_with_name awn ON awn.id = ar.artist_id
			                 WHERE ar.release_id = r.id
			                 ORDER BY ar.is_primary DESC, awn.name
			                 LIMIT 1), '') AS artist,
			       (SELECT COUNT(*)
			        FROM listens l
			        JOIN tracks t ON t.id = l.track_id
			        WHERE t.release_id = r.id) AS listens
			FROM releases r
			JOIN releases_with_title rwt ON rwt.id = r.id
		) WHERE listens <= ?
		ORDER BY listens, name`, max)
	if err != nil {
		return nil, fmt.Errorf("AlbumsWithAtMostListens: %w", err)
	}
	defer rows.Close()
	var out []db.CleanupCandidate
	for rows.Next() {
		var a db.CleanupCandidate
		var compilation int
		if err := rows.Scan(&a.ID, &a.Name, &a.Artist, &a.Listens, &compilation); err != nil {
			return nil, fmt.Errorf("AlbumsWithAtMostListens: %w", err)
		}
		a.Compilation = compilation == 1
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("AlbumsWithAtMostListens: %w", err)
	}
	return out, nil
}
