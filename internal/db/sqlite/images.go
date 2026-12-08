package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

func (s *Sqlite) ImageHasAssociation(ctx context.Context, image uuid.UUID) (bool, error) {
	var exists int
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM artists WHERE image = ?
			UNION ALL
			SELECT 1 FROM releases WHERE image = ?
		)`, image.String(), image.String()).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("ImageHasAssociation: %w", err)
	}
	return exists == 1, nil
}

func (s *Sqlite) GetImageSource(ctx context.Context, image uuid.UUID) (string, error) {
	var src sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT image_source FROM artists WHERE image = ?
		UNION ALL
		SELECT image_source FROM releases WHERE image = ?
		LIMIT 1`,
		image.String(), image.String()).Scan(&src)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("GetImageSource: %w", err)
	}
	return src.String, nil
}

func (s *Sqlite) GetUserUploadedImageIDs(ctx context.Context) ([]uuid.UUID, error) {
	ret := make([]uuid.UUID, 0)
	rows, err := s.db.QueryContext(ctx, `
		SELECT image FROM artists WHERE image_source = 'User Upload' AND image IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("GetUserUploadedImageIDs: %w", err)
	}
	for rows.Next() {
		var imgidstr string
		err := rows.Scan(&imgidstr)
		if err != nil {
			return nil, fmt.Errorf("GetUserUploadedImageIDs: rows.Scan: %w", err)
		}
		imgid, err := uuid.Parse(imgidstr)
		if err != nil {
			return nil, fmt.Errorf("GetUserUploadedImageIDs: uuid.Parse: %w", err)
		}
		ret = append(ret, imgid)
	}
	rows, err = s.db.QueryContext(ctx, `
		SELECT image FROM releases WHERE image_source = 'User Upload' AND image IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("GetUserUploadedImageIDs: %w", err)
	}
	for rows.Next() {
		var imgidstr string
		err := rows.Scan(&imgidstr)
		if err != nil {
			return nil, fmt.Errorf("GetUserUploadedImageIDs: rows.Scan: %w", err)
		}
		imgid, err := uuid.Parse(imgidstr)
		if err != nil {
			return nil, fmt.Errorf("GetUserUploadedImageIDs: uuid.Parse: %w", err)
		}
		ret = append(ret, imgid)
	}
	return ret, nil
}

// imageTable maps an owner of a stored image to its table. Both tables carry an
// image and an image_source column.
type imageTable string

const (
	artistImages imageTable = "artists"
	albumImages  imageTable = "releases"
)

// imageIDs lists the stored images of a table.
func (s *Sqlite) imageIDs(ctx context.Context, table imageTable) ([]uuid.UUID, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT image FROM `+string(table)+` WHERE image IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("imageIDs(%s): %w", table, err)
	}
	defer rows.Close()

	ids := make([]uuid.UUID, 0)
	for rows.Next() {
		var imgidstr string
		if err := rows.Scan(&imgidstr); err != nil {
			return nil, fmt.Errorf("imageIDs(%s): scan: %w", table, err)
		}
		imgid, err := uuid.Parse(imgidstr)
		if err != nil {
			return nil, fmt.Errorf("imageIDs(%s): uuid.Parse: %w", table, err)
		}
		ids = append(ids, imgid)
	}
	return ids, rows.Err()
}

// dropImages forgets every stored image of a table, so the next visit looks the
// picture up again.
func (s *Sqlite) dropImages(ctx context.Context, table imageTable) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE `+string(table)+` SET image = NULL, image_source = NULL WHERE image IS NOT NULL`)
	if err != nil {
		return 0, fmt.Errorf("dropImages(%s): %w", table, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("dropImages(%s): rows affected: %w", table, err)
	}
	return n, nil
}

func (s *Sqlite) GetArtistImageIDs(ctx context.Context) ([]uuid.UUID, error) {
	return s.imageIDs(ctx, artistImages)
}

func (s *Sqlite) GetAlbumImageIDs(ctx context.Context) ([]uuid.UUID, error) {
	return s.imageIDs(ctx, albumImages)
}

func (s *Sqlite) ClearArtistImages(ctx context.Context) (int64, error) {
	return s.dropImages(ctx, artistImages)
}

func (s *Sqlite) ClearAlbumImages(ctx context.Context) (int64, error) {
	return s.dropImages(ctx, albumImages)
}
