package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db/sqlite"
)

// Backup writes a consistent copy of the database into dir. It does not touch the
// database itself: the copy is made with SQLite's VACUUM INTO, which reads through
// the engine — that way a copy taken while the server runs still contains what the
// write-ahead log holds, instead of missing the last transactions like a plain
// file copy would.
func Backup(getenv func(string) string, w io.Writer, version, commit, dir string) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("Backup: %w", err)
	}
	defer l.Debug().Msg("Backup: done")

	if err := backupData(ctx, l, w, path.Join(cfg.DBDir(), "raigeki.db"), dir); err != nil {
		return fmt.Errorf("Backup: %w", err)
	}
	return nil
}

// BackupData exposes the filesystem part for tests.
func BackupData(ctx context.Context, l *zerolog.Logger, w io.Writer, dbPath, dir string) error {
	return backupData(ctx, l, w, dbPath, dir)
}

// CountListensInFile answers how many listens a database file holds, without
// opening it through the configured directory.
func CountListensInFile(file string) (int64, error) {
	db, err := sqlite.OpenReadOnly(file)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	return countRows(context.Background(), db, `SELECT COUNT(*) FROM listens`)
}

// backupData is the part that talks to the filesystem, separated so a test can hand
// in its own paths.
func backupData(ctx context.Context, l *zerolog.Logger, w io.Writer, dbPath, dir string) error {
	info, err := os.Stat(dbPath)
	if err != nil {
		return fmt.Errorf("no database at %s: %w", dbPath, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory, not a database", dbPath)
	}
	targetDir, err := backupTargetDir(dir)
	if err != nil {
		return err
	}

	name := "raigeki-" + time.Now().Format("2006-01-02-150405") + ".db"
	target := filepath.Join(targetDir, name)
	if _, err := os.Stat(target); err == nil {
		return fmt.Errorf("%s exists already, run it again in a second", target)
	}

	db, err := sqlite.OpenReadOnly(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	l.Info().Msgf("Backup: writing %s", target)
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, target); err != nil {
		return fmt.Errorf("copy the database into %s: %w", target, err)
	}

	// The copy is checked before it is announced: a backup nobody verified is a
	// backup nobody knows is usable.
	verify, err := sqlite.OpenReadOnly(target)
	if err != nil {
		return fmt.Errorf("check the copy: %w", err)
	}
	defer verify.Close()
	if err := verifyCopy(ctx, verify); err != nil {
		return fmt.Errorf("check the copy %s: %w", target, err)
	}
	listens, err := countRows(ctx, verify, `SELECT COUNT(*) FROM listens`)
	if err != nil {
		return fmt.Errorf("count the listens in the copy: %w", err)
	}
	schema, err := countRows(ctx, verify, `SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version`)
	if err != nil {
		return fmt.Errorf("read the schema version of the copy: %w", err)
	}
	size, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("stat the copy: %w", err)
	}

	fmt.Fprintf(w, "Wrote %s\n", target)
	fmt.Fprintf(w, "      %s, schema %d, %d listens\n", humanBytes(size.Size()), schema, listens)
	fmt.Fprintf(w, "\nRestore: stop Raigeki, then\n")
	fmt.Fprintf(w, "  raigeki restore -file %s\n", target)
	return nil
}

// backupTargetDir turns the -dir argument into an existing directory, so a typo
// does not silently write the backup somewhere unexpected.
func backupTargetDir(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("the output directory %s does not exist", abs)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", abs)
	}
	return abs, nil
}

// verifyCopy runs SQLite's integrity check on the fresh copy.
func verifyCopy(ctx context.Context, db *sql.DB) error {
	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("integrity check failed: %s", result)
	}
	return nil
}

// countRows runs a query that returns a single number.
func countRows(ctx context.Context, db *sql.DB, query string) (int64, error) {
	var n sql.NullInt64
	if err := db.QueryRowContext(ctx, query).Scan(&n); err != nil {
		return 0, err
	}
	return n.Int64, nil
}

// humanBytes writes a size the way a file manager does, in MiB above a megabyte.
func humanBytes(n int64) string {
	const mib = 1024 * 1024
	if n >= mib {
		return fmt.Sprintf("%.1f MiB", float64(n)/mib)
	}
	return fmt.Sprintf("%.0f KiB", float64(n)/1024)
}

// Restore replaces the database with a backup. Everything that is in the database
// now is gone afterwards, so the question demands a word and not a "y".
func Restore(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit, file, pidFile string, force bool) error {
	l, ctx, err := initLogger(getenv, version, commit, w)
	if err != nil {
		return fmt.Errorf("Restore: %w", err)
	}

	if err := restoreData(ctx, l, w, confirm, cfg.DBDir(), file, pidFile, force); err != nil {
		return fmt.Errorf("Restore: %w", err)
	}
	return nil
}

