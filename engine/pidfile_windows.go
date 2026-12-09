//go:build windows

package engine

import (
	"errors"

	"golang.org/x/sys/windows"
)

// processAlive opens the process to ask whether it exists. Access denied means it
// exists and belongs to someone else.
func processAlive(pid int) bool {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(handle)
	return true
}
