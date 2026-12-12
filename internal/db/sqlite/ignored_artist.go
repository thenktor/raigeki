package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// ListIgnoredArtists returns every rule, oldest first: the order the command
// prints and the comparison reads.
func (s *Sqlite) ListIgnoredArtists(ctx context.Context) ([]models.IgnoredArtist, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, note, created_at FROM ignored_artists ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("ListIgnoredArtists: %w", err)
	}
	defer rows.Close()

	var out []models.IgnoredArtist
	for rows.Next() {
		var a models.IgnoredArtist
		if err := rows.Scan(&a.ID, &a.Name, &a.Note, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("ListIgnoredArtists: scan: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveIgnoredArtist stores a rule. A name that is already in the list — with any
// capitalisation, the comparison is case-insensitive — is not stored twice: the
// existing rule is returned, so adding an artist twice is a no-op rather than an
// error the caller has to explain.
func (s *Sqlite) SaveIgnoredArtist(ctx context.Context, opts db.SaveIgnoredArtistOpts) (*models.IgnoredArtist, error) {
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		return nil, errors.New("SaveIgnoredArtist: name not specified")
	}

	if existing, err := s.ignoredArtistByName(ctx, name); err != nil {
		return nil, err
	} else if existing != nil {
		return existing, nil
	}

	ret := models.IgnoredArtist{
		Name:      name,
		Note:      opts.Note,
		CreatedAt: time.Now().Unix(),
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO ignored_artists (name, note, created_at) VALUES (?,?,?)`,
		ret.Name, ret.Note, ret.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("SaveIgnoredArtist: insert: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("SaveIgnoredArtist: last id: %w", err)
	}
	ret.ID = int32(id)
	return &ret, nil
}

// ignoredArtistByName finds a rule that matches the name the way a submission
// does: case-insensitively, nothing else. SQLite's lower() folds ASCII only, so
// the comparison runs in Go over the — always short — list.
func (s *Sqlite) ignoredArtistByName(ctx context.Context, name string) (*models.IgnoredArtist, error) {
	all, err := s.ListIgnoredArtists(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if strings.EqualFold(all[i].Name, name) {
			return &all[i], nil
		}
	}
	return nil, nil
}

// DeleteIgnoredArtist removes one rule and hands it back, so the command can print
// the name it removed: an id alone says nothing to the reader. A rule that does not
// exist is not an error — the command reports it as such.
func (s *Sqlite) DeleteIgnoredArtist(ctx context.Context, id int32) (*models.IgnoredArtist, error) {
	existing, err := s.ignoredArtistByID(ctx, id)
	if err != nil || existing == nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM ignored_artists WHERE id = ?`, id); err != nil {
		return nil, fmt.Errorf("DeleteIgnoredArtist: delete: %w", err)
	}
	return existing, nil
}

// ignoredArtistByID loads the rule a delete is about to remove.
func (s *Sqlite) ignoredArtistByID(ctx context.Context, id int32) (*models.IgnoredArtist, error) {
	var a models.IgnoredArtist
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, note, created_at FROM ignored_artists WHERE id = ?`, id).
		Scan(&a.ID, &a.Name, &a.Note, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ignoredArtistByID: %w", err)
	}
	return &a, nil
}
