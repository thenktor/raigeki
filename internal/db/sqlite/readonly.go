package sqlite

import (
	"database/sql"
	"fmt"
)

// OpenReadOnly opens an existing database without touching it: no migrations, no
// writes. Used by the backup command, which must not change the database it copies.
func OpenReadOnly(path string) (*sql.DB, error) {
	dsn := "file:" + path + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("OpenReadOnly: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("OpenReadOnly: %w", err)
	}
	return db, nil
}
