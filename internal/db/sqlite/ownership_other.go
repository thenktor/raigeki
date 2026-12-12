//go:build !unix

package sqlite

// fileOwnerUID has nothing to report here: Windows expresses access as an ACL
// with an entry per user instead of one owner, and the remaining non-unix targets
// have no file ownership at all. Keeping a root server off the database of the
// service user is a check for the unix ports; on these the open call decides.
func fileOwnerUID(string) (int, bool) { return 0, false }

func currentUID() (int, bool) { return 0, false }
