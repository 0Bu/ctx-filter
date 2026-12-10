//go:build darwin || freebsd || netbsd || openbsd || dragonfly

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
	kq, err := unix.Kqueue()
	if err != nil {
		return err
	}
	defer unix.Close(kq)

	var kev unix.Kevent_t
	unix.SetKevent(&kev, pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	kev.Fflags = unix.NOTE_EXIT

	changes := []unix.Kevent_t{kev}
	events := make([]unix.Kevent_t, 1)
	var zeroTimeout unix.Timespec
	for {
		n, err := unix.Kevent(kq, changes, events, &zeroTimeout)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.ESRCH) {
			// Process already exited into an unreaped zombie before registration.
			return nil
		}
		if err != nil {
			return err
		}
		if n > 0 {
			if events[0].Flags&unix.EV_ERROR != 0 {
				errno := unix.Errno(events[0].Data)
				if errno == unix.ESRCH {
					return nil
				}
				return errno
			}
			if events[0].Fflags&unix.NOTE_EXIT != 0 {
				return nil
			}
		}
		break
	}

	for {
		n, err := unix.Kevent(kq, nil, events, nil)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if n > 0 {
			if events[0].Flags&unix.EV_ERROR != 0 {
				errno := unix.Errno(events[0].Data)
				if errno == unix.ESRCH {
					return nil
				}
				return errno
			}
			if events[0].Fflags&unix.NOTE_EXIT != 0 {
				return nil
			}
		}
	}
}
