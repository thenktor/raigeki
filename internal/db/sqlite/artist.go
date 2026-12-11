package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
)

func (s *Sqlite) GetArtist(ctx context.Context, opts db.GetArtistOpts) (*models.Artist, error) {
	if opts.MusicBrainzID != uuid.Nil {
		var id int32
		err := s.db.QueryRowContext(ctx,
			`SELECT id FROM artists WHERE musicbrainz_id = ? LIMIT 1`, opts.MusicBrainzID.String()).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("GetArtist: by MbzID: %w", db.ErrNotFound)
		}
		if err != nil {
			return nil, fmt.Errorf("GetArtist: by MbzID: %w", err)
		}
		opts.ID = id
	} else if opts.Name != "" {
		var id int32
		err := s.db.QueryRowContext(ctx,
			`SELECT artist_id FROM artist_aliases WHERE alias = ? LIMIT 1`, opts.Name).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("GetArtist: by name: %w", db.ErrNotFound)
		}
		if err != nil {
			return nil, fmt.Errorf("GetArtist: by name: %w", err)
		}
		opts.ID = id
	}

	var mbzID, image, imageSrc sql.NullString
	var name, aliasesConcat sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT a.id, a.musicbrainz_id, a.image, a.image_source, awn.name,
		       group_concat(aa.alias, '||') AS aliases
		FROM artists_with_name awn
		JOIN artists a ON a.id = awn.id
		LEFT JOIN artist_aliases aa ON aa.artist_id = a.id
		WHERE a.id = ?
		GROUP BY a.id`,
		opts.ID,
	).Scan(&opts.ID, &mbzID, &image, &imageSrc, &name, &aliasesConcat)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("GetArtist: %w", db.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("GetArtist: %w", err)
	}

	var aliases []string
	if aliasesConcat.Valid && aliasesConcat.String != "" {
		aliases = strings.Split(aliasesConcat.String, "||")
		utils.Unique(&aliases)
	}

	// listen_count and time_listened come from the per-track counters: one scan
	// over the artist's track links instead of one over the whole listens table.
	var listenCount, timeListened int64
	s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(t.listen_count), 0), COALESCE(SUM(t.listen_count * t.duration), 0)
		FROM artist_tracks at2 JOIN tracks t ON t.id = at2.track_id
		WHERE at2.artist_id = ?`,
		opts.ID).Scan(&listenCount, &timeListened)

	var firstListenUnix int64
	err = s.db.QueryRowContext(ctx, `
		SELECT l.listened_at FROM listens l
		JOIN artist_tracks at2 ON l.track_id = at2.track_id
		WHERE at2.artist_id = ? ORDER BY l.listened_at ASC LIMIT 1`,
		opts.ID).Scan(&firstListenUnix)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("GetArtist: first listen: %w", err)
	}

	// Same rank as counting the listens, but from the counters: a never-played
	// artist has no row in either variant, so the HAVING keeps rank 0.
	var rank int64
	s.db.QueryRowContext(ctx, `
		SELECT rank FROM (
			SELECT at2.artist_id,
			       RANK() OVER (ORDER BY SUM(t.listen_count) DESC) AS rank
			FROM artist_tracks at2 JOIN tracks t ON t.id = at2.track_id
			GROUP BY at2.artist_id
			HAVING SUM(t.listen_count) > 0
		) WHERE artist_id = ?`,
		opts.ID).Scan(&rank)

	return &models.Artist{
		ID:           opts.ID,
		MbzID:        parseNullableUUID(mbzID),
		Name:         name.String,
		Aliases:      aliases,
		Image:        catalog.BuildImageList(parseNullableUUID(image)),
		ListenCount:  listenCount,
		TimeListened: timeListened,
		FirstListen:  firstListenUnix,
		AllTimeRank:  rank,
	}, nil
}

