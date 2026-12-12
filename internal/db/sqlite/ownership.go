package sqlite

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path"
	"strconv"
)

// databaseName is the file this package opens; legacyDatabaseName is the name an
// installation from before the rename may still have in the directory.
const (
	databaseName       = "raigeki.db"
	legacyDatabaseName = "koito.db"
)

// checkDBOwnership refuses to open a database that belongs to another user.
//
// The server has to run as the user that owns the database, and so has every
// command that opens it: SQLite writes its write-ahead log and its shared memory
// file next to the database, both inherit the ownership of the process, and one
// run as root leaves files behind that the service user can no longer open. So
// the run that would break the instance stops before it touches anything.
//
// On a first start there is no file yet, and the directory decides who will own
// it.
func checkDBOwnership(dir string) error {
	p := path.Join(dir, databaseName)
	if _, err := os.Stat(p); err != nil {
		if legacy := path.Join(dir, legacyDatabaseName); exists(legacy) {
			p = legacy
		} else {
			p = dir
		}
	}

	owner, ok := fileOwnerUID(p)
	if !ok {
		return nil
	}
	uid, ok := currentUID()
	if !ok {
		return nil
	}
	return ownershipError(p, owner, uid)
}

// ErrWrongOwner marks a database that belongs to another user. Waiting does not
// change that, so callers stop instead of retrying.
var ErrWrongOwner = errors.New("the database belongs to another user")

// ownershipError words the mismatch once, for the platform side and its test.
func ownershipError(p string, owner, uid int) error {
	if owner == uid {
		return nil
	}
	return fmt.Errorf("%w: %s is owned by %s, but this process runs as %s; start it as the user that owns the database — the install script creates one", ErrWrongOwner, p, describeUser(owner), describeUser(uid))
}

// describeUser names the user when the system knows the id: a bare number in an
// error the reader has to act on says nothing about who they have to become.
func describeUser(uid int) string {
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil && u.Username != "" {
		return fmt.Sprintf("%s (uid %d)", u.Username, uid)
	}
	return fmt.Sprintf("uid %d", uid)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