// RestoreData exposes the filesystem part for tests.
func RestoreData(ctx context.Context, l *zerolog.Logger, w io.Writer, confirm io.Reader, dbDir, file, pidFile string, force bool) error {
	return restoreData(ctx, l, w, confirm, dbDir, file, pidFile, force)
}

// restoreData is the part that talks to the filesystem, separated so a test can
// hand in its own directory.
func restoreData(ctx context.Context, l *zerolog.Logger, w io.Writer, confirm io.Reader, dbDir, file, pidFile string, force bool) error {
	if strings.TrimSpace(file) == "" {
		return errors.New("no backup file given, use -file")
	}
	source, err := filepath.Abs(file)
	if err != nil {
		return fmt.Errorf("resolve %q: %w", file, err)
	}
	target := filepath.Join(dbDir, "raigeki.db")
	if samePath(source, target) {
		return fmt.Errorf("%s is the database that is running, pick the backup file", source)
	}
	if _, err := os.Stat(source); err != nil {
		return fmt.Errorf("no backup at %s: %w", source, err)
	}

	// The backup is opened before anything is touched: restoring a truncated or
	// foreign file would replace a working database with nothing.
	db, err := sqlite.OpenReadOnly(source)
	if err != nil {
		return fmt.Errorf("%s is not a database file: %w", source, err)
	}
	defer db.Close()
	if err := verifyCopy(ctx, db); err != nil {
		return fmt.Errorf("%s is not a usable backup: %w", source, err)
	}
	// Checked before the question: asking someone to type DESTROY_AND_RESTORE and
	// then failing on a foreign file wastes the one decision that matters.
	listens, err := countRows(ctx, db, `SELECT COUNT(*) FROM listens`)
	if err != nil {
		return fmt.Errorf("%s is not a Raigeki database: %w", source, err)
	}
	schema, err := countRows(ctx, db, `SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version`)
	if err != nil {
		return fmt.Errorf("%s has no schema version: %w", source, err)
	}

	// The pid file is the only way to know whether the server is really gone; a
	// running server keeps its handle on the file that is about to vanish.
	if pidFile != "" {
		alive, pid, err := checkPidFile(pidFile)
		if err != nil {
			return err
		}
		if alive {
			if !force {
				return fmt.Errorf("Raigeki is still running (pid %d from %s); stop it first, or pass -force if that file is out of date",
					pid, pidFile)
			}
			l.Warn().Msgf("Raigeki seems to be running (pid %d from %s), restoring anyway because of -force", pid, pidFile)
		}
	}

	question := fmt.Sprintf(
		"Raigeki must be stopped. This destroys the current database in %s and replaces it with %s (%d listens, schema %d).",
		dbDir, source, listens, schema)
	ok, err := confirmed(w, confirm, force, question, "DESTROY_AND_RESTORE")
	if err != nil {
		return err
	}
	if !ok {
		return errNothingRestored
	}

	// Write next to the target first and rename when it is complete: a copy that
	// breaks off leaves the old database in place.
	tmp, err := os.CreateTemp(dbDir, "raigeki.db.restore-*")
	if err != nil {
		return fmt.Errorf("create the temporary file in %s: %w", dbDir, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := copyFile(source, tmp); err != nil {
		tmp.Close()
		return fmt.Errorf("copy %s: %w", source, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("flush the copy: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close the copy: %w", err)
	}
	if info, err := os.Stat(target); err == nil {
		if err := os.Chmod(tmpName, info.Mode().Perm()); err != nil {
			return fmt.Errorf("take over the file mode: %w", err)
		}
	}

	// A write-ahead log of the old database does not belong to the new one; SQLite
	// answers "database disk image is malformed" when it finds one.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(target + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", target+suffix, err)
		}
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("replace %s: %w", target, err)
	}

	l.Info().Msgf("Restored %s from %s (%d listens, schema %d)", target, source, listens, schema)
	fmt.Fprintf(w, "Replaced %s with %s\n", target, source)
	fmt.Fprintf(w, "      %d listens, schema %d\n", listens, schema)
	fmt.Fprintf(w, "\nStart Raigeki. A backup with an older schema is migrated on the next start.\n")
	return nil
}

// errNothingRestored is returned when the question was answered with something
// other than the word.
var errNothingRestored = errors.New("nothing was restored")

// samePath compares two paths without resolving symlinks.
func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

// copyFile copies src into an open file without loading it into memory.
func copyFile(src string, dst *os.File) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if _, err := io.Copy(dst, in); err != nil {
		return err
	}
	return dst.Sync()
}
