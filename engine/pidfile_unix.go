//go:build !windows

package engine

import (
	"errors"
	"syscall"
)

// processAlive asks the kernel whether a process with that id exists. Signal 0 is
// not delivered; it only runs the permission check, which answers "no such process"
// or "not yours". The second case means the process is there.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
