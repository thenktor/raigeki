package engine

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// DefaultPidFile is where the shipped service files keep the pid: rc.d on FreeBSD
// writes /var/run/raigeki.pid, the init.d script /run/raigeki.pid, and /var/run is
// the usual symlink to /run on the distributions that have it. restore checks it
// only when the file exists, so a system without one needs no flag.
const DefaultPidFile = "/var/run/raigeki.pid"

// checkPidFile reports whether the process named in a pid file is still alive.
// A missing file is not an error: service managers remove it on shutdown, so its
// absence is the answer "not running".
func checkPidFile(path string) (alive bool, pid int, err error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, fmt.Errorf("read %s: %w", path, err)
	}
	// daemon(8) and friends write a trailing newline, `cat` shows it as well
	raw := strings.TrimSpace(string(content))
	pid, err = strconv.Atoi(raw)
	if err != nil || pid <= 0 {
		return false, 0, fmt.Errorf("%s does not contain a process id: %q", path, raw)
	}
	return processAlive(pid), pid, nil
}
