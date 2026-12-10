package filter

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestReadFilterFileWithZeroStatSize(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if data, size, err := readFilterFile(empty, 4096, false); err != nil || len(data) != 0 || size != 0 {
		t.Fatalf("empty file: size=%d, data=%q, err=%v", size, data, err)
	}

	const virtualFile = "/proc/self/status"
	info, err := os.Stat(virtualFile)
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Skip("procfs status with zero stat size is unavailable")
	}
	data, size, err := readFilterFile(virtualFile, 4096, false)
	if err != nil || size != int64(len(data)) || !bytes.HasPrefix(data, []byte("Name:")) {
		t.Fatalf("procfs status: size=%d, read %d bytes, err=%v", size, len(data), err)
	}
	if _, _, err := readFilterFile(virtualFile, 8, true); err == nil {
		t.Fatal("procfs input exceeded the cap without an error")
	}
}