func (s *Sqlite) SaveArtist(ctx context.Context, opts db.SaveArtistOpts) (*models.Artist, error) {
	opts.Name = strings.TrimSpace(opts.Name)
	if opts.Name == "" {
		return nil, errors.New("SaveArtist: name must not be blank")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("SaveArtist: BeginTx: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`INSERT INTO artists (musicbrainz_id, image, image_source) VALUES (?,?,?)`,
		nullableUUID(&opts.MusicBrainzID), nullableUUID(&opts.Image),
		sql.NullString{String: opts.ImageSrc, Valid: opts.ImageSrc != ""},
	)
	if err != nil {
		return nil, fmt.Errorf("SaveArtist: insert: %w", err)
	}
	id64, _ := res.LastInsertId()
	id := int32(id64)

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO artist_aliases (artist_id, alias, source, is_primary) VALUES (?,?,?,1)`,
		id, opts.Name, "Canonical"); err != nil {
		return nil, fmt.Errorf("SaveArtist: canonical alias: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("SaveArtist: commit: %w", err)
	}

	artist := &models.Artist{
		ID:      id,
		Name:    opts.Name,
		Aliases: []string{opts.Name},
	}
	if opts.MusicBrainzID != uuid.Nil {
		u := opts.MusicBrainzID
		artist.MbzID = &u
	}

	if len(opts.Aliases) > 0 {
		if err := s.SaveArtistAliases(ctx, id, opts.Aliases, "MusicBrainz"); err != nil {
			return nil, fmt.Errorf("SaveArtist: SaveArtistAliases: %w", err)
		}
		artist.Aliases = opts.Aliases
	}
	return artist, nil
}

func (s *Sqlite) SaveArtistAliases(ctx context.Context, id int32, aliases []string, source string) error {
	if id == 0 {
		return errors.New("SaveArtistAliases: artist id not specified")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("SaveArtistAliases: BeginTx: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `SELECT alias FROM artist_aliases WHERE artist_id = ?`, id)
	if err != nil {
		return fmt.Errorf("SaveArtistAliases: fetch existing: %w", err)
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
			return errors.New("SaveArtistAliases: aliases cannot be blank")
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO artist_aliases (artist_id, alias, source, is_primary) VALUES (?,?,?,0)`,
			id, alias, source); err != nil {
			return fmt.Errorf("SaveArtistAliases: insert: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Sqlite) UpdateArtist(ctx context.Context, opts db.UpdateArtistOpts) error {
	if opts.ID == 0 {
		return errors.New("UpdateArtist: artist id not specified")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("UpdateArtist: BeginTx: %w", err)
	}
	defer tx.Rollback()

	if opts.MusicBrainzID != uuid.Nil {
		if _, err := tx.ExecContext(ctx,
			`UPDATE artists SET musicbrainz_id = ? WHERE id = ?`,
			opts.MusicBrainzID.String(), opts.ID); err != nil {
			return fmt.Errorf("UpdateArtist: mbzid: %w", err)
		}
	}
	if opts.ClearImage && opts.Image == uuid.Nil {
		if _, err := tx.ExecContext(ctx,
			`UPDATE artists SET image = NULL, image_source = NULL WHERE id = ?`,
			opts.ID); err != nil {
			return fmt.Errorf("UpdateArtist: clear image: %w", err)
		}
	}
	if opts.Image != uuid.Nil {
		if opts.ImageSrc == "" {
			return errors.New("UpdateArtist: image source must be provided when updating an image")
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE artists SET image = ?, image_source = ? WHERE id = ?`,
			opts.Image.String(), opts.ImageSrc, opts.ID); err != nil {
			return fmt.Errorf("UpdateArtist: image: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Sqlite) DeleteArtist(ctx context.Context, id int32) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("DeleteArtist: BeginTx: %w", err)
	}
	defer tx.Rollback()

	// The tracks and releases this artist was part of, collected before the
	// cascades remove the links.
	trackIDs, err := artistTrackIDs(ctx, tx, id)
	if err != nil {
		return err
	}
	releaseIDs, err := artistReleaseIDs(ctx, tx, id)
	if err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM artists WHERE id = ?`, id); err != nil {
		return fmt.Errorf("DeleteArtist: delete: %w", err)
	}

	// An album where the artist was the last one is gone already; clean up the
	// ones that stayed, and the tracks that lost their only artist.
	for _, releaseID := range releaseIDs {
		if err := cleanReleaseTracks(ctx, tx, releaseID); err != nil {
			return fmt.Errorf("DeleteArtist: %w", err)
		}
		if err := cleanRelease(ctx, tx, releaseID); err != nil {
			return fmt.Errorf("DeleteArtist: %w", err)
		}
	}
	for _, trackID := range trackIDs {
		if err := cleanTrack(ctx, tx, trackID); err != nil {
			return fmt.Errorf("DeleteArtist: %w", err)
		}
	}
	return tx.Commit()
}

// artistTrackIDs lists the tracks of an artist, artistReleaseIDs the albums it is
// linked to.
func artistTrackIDs(ctx context.Context, tx *sql.Tx, artistID int32) ([]int32, error) {
	return idsOf(ctx, tx, `SELECT track_id FROM artist_tracks WHERE artist_id = ?`, artistID, "artistTrackIDs")
}

func artistReleaseIDs(ctx context.Context, tx *sql.Tx, artistID int32) ([]int32, error) {
	return idsOf(ctx, tx, `SELECT release_id FROM artist_releases WHERE artist_id = ?`, artistID, "artistReleaseIDs")
}

// idsOf runs a one-column id query and collects the result.
func idsOf(ctx context.Context, tx *sql.Tx, stmt string, arg int32, name string) ([]int32, error) {
	rows, err := tx.QueryContext(ctx, stmt, arg)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	defer rows.Close()
	var ids []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("%s: scan: %w", name, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return ids, nil
}

func (s *Sqlite) DeleteArtistAlias(ctx context.Context, id int32, alias string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM artist_aliases WHERE artist_id = ? AND alias = ? AND is_primary = 0`,
		id, alias)
	return err
}

func (s *Sqlite) GetAllArtistAliases(ctx context.Context, id int32) ([]models.Alias, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT alias, source, is_primary FROM artist_aliases WHERE artist_id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("GetAllArtistAliases: %w", err)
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

func (s *Sqlite) SetPrimaryArtistAlias(ctx context.Context, id int32, alias string) error {
	if id == 0 {
		return errors.New("SetPrimaryArtistAlias: artist id not specified")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("SetPrimaryArtistAlias: BeginTx: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx,
		`SELECT alias, is_primary FROM artist_aliases WHERE artist_id = ?`, id)
	if err != nil {
		return fmt.Errorf("SetPrimaryArtistAlias: fetch: %w", err)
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
		return errors.New("SetPrimaryArtistAlias: alias does not exist")
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE artist_aliases SET is_primary = 1 WHERE artist_id = ? AND alias = ?`, id, alias); err != nil {
		return fmt.Errorf("SetPrimaryArtistAlias: set new: %w", err)
	}
	if primary != "" {
		if _, err := tx.ExecContext(ctx,
			`UPDATE artist_aliases SET is_primary = 0 WHERE artist_id = ? AND alias = ?`, id, primary); err != nil {
			return fmt.Errorf("SetPrimaryArtistAlias: clear old: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Sqlite) GetArtistsForAlbum(ctx context.Context, id int32) ([]*models.Artist, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, awn.name, a.musicbrainz_id, a.image, ar.is_primary
		FROM artist_releases ar
		JOIN artists_with_name awn ON awn.id = ar.artist_id
		JOIN artists a ON a.id = ar.artist_id
		WHERE ar.release_id = ?
		ORDER BY ar.is_primary DESC, awn.name`,
		id)
	if err != nil {
		return nil, fmt.Errorf("GetArtistsForAlbum: %w", err)
	}
	defer rows.Close()
	var artists []*models.Artist
	for rows.Next() {
		var a models.Artist
		var mbzID, image sql.NullString
		var isPrimary int
		if err := rows.Scan(&a.ID, &a.Name, &mbzID, &image, &isPrimary); err != nil {
			return nil, err
		}
		a.MbzID = parseNullableUUID(mbzID)
		a.Image = catalog.BuildImageList(parseNullableUUID(image))
		a.IsPrimary = isPrimary == 1
		artists = append(artists, &a)
	}
	return artists, rows.Err()
}

// GetArtistsForAlbumTracks lists the artists credited by the tracks of an
// album, without the album links. A move that takes the tracks along has to know
// them before it removes their links.
func (s *Sqlite) GetArtistsForAlbumTracks(ctx context.Context, id int32) ([]*models.Artist, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT a.id, awn.name, a.musicbrainz_id, a.image
		FROM artist_tracks at2
		JOIN tracks t ON t.id = at2.track_id
		JOIN artists_with_name awn ON awn.id = at2.artist_id
		JOIN artists a ON a.id = at2.artist_id
		WHERE t.release_id = ?
		ORDER BY awn.name`,
		id)
	if err != nil {
		return nil, fmt.Errorf("GetArtistsForAlbumTracks: %w", err)
	}
	defer rows.Close()
	var artists []*models.Artist
	for rows.Next() {
		var a models.Artist
		var mbzID, image sql.NullString
		if err := rows.Scan(&a.ID, &a.Name, &mbzID, &image); err != nil {
			return nil, err
		}
		a.MbzID = parseNullableUUID(mbzID)
		a.Image = catalog.BuildImageList(parseNullableUUID(image))
		artists = append(artists, &a)
	}
	return artists, rows.Err()
}

func (s *Sqlite) GetArtistsForTrack(ctx context.Context, id int32) ([]*models.Artist, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, awn.name, a.musicbrainz_id, a.image, at2.is_primary
		FROM artist_tracks at2
		JOIN artists_with_name awn ON awn.id = at2.artist_id
		JOIN artists a ON a.id = at2.artist_id
		WHERE at2.track_id = ?
		ORDER BY at2.is_primary DESC, awn.name`,
		id)
	if err != nil {
		return nil, fmt.Errorf("GetArtistsForTrack: %w", err)
	}
	defer rows.Close()
	var artists []*models.Artist
	for rows.Next() {
		var a models.Artist
		var mbzID, image sql.NullString
		var isPrimary int
		if err := rows.Scan(&a.ID, &a.Name, &mbzID, &image, &isPrimary); err != nil {
			return nil, err
		}
		a.MbzID = parseNullableUUID(mbzID)
		a.Image = catalog.BuildImageList(parseNullableUUID(image))
		a.IsPrimary = isPrimary == 1
		artists = append(artists, &a)
	}
	return artists, rows.Err()
}
func (s *Sqlite) GetTopArtistsPaginated(ctx context.Context, opts db.GetItemsOpts) (*db.PaginatedResponse[db.RankedItem[*models.Artist]], error) {
	if opts.Limit == 0 {
		opts.Limit = defaultItemsPerPage
	}
	offset := (opts.Page - 1) * opts.Limit
	t1, t2 := db.TimeframeToTimeRange(opts.Timeframe)

	// The final SELECT is the same for both paths: ranked rows joined to name
	// and image.
	const finalSelect = `
		SELECT r.artist_id, awn.name, a.musicbrainz_id, a.image, r.listen_count, r.time_listened, r.rank, r.total_count
		FROM RankedArtists r
		JOIN artists a ON a.id = r.artist_id
		JOIN artists_with_name awn ON awn.id = r.artist_id
		ORDER BY r.rank, r.artist_id`

	var query string
	var args []any
	if isAllTime(opts.Timeframe) {
		// at all time the per-track listen counter answers directly, the
		// listens table is not scanned at all
		query = counterGroupedCTE("RankedArtists",
			"artist_tracks at2 JOIN tracks t ON t.id = at2.track_id",
			"t.listen_count > 0", "at2.artist_id", "artist_id") + finalSelect
		args = []any{opts.Limit, offset}
	} else {
		query = trackListensCTE +
			periodAggCTE("ArtistCounts", "at2.artist_id", " JOIN artist_tracks at2 ON at2.track_id = t.id") +
			rankedPeriodCTE("ArtistCounts", "RankedArtists", "artist_id") +
			finalSelect
		args = []any{t1.Unix(), t2.Unix(), opts.Limit, offset}
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("GetTopArtistsPaginated: %w", err)
	}
	defer rows.Close()

	// Pre-allocate slice to prevent dynamic resizing overhead
	artists := make([]db.RankedItem[*models.Artist], 0, opts.Limit)
	var totalCount int64

	for rows.Next() {
		var a models.Artist
		var mbzID, image sql.NullString
		var item db.RankedItem[*models.Artist]

		// Scan totalCount alongside the row data
		if err := rows.Scan(&a.ID, &a.Name, &mbzID, &image, &a.ListenCount, &a.TimeListened, &item.Rank, &totalCount); err != nil {
			return nil, err
		}

		a.MbzID = parseNullableUUID(mbzID)
		a.Image = catalog.BuildImageList(parseNullableUUID(image))
		item.Item = &a
		artists = append(artists, item)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &db.PaginatedResponse[db.RankedItem[*models.Artist]]{
		Items:        artists,
		TotalCount:   totalCount, // Extracted from the window function
		ItemsPerPage: int32(opts.Limit),
		HasNextPage:  int64(offset+len(artists)) < totalCount,
		CurrentPage:  int32(opts.Page),
	}, nil
}

// ArtistsWithAtMostListens counts the listens per artist in one pass and keeps the
// ones under the threshold. The left joins are what makes an artist without any
// track or listen show up with 0 instead of disappearing.
func (s *Sqlite) ArtistsWithAtMostListens(ctx context.Context, max int64) ([]db.CleanupCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, awn.name, COUNT(l.track_id) AS listens
		FROM artists a
		JOIN artists_with_name awn ON awn.id = a.id
		LEFT JOIN artist_tracks at2 ON at2.artist_id = a.id
		LEFT JOIN listens l ON l.track_id = at2.track_id
		GROUP BY a.id
		HAVING listens <= ?
		ORDER BY listens, awn.name`, max)
	if err != nil {
		return nil, fmt.Errorf("ArtistsWithAtMostListens: %w", err)
	}
	defer rows.Close()
	var out []db.CleanupCandidate
	for rows.Next() {
		var a db.CleanupCandidate
		if err := rows.Scan(&a.ID, &a.Name, &a.Listens); err != nil {
			return nil, fmt.Errorf("ArtistsWithAtMostListens: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ArtistsWithAtMostListens: %w", err)
	}
	return out, nil
}

func (s *Sqlite) ArtistsWithoutImages(ctx context.Context, from int32) ([]*models.Artist, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, musicbrainz_id, image, image_source, name
		FROM artists_with_name
		WHERE image IS NULL AND id > ?
		ORDER BY id ASC LIMIT 20`,
		from)
	if err != nil {
		return nil, fmt.Errorf("ArtistsWithoutImages: %w", err)
	}
	defer rows.Close()
	var artists []*models.Artist
	for rows.Next() {
		var a models.Artist
		var mbzID, image, imageSrc sql.NullString
		if err := rows.Scan(&a.ID, &mbzID, &image, &imageSrc, &a.Name); err != nil {
			return nil, err
		}
		a.MbzID = parseNullableUUID(mbzID)
		a.Image = catalog.BuildImageList(parseNullableUUID(image))
		artists = append(artists, &a)
	}
	return artists, rows.Err()
}

func (s *Sqlite) SetPrimaryAlbumArtist(ctx context.Context, id int32, artistId int32, value bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("SetPrimaryAlbumArtist: BeginTx: %w", err)
	}
	defer tx.Rollback()

	var primary int32
	tx.QueryRowContext(ctx,
		`SELECT artist_id FROM artist_releases WHERE release_id = ? AND is_primary = 1 LIMIT 1`, id).
		Scan(&primary)

	isPrimaryInt := 0
	if value {
		isPrimaryInt = 1
	}
	if value && primary == artistId {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE artist_releases SET is_primary = ? WHERE artist_id = ? AND release_id = ?`,
		isPrimaryInt, artistId, id); err != nil {
		return fmt.Errorf("SetPrimaryAlbumArtist: update: %w", err)
	}
	if value && primary != 0 && primary != artistId {
		if _, err := tx.ExecContext(ctx,
			`UPDATE artist_releases SET is_primary = 0 WHERE artist_id = ? AND release_id = ?`,
			primary, id); err != nil {
			return fmt.Errorf("SetPrimaryAlbumArtist: clear old: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Sqlite) SetPrimaryTrackArtist(ctx context.Context, id int32, artistId int32, value bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("SetPrimaryTrackArtist: BeginTx: %w", err)
	}
	defer tx.Rollback()

	var primary int32
	tx.QueryRowContext(ctx,
		`SELECT artist_id FROM artist_tracks WHERE track_id = ? AND is_primary = 1 LIMIT 1`, id).
		Scan(&primary)

	isPrimaryInt := 0
	if value {
		isPrimaryInt = 1
	}
	if value && primary == artistId {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE artist_tracks SET is_primary = ? WHERE artist_id = ? AND track_id = ?`,
		isPrimaryInt, artistId, id); err != nil {
		return fmt.Errorf("SetPrimaryTrackArtist: update: %w", err)
	}
	if value && primary != 0 && primary != artistId {
		if _, err := tx.ExecContext(ctx,
			`UPDATE artist_tracks SET is_primary = 0 WHERE artist_id = ? AND track_id = ?`,
			primary, id); err != nil {
			return fmt.Errorf("SetPrimaryTrackArtist: clear old: %w", err)
		}
	}
	return tx.Commit()
}

// MoveAlbumToArtist makes artistId the only artist of the album and the primary
// one. With withTracks every track of the album gets the same credit: the target
// becomes its only artist and its primary one. Without it the tracks keep their
// own credits, which is what -not-tracks asks for.
func (s *Sqlite) MoveAlbumToArtist(ctx context.Context, id int32, artistId int32, withTracks bool) error {
	if id == 0 {
		return errors.New("MoveAlbumToArtist: album id not specified")
	}
	if artistId == 0 {
		return errors.New("MoveAlbumToArtist: artist id not specified")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("MoveAlbumToArtist: BeginTx: %w", err)
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM releases WHERE id = ?`, id).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("MoveAlbumToArtist: %w", db.ErrNotFound)
		}
		return fmt.Errorf("MoveAlbumToArtist: read the album: %w", err)
	}

	// Collect every artist that loses a link before the links go, so the
	// cleanup can decide about them once they are gone. The album links always
	// go; the track links go when the tracks move with the album.
	artistIDs := map[int32]struct{}{}
	rows, err := tx.QueryContext(ctx,
		`SELECT artist_id FROM artist_releases WHERE release_id = ?`, id)
	if err != nil {
		return fmt.Errorf("MoveAlbumToArtist: read the artists: %w", err)
	}
	for rows.Next() {
		var artistID int32
		if err := rows.Scan(&artistID); err != nil {
			rows.Close()
			return fmt.Errorf("MoveAlbumToArtist: scan artist: %w", err)
		}
		artistIDs[artistID] = struct{}{}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("MoveAlbumToArtist: read the artists: %w", err)
	}
	if withTracks {
		rows, err = tx.QueryContext(ctx, `
			SELECT DISTINCT at2.artist_id
			FROM artist_tracks at2
			JOIN tracks t ON t.id = at2.track_id
			WHERE t.release_id = ?`, id)
		if err != nil {
			return fmt.Errorf("MoveAlbumToArtist: read the track artists: %w", err)
		}
		for rows.Next() {
			var artistID int32
			if err := rows.Scan(&artistID); err != nil {
				rows.Close()
				return fmt.Errorf("MoveAlbumToArtist: scan track artist: %w", err)
			}
			artistIDs[artistID] = struct{}{}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("MoveAlbumToArtist: read the track artists: %w", err)
		}
	}

	// Write the new link first: the delete trigger removes a release whose last
	// artist link goes, even when the statement that adds the new link would
	// follow directly.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO artist_releases (artist_id, release_id, is_primary) VALUES (?,?,1)
		ON CONFLICT (artist_id, release_id) DO UPDATE SET is_primary = 1`,
		artistId, id); err != nil {
		return fmt.Errorf("MoveAlbumToArtist: link the artist: %w", err)
	}
	if withTracks {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO artist_tracks (artist_id, track_id, is_primary)
			SELECT ?, id, 1 FROM tracks WHERE release_id = ?`,
			artistId, id); err != nil {
			return fmt.Errorf("MoveAlbumToArtist: link the artist to the tracks: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE artist_tracks SET is_primary = 1
			WHERE artist_id = ?
			  AND track_id IN (SELECT id FROM tracks WHERE release_id = ?)`,
			artistId, id); err != nil {
			return fmt.Errorf("MoveAlbumToArtist: make the artist primary on the tracks: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM artist_releases WHERE release_id = ? AND artist_id != ?`,
		id, artistId); err != nil {
		return fmt.Errorf("MoveAlbumToArtist: remove the other album artists: %w", err)
	}
	if withTracks {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM artist_tracks
			WHERE artist_id != ?
			  AND track_id IN (SELECT id FROM tracks WHERE release_id = ?)`,
			artistId, id); err != nil {
			return fmt.Errorf("MoveAlbumToArtist: remove the other track artists: %w", err)
		}
	}
	for artistID := range artistIDs {
		if artistID == artistId {
			continue
		}
		if err := cleanArtist(ctx, tx, artistID); err != nil {
			return fmt.Errorf("MoveAlbumToArtist: %w", err)
		}
	}
	return tx.Commit()
}

// MoveTrackToArtist makes artistId the only artist of the track and the primary
// one. The track keeps the album in step: the artist is linked to the album as
// well, and an album that the move left without a primary artist gets this one
// as its primary.
func (s *Sqlite) MoveTrackToArtist(ctx context.Context, id int32, artistId int32) error {
	if id == 0 {
		return errors.New("MoveTrackToArtist: track id not specified")
	}
	if artistId == 0 {
		return errors.New("MoveTrackToArtist: artist id not specified")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("MoveTrackToArtist: BeginTx: %w", err)
	}
	defer tx.Rollback()

	var releaseID int32
	if err := tx.QueryRowContext(ctx,
		`SELECT release_id FROM tracks WHERE id = ?`, id).Scan(&releaseID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("MoveTrackToArtist: %w", db.ErrNotFound)
		}
		return fmt.Errorf("MoveTrackToArtist: read the release: %w", err)
	}

	rows, err := tx.QueryContext(ctx,
		`SELECT artist_id FROM artist_tracks WHERE track_id = ?`, id)
	if err != nil {
		return fmt.Errorf("MoveTrackToArtist: read the artists: %w", err)
	}
	var artistIDs []int32
	for rows.Next() {
		var artistID int32
		if err := rows.Scan(&artistID); err != nil {
			rows.Close()
			return fmt.Errorf("MoveTrackToArtist: scan artist: %w", err)
		}
		artistIDs = append(artistIDs, artistID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("MoveTrackToArtist: read the artists: %w", err)
	}

	// The track link only changes its flag, the album link is added without
	// taking the primary place from an artist that already has it.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO artist_tracks (artist_id, track_id, is_primary) VALUES (?,?,1)
		ON CONFLICT (artist_id, track_id) DO UPDATE SET is_primary = 1`,
		artistId, id); err != nil {
		return fmt.Errorf("MoveTrackToArtist: link the artist to the track: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO artist_releases (artist_id, release_id, is_primary) VALUES (?,?,0)
		ON CONFLICT (artist_id, release_id) DO NOTHING`,
		artistId, releaseID); err != nil {
		return fmt.Errorf("MoveTrackToArtist: link the artist to the album: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM artist_tracks WHERE track_id = ? AND artist_id != ?`,
		id, artistId); err != nil {
		return fmt.Errorf("MoveTrackToArtist: remove the other artists: %w", err)
	}
	for _, artistID := range artistIDs {
		if artistID == artistId {
			continue
		}
		if err := cleanArtist(ctx, tx, artistID); err != nil {
			return fmt.Errorf("MoveTrackToArtist: %w", err)
		}
	}
	// The old album links of the artists that lost their last track go with the
	// cleanup, and the album takes the new artist as its primary when the move
	// took the old one away.
	if err := cleanRelease(ctx, tx, releaseID); err != nil {
		return fmt.Errorf("MoveTrackToArtist: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE artist_releases SET is_primary = 1
		WHERE artist_id = ? AND release_id = ?
		  AND NOT EXISTS (SELECT 1 FROM artist_releases WHERE release_id = ? AND is_primary = 1)`,
		artistId, releaseID, releaseID); err != nil {
		return fmt.Errorf("MoveTrackToArtist: make the artist primary on the album: %w", err)
	}
	return tx.Commit()
}

func (s *Sqlite) CountArtists(ctx context.Context, timeframe db.Timeframe) (int64, error) {
	if isAllTime(timeframe) {
		var count int64
		err := s.db.QueryRowContext(ctx, `
			SELECT COUNT(DISTINCT at2.artist_id)
			FROM artist_tracks at2 JOIN tracks t ON t.id = at2.track_id
			WHERE t.listen_count > 0`).Scan(&count)
		return count, err
	}
	t1, t2 := db.TimeframeToTimeRange(timeframe)
	var count int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT at2.artist_id)
		FROM listens l JOIN artist_tracks at2 ON l.track_id = at2.track_id
		WHERE l.listened_at BETWEEN ? AND ?`,
		t1.Unix(), t2.Unix()).Scan(&count)
	return count, err
}

func (s *Sqlite) CountNewArtists(ctx context.Context, timeframe db.Timeframe) (int64, error) {
	if isAllTime(timeframe) {
		// New in all time is ever listened, so this is CountArtists: see
		// CountNewTracks.
		return s.CountArtists(ctx, timeframe)
	}
	t1, t2 := db.TimeframeToTimeRange(timeframe)
	// Same shape as CountNewTracks: candidates from the period range scan, then
	// one "no earlier listen" probe per artist instead of a group-by over all
	// listens.
	var count int64
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM (
			SELECT DISTINCT at2.artist_id
			FROM listens l JOIN artist_tracks at2 ON at2.track_id = l.track_id
			WHERE l.listened_at BETWEEN ? AND ?
		) p
		WHERE NOT EXISTS (SELECT 1 FROM listens l2 JOIN artist_tracks at3 ON at3.track_id = l2.track_id
		                  WHERE at3.artist_id = p.artist_id AND l2.listened_at < ?)`,
		t1.Unix(), t2.Unix(), t1.Unix()).Scan(&count)
	return count, err
}

func (s *Sqlite) MergeArtists(ctx context.Context, fromId, toId int32, replaceImage bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("MergeArtists: BeginTx: %w", err)
	}
	defer tx.Rollback()

	if replaceImage {
		var image, imageSrc sql.NullString
		tx.QueryRowContext(ctx, `SELECT image, image_source FROM artists WHERE id = ?`, fromId).
			Scan(&image, &imageSrc)
		if image.Valid {
			if _, err := tx.ExecContext(ctx,
				`UPDATE artists SET image = ?, image_source = ? WHERE id = ?`,
				image, imageSrc, toId); err != nil {
				return fmt.Errorf("MergeArtists: update image: %w", err)
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM artist_tracks WHERE artist_id = ? AND track_id IN (
			SELECT track_id FROM artist_tracks WHERE artist_id = ?
		)`, fromId, toId); err != nil {
		return fmt.Errorf("MergeArtists: delete conflicting tracks: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM artist_releases WHERE artist_id = ? AND release_id IN (
			SELECT release_id FROM artist_releases WHERE artist_id = ?
		)`, fromId, toId); err != nil {
		return fmt.Errorf("MergeArtists: delete conflicting releases: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE artist_tracks SET artist_id = ? WHERE artist_id = ?`, toId, fromId); err != nil {
		return fmt.Errorf("MergeArtists: update tracks: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE artist_releases SET artist_id = ? WHERE artist_id = ?`, toId, fromId); err != nil {
		return fmt.Errorf("MergeArtists: update releases: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM artists WHERE id = ?`, fromId); err != nil {
		return fmt.Errorf("MergeArtists: delete from: %w", err)
	}
	// Nothing to clean up: the links of the merged-in artist were moved to the
	// target, or dropped where the target already had one, so no track lost its
	// last artist and no release its last link.
	return tx.Commit()
}
