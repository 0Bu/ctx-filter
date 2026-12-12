package filter

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// O_NONBLOCK prevents waiting for a peer if a path turns out to be a FIFO.
// Check the descriptor itself so a replacement between stat and open cannot
// turn a regular file into a symlink or device.
func openRegularFile(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("expected a regular file: %s", path)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func readRegularFile(path string, limit int64) ([]byte, error) {
	f, err := openRegularFile(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes: %s", limit, path)
	}
	return raw, err
}

// CreateTemp creates a new 0600 file exclusively in the destination directory.
func writePrivateFileAtomic(path string, raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ctx-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// removeStateFile only removes regular files from an existing state directory.
func removeStateFile(path string, checkOwner bool) error {
	dir := filepath.Dir(path)
	if !isOwnedSafeDir(dir, checkOwner) {
		if _, err := os.Lstat(dir); err != nil {
			return err
		}
		return fmt.Errorf("unsafe state directory: %s", dir)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular file: %s", path)
	}
	return os.Remove(path)
}
