package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path"

	"github.com/google/uuid"
	migrations_sqlite "github.com/thenktor/raigeki/db/migrations_sqlite"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
	_ "modernc.org/sqlite"

	"github.com/pressly/goose/v3"
)

const defaultItemsPerPage = 20

type Sqlite struct {
	db *sql.DB
}

func New() (*Sqlite, error) {
	if err := checkDBOwnership(cfg.DBDir()); err != nil {
		return nil, fmt.Errorf("sqlite.New: %w", err)
	}
	migrateLegacyDB()

	dsn := path.Join(cfg.DBDir(), databaseName) + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlite.New: open: %w", err)
	}

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite.New: ping: %w", err)
	}

	goose.SetBaseFS(migrations_sqlite.Files)
	goose.SetDialect("sqlite3")
	if err := goose.Up(db, "."); err != nil {
		db.Close()
		return nil, fmt.Errorf("sqlite.New: goose: %w", err)
	}

	return &Sqlite{db: db}, nil
}

// migrateLegacyDB renames the database of the old name, so an installation that
// is upgraded does not start with an empty library. Only the main file is
// renamed when the new one does not exist yet; the write-ahead log and shared
// memory file travel with it.
func migrateLegacyDB() {
	dir := cfg.DBDir()
	legacy := path.Join(dir, legacyDatabaseName)
	if _, err := os.Stat(legacy); err != nil {
		return
	}
	if _, err := os.Stat(path.Join(dir, databaseName)); err == nil {
		return
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if _, err := os.Stat(legacy + suffix); err != nil {
			continue
		}
		if err := os.Rename(legacy+suffix, path.Join(dir, databaseName+suffix)); err != nil {
			logger.Get().Warn().Err(err).Msg("sqlite: failed to rename legacy database, starting with an empty library")
			return
		}
	}
	logger.Get().Info().Msg("sqlite: renamed legacy koito.db to raigeki.db")
}

// NewInMemory opens an isolated in-memory SQLite database and runs migrations.
// Each call produces an independent database, making it safe for parallel tests.
// Not intended for production use.
func NewInMemory() (*Sqlite, error) {
	// Named in-memory URIs with cache=shared let multiple sql.DB connections
	// share the same logical database within a process. A unique name per call
	// prevents parallel test instances from seeing each other's data.
	// SetMaxOpenConns(1) ensures goose and all subsequent queries use the same
	// underlying connection (required for in-memory databases to persist).
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(ON)", uuid.New().String())
	sqldb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlite.NewInMemory: open: %w", err)
	}
	sqldb.SetMaxOpenConns(1)

	if err := sqldb.Ping(); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("sqlite.NewInMemory: ping: %w", err)
	}

	goose.SetBaseFS(migrations_sqlite.Files)
	goose.SetDialect("sqlite3")
	if err := goose.Up(sqldb, "."); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("sqlite.NewInMemory: goose: %w", err)
	}

	return &Sqlite{db: sqldb}, nil
}

// Not part of the DB interface this package implements. Only used for testing.
func (s *Sqlite) Exec(query string, args ...any) error {
	_, err := s.db.Exec(query, args...)
	return err
}

// Not part of the DB interface this package implements. Only used for testing.
func (s *Sqlite) RowExists(query string, args ...any) (bool, error) {
	var exists bool
	err := s.db.QueryRow(query, args...).Scan(&exists)
	return exists, err
}

func (s *Sqlite) Count(query string, args ...any) (count int, err error) {
	err = s.db.QueryRow(query, args...).Scan(&count)
	return
}

// Exposes db.QueryRow. Only used for testing. Not part of the DB interface this package implements.
func (s *Sqlite) QueryRow(query string, args ...any) *sql.Row {
	return s.db.QueryRow(query, args...)
}

