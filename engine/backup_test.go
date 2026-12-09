package engine_test

import (
	"bytes"
	"context"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/engine"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/logger"
)

// liveDB is the database the test process itself is using: a backup of it must not
// change it, and the copy has to carry the same number of listens.
func liveDB() string {
	return path.Join(cfg.DBDir(), "raigeki.db")
}

func testContext(t *testing.T) (context.Context, *zerolog.Logger, *bytes.Buffer) {
	t.Helper()
	l := zerolog.Nop()
	return logger.NewContext(&l), &l, new(bytes.Buffer)
}

func TestBackupWritesAConsistentCopy(t *testing.T) {
	ctx, l, out := testContext(t)
	dir := t.TempDir()

	require.NoError(t, engine.BackupData(ctx, l, out, liveDB(), dir))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	name := entries[0].Name()
	assert.True(t, strings.HasPrefix(name, "raigeki-"), "backup is named after the instance: %s", name)
	assert.True(t, strings.HasSuffix(name, ".db"), name)

	// the output says what was written and how to get it back
	assert.Contains(t, out.String(), "Wrote ")
	assert.Contains(t, out.String(), "schema ")
	assert.Contains(t, out.String(), "raigeki restore -file ")

	// the copy is a readable database with the same listens as the original
	before, err := store.Count(`SELECT COUNT(*) FROM listens`)
	require.NoError(t, err)
	after, err := engine.CountListensInFile(path.Join(dir, name))
	require.NoError(t, err)
	assert.EqualValues(t, before, after)
}

// The point of VACUUM INTO: the copy is a single file, so no write-ahead log has to
// travel with it.
func TestBackupWritesOneFile(t *testing.T) {
	ctx, l, out := testContext(t)
	dir := t.TempDir()

	require.NoError(t, engine.BackupData(ctx, l, out, liveDB(), dir))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "no -wal or -shm next to the copy")
}

func TestBackupNeedsAnExistingDirectory(t *testing.T) {
	ctx, l, out := testContext(t)
	err := engine.BackupData(ctx, l, out, liveDB(), filepath.Join(t.TempDir(), "missing"))
	require.ErrorContains(t, err, "does not exist")
}

func TestRestoreReplacesTheDatabase(t *testing.T) {
	ctx, l, _ := testContext(t)

	// a backup to restore
	backupDir := t.TempDir()
	out := new(bytes.Buffer)
	require.NoError(t, engine.BackupData(ctx, l, out, liveDB(), backupDir))
	entries, err := os.ReadDir(backupDir)
	require.NoError(t, err)
	backup := filepath.Join(backupDir, entries[0].Name())

	// a target directory with an unusable database and a leftover write-ahead log
	targetDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(targetDir, "raigeki.db"), []byte("not a database"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(targetDir, "raigeki.db-wal"), []byte("stale"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(targetDir, "raigeki.db-shm"), []byte("stale"), 0o644))

	require.NoError(t, engine.RestoreData(ctx, l, out, strings.NewReader("DESTROY_AND_RESTORE\n"), targetDir, backup, "", false))

	// the database is the backup now, and the stale log is gone — SQLite would
	// answer "database disk image is malformed" otherwise
	listens, err := engine.CountListensInFile(filepath.Join(targetDir, "raigeki.db"))
	require.NoError(t, err)
	before, err := store.Count(`SELECT COUNT(*) FROM listens`)
	require.NoError(t, err)
	assert.EqualValues(t, before, listens)
	assert.NoFileExists(t, filepath.Join(targetDir, "raigeki.db-wal"))
	assert.NoFileExists(t, filepath.Join(targetDir, "raigeki.db-shm"))
}

func TestRestoreNeedsTheWord(t *testing.T) {
	ctx, l, _ := testContext(t)
	backupDir := t.TempDir()
	require.NoError(t, engine.BackupData(ctx, l, new(bytes.Buffer), liveDB(), backupDir))
	entries, err := os.ReadDir(backupDir)
	require.NoError(t, err)
	backup := filepath.Join(backupDir, entries[0].Name())

	targetDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(targetDir, "raigeki.db"), []byte("old"), 0o644))

	err = engine.RestoreData(ctx, l, new(bytes.Buffer), strings.NewReader("ja\n"), targetDir, backup, "", false)
	require.ErrorContains(t, err, "nothing was restored")

	content, err := os.ReadFile(filepath.Join(targetDir, "raigeki.db"))
	require.NoError(t, err)
	assert.Equal(t, "old", string(content), "the database was replaced without the word")
}

