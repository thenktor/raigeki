//go:build unix

package sqlite

import (
	"os"
	"syscall"
)

// fileOwnerUID returns the user that owns p, and false when the file cannot be
// looked at or the platform keeps the owner somewhere unexpected.
func fileOwnerUID(p string) (int, bool) {
	fi, err := os.Stat(p)
	if err != nil {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

func currentUID() (int, bool) {
	return os.Geteuid(), true
}
