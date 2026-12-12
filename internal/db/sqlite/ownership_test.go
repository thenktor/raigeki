package sqlite

import (
	"os"
	"path"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The instance this runs on belongs to the user running the tests, so the check
// has to pass — otherwise every start would refuse.
func TestCheckDBOwnershipAcceptsOwnDirectory(t *testing.T) {
	assert.NoError(t, checkDBOwnership(t.TempDir()))
}

func TestCheckDBOwnershipAcceptsOwnDatabase(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(path.Join(dir, databaseName), []byte("x"), 0o600))

	assert.NoError(t, checkDBOwnership(dir))
}

// An upgrade from the old name: the file that decides who owns the library is the
// legacy one until the rename happened.
func TestCheckDBOwnershipLooksAtTheLegacyDatabase(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(path.Join(dir, legacyDatabaseName), []byte("x"), 0o600))

	assert.NoError(t, checkDBOwnership(dir))
}

// A directory that does not exist yet is created by the engine afterwards; the
// ownership check has nothing to compare and must not stand in its way.
func TestCheckDBOwnershipIgnoresAMissingDirectory(t *testing.T) {
	assert.NoError(t, checkDBOwnership(path.Join(t.TempDir(), "does-not-exist")))
}

// The case the check exists for: another user's database. The uid of a fresh
// process cannot be changed in a test, so the comparison and its sentence are
// checked on their own.
func TestOwnershipErrorNamesBothUsers(t *testing.T) {
	err := ownershipError("/var/db/raigeki/raigeki.db", 1001, 0)
	require.Error(t, err)

	msg := err.Error()
	assert.Contains(t, msg, "/var/db/raigeki/raigeki.db")
	assert.Contains(t, msg, "uid 1001")
	assert.Contains(t, msg, "uid 0")
}

// The mark tells the server not to retry: no wait turns this database into one of
// this process's databases.
func TestOwnershipErrorIsMarked(t *testing.T) {
	err := ownershipError("/var/db/raigeki/raigeki.db", 1001, 0)
	assert.ErrorIs(t, err, ErrWrongOwner)
}

func TestOwnershipErrorIsSilentForTheOwner(t *testing.T) {
	assert.NoError(t, ownershipError("/var/db/raigeki/raigeki.db", 1001, 1001))
}