func TestRestoreRefusesAFileThatIsNoBackup(t *testing.T) {
	ctx, l, _ := testContext(t)
	junk := filepath.Join(t.TempDir(), "junk.db")
	require.NoError(t, os.WriteFile(junk, []byte("nothing"), 0o644))

	err := engine.RestoreData(ctx, l, new(bytes.Buffer), strings.NewReader("DESTROY_AND_RESTORE\n"), t.TempDir(), junk, "", true)
	require.ErrorContains(t, err, "is not a database file")
}

func TestRestoreRefusesTheRunningDatabase(t *testing.T) {
	ctx, l, _ := testContext(t)
	err := engine.RestoreData(ctx, l, new(bytes.Buffer), nil, cfg.DBDir(), liveDB(), "", true)
	require.ErrorContains(t, err, "is the database that is running")
}

// A pid file is the only way to know whether the server is really gone: the
// service manager writes it and removes it on shutdown.
func TestRestoreRefusesARunningProcess(t *testing.T) {
	ctx, l, _ := testContext(t)
	backup, targetDir := backupAndTarget(t)
	pidFile := filepath.Join(t.TempDir(), "raigeki.pid")
	require.NoError(t, os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644))

	err := engine.RestoreData(ctx, l, new(bytes.Buffer), nil, targetDir, backup, pidFile, false)
	require.ErrorContains(t, err, "is still running")
	assert.Equal(t, "old", readTarget(t, targetDir), "nothing was replaced")
}

func TestRestoreForceIgnoresARunningProcess(t *testing.T) {
	ctx, l, _ := testContext(t)
	backup, targetDir := backupAndTarget(t)
	pidFile := filepath.Join(t.TempDir(), "raigeki.pid")
	require.NoError(t, os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644))

	require.NoError(t, engine.RestoreData(ctx, l, new(bytes.Buffer), nil, targetDir, backup, pidFile, true))
	assert.NotEqual(t, "old", readTarget(t, targetDir))
}

func TestRestoreWithoutAPidFile(t *testing.T) {
	ctx, l, _ := testContext(t)
	backup, targetDir := backupAndTarget(t)

	// a missing file is the answer "not running"
	require.NoError(t, engine.RestoreData(ctx, l, new(bytes.Buffer), strings.NewReader("DESTROY_AND_RESTORE\n"),
		targetDir, backup, filepath.Join(t.TempDir(), "missing.pid"), false))
	assert.NotEqual(t, "old", readTarget(t, targetDir))
}

func TestRestoreRejectsABrokenPidFile(t *testing.T) {
	ctx, l, _ := testContext(t)
	backup, targetDir := backupAndTarget(t)
	pidFile := filepath.Join(t.TempDir(), "raigeki.pid")
	require.NoError(t, os.WriteFile(pidFile, []byte("keine zahl"), 0o644))

	err := engine.RestoreData(ctx, l, new(bytes.Buffer), nil, targetDir, backup, pidFile, false)
	require.ErrorContains(t, err, "does not contain a process id")
}

// backupAndTarget produces a backup file and a directory holding an unusable
// database, both throwaway.
func backupAndTarget(t *testing.T) (backup, targetDir string) {
	t.Helper()
	ctx, l, _ := testContext(t)
	backupDir := t.TempDir()
	require.NoError(t, engine.BackupData(ctx, l, new(bytes.Buffer), liveDB(), backupDir))
	entries, err := os.ReadDir(backupDir)
	require.NoError(t, err)
	backup = filepath.Join(backupDir, entries[0].Name())

	targetDir = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(targetDir, "raigeki.db"), []byte("old"), 0o644))
	return backup, targetDir
}

func readTarget(t *testing.T, targetDir string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(targetDir, "raigeki.db"))
	require.NoError(t, err)
	return string(content)
}