func (s *Sqlite) Ping(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

func (s *Sqlite) Close(_ context.Context) {
	s.db.Close()
}

// artistsForTrack fetches artists for a track as []models.SimpleArtist,
// replacing the PG get_artists_for_track() function.
func (s *Sqlite) artistsForTrack(ctx context.Context, trackID int32) ([]models.SimpleArtist, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, awn.name, at2.is_primary
		FROM artist_tracks at2
		JOIN artists_with_name awn ON awn.id = at2.artist_id
		JOIN artists a ON a.id = at2.artist_id
		WHERE at2.track_id = ?
		ORDER BY at2.is_primary DESC, awn.name`,
		trackID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var artists []models.SimpleArtist
	for rows.Next() {
		var a models.SimpleArtist
		var isPrimary int
		if err := rows.Scan(&a.ID, &a.Name, &isPrimary); err != nil {
			return nil, err
		}
		artists = append(artists, a)
	}
	return artists, rows.Err()
}

// artistsForRelease fetches artists for a release as []models.SimpleArtist,
// replacing the PG get_artists_for_release() function.
func (s *Sqlite) artistsForRelease(ctx context.Context, releaseID int32) ([]models.SimpleArtist, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, awn.name, ar.is_primary
		FROM artist_releases ar
		JOIN artists_with_name awn ON awn.id = ar.artist_id
		JOIN artists a ON a.id = ar.artist_id
		WHERE ar.release_id = ?
		ORDER BY ar.is_primary DESC, awn.name`,
		releaseID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var artists []models.SimpleArtist
	for rows.Next() {
		var a models.SimpleArtist
		var isPrimary int
		if err := rows.Scan(&a.ID, &a.Name, &isPrimary); err != nil {
			return nil, err
		}
		artists = append(artists, a)
	}
	return artists, rows.Err()
}

// artistsWithAliasesForTrack fetches fully-detailed artists (with aliases) for a track.
// Used for export.
func (s *Sqlite) artistsWithAliasesForTrack(ctx context.Context, trackID int32) ([]models.ArtistWithFullAliases, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, awn.name, a.musicbrainz_id, a.image, a.image_source
		FROM artist_tracks at2
		JOIN artists_with_name awn ON awn.id = at2.artist_id
		JOIN artists a ON a.id = at2.artist_id
		WHERE at2.track_id = ?
		ORDER BY at2.is_primary DESC, awn.name`,
		trackID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var artists []models.ArtistWithFullAliases
	for rows.Next() {
		var a models.ArtistWithFullAliases
		var mbzID, image, imageSrc sql.NullString
		if err := rows.Scan(&a.ID, &a.Name, &mbzID, &image, &imageSrc); err != nil {
			return nil, err
		}
		a.MbzID = parseNullableUUID(mbzID)
		a.Image = parseNullableUUID(image)
		artists = append(artists, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The aliases are fetched after the rows are closed: a nested query would
	// occupy the connection it is waiting for when the pool has only one.
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range artists {
		aliases, err := s.getAliasesForEntity(ctx, "artist_aliases", "artist_id", artists[i].ID)
		if err != nil {
			return nil, err
		}
		artists[i].Aliases = aliases
	}
	return artists, nil
}

// getAliasesForEntity fetches all aliases for an entity from the given alias table.
func (s *Sqlite) getAliasesForEntity(ctx context.Context, table, idCol string, id int32) ([]models.Alias, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT alias, source, is_primary FROM `+table+` WHERE `+idCol+` = ?`, id)
	if err != nil {
		return nil, err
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

// nullableUUID converts a *uuid.UUID to a sql.NullString for storage.
func nullableUUID(u *uuid.UUID) sql.NullString {
	if u == nil || *u == uuid.Nil {
		return sql.NullString{}
	}
	return sql.NullString{String: u.String(), Valid: true}
}

// parseNullableUUID converts a sql.NullString from storage back to *uuid.UUID.
func parseNullableUUID(s sql.NullString) *uuid.UUID {
	if !s.Valid || s.String == "" {
		return nil
	}
	u, err := uuid.Parse(s.String)
	if err != nil {
		return nil
	}
	return &u
}

// cleanArtist deletes an artist that has no track left. Removing an artist from a
// track can leave it without any, and nothing else would notice.
func cleanArtist(ctx context.Context, tx *sql.Tx, artistID int32) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM artists
		WHERE id = ?
		  AND NOT EXISTS (SELECT 1 FROM artist_tracks WHERE artist_id = ?)`,
		artistID, artistID); err != nil {
		return fmt.Errorf("cleanArtist: %w", err)
	}
	return nil
}

// cleanTrack deletes a track that has neither an artist nor a listen left. A track
// that still has listens is kept: it is a leftover with a name and a history, and
// deleting it would throw listening data away that nobody asked to remove.
func cleanTrack(ctx context.Context, tx *sql.Tx, trackID int32) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM tracks
		WHERE id = ?
		  AND listen_count = 0
		  AND NOT EXISTS (SELECT 1 FROM artist_tracks WHERE track_id = ?)`,
		trackID, trackID); err != nil {
		return fmt.Errorf("cleanTrack: %w", err)
	}
	return nil
}

