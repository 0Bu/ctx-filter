//go:build linux

package filter

import (
	"errors"

	"golang.org/x/sys/unix"
)

// waitProcessNoReap blocks until pid exits without reaping it, keeping pid and PGID pid pinned.
func waitProcessNoReap(pid int) error {
	if pid <= 0 {
		return nil
	}
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err
	}
}