// cleanRelease tidies up after a release lost tracks or artist links:
//
//   - artist links of that release whose artist has no track in it any more,
//   - the release itself when no track is left, and with it the artists that no
//     longer have a track anywhere,
//   - tracks of that release that have neither an artist nor a listen left.
//
// Scoped to the one release on purpose: a merge or a delete must not decide about
// rows of an unrelated artist, which is what the previous library-wide sweep did
// — and what made it collide with a running import.
func cleanRelease(ctx context.Context, tx *sql.Tx, releaseID int32) error {
	// The artists to look at after the release is gone, collected while their
	// links still exist.
	rows, err := tx.QueryContext(ctx,
		`SELECT artist_id FROM artist_releases WHERE release_id = ?`, releaseID)
	if err != nil {
		return fmt.Errorf("cleanRelease: read artists: %w", err)
	}
	var artistIDs []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("cleanRelease: scan artist: %w", err)
		}
		artistIDs = append(artistIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("cleanRelease: read artists: %w", err)
	}

	// An artist that is still on the release but on none of its tracks does not
	// belong there any more; the trigger removes the release when that was its
	// last link.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM artist_releases
		WHERE release_id = ?
		  AND NOT EXISTS (
			SELECT 1 FROM artist_tracks at2
			JOIN tracks t ON at2.track_id = t.id
			WHERE at2.artist_id = artist_releases.artist_id
			  AND t.release_id = ?)`,
		releaseID, releaseID); err != nil {
		return fmt.Errorf("cleanRelease: stale artist links: %w", err)
	}

	// The release itself, when the merge moved its last track away. Its aliases
	// and links go with it through the cascades.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM releases
		WHERE id = ?
		  AND NOT EXISTS (SELECT 1 FROM tracks WHERE release_id = ?)`,
		releaseID, releaseID); err != nil {
		return fmt.Errorf("cleanRelease: delete release: %w", err)
	}

	for _, artistID := range artistIDs {
		if err := cleanArtist(ctx, tx, artistID); err != nil {
			return err
		}
	}
	return nil
}

// cleanReleaseTracks removes the tracks of a release that have neither an artist
// nor a listen left, the tracks a delete or a merge can leave behind.
func cleanReleaseTracks(ctx context.Context, tx *sql.Tx, releaseID int32) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM tracks WHERE release_id = ?`, releaseID)
	if err != nil {
		return fmt.Errorf("cleanReleaseTracks: %w", err)
	}
	var trackIDs []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("cleanReleaseTracks: scan: %w", err)
		}
		trackIDs = append(trackIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("cleanReleaseTracks: %w", err)
	}
	for _, trackID := range trackIDs {
		if err := cleanTrack(ctx, tx, trackID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Sqlite) PurgeAllData(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("PurgeAllData: BeginTx: %w", err)
	}
	defer tx.Rollback()
	// The listen triggers count down per deleted row, so 500k listens would fire
	// 500k updates. Reset the counters once instead, after the deletes.
	if _, err := tx.ExecContext(ctx, `UPDATE tracks SET listen_count = 0`); err != nil {
		return fmt.Errorf("PurgeAllData: reset listen counts: %w", err)
	}
	// Order respects foreign-key dependencies; cascades clean up junction and
	// alias tables automatically.
	for _, stmt := range []string{
		`DELETE FROM listens`,
		`DELETE FROM tracks`,
		`DELETE FROM releases`,
		`DELETE FROM artists`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("PurgeAllData: %w", err)
		}
	}
	return tx.Commit()
}

// compile-time assertion that *Sqlite implements db.DB
var _ db.DB = (*Sqlite)(nil)
