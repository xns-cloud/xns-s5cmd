//go:build !windows

package credentials

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Not parallel: the umask is process-wide.
func TestSaveToLimitsFileAndFolderUnderUmask(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing", ".xns")
	path := filepath.Join(dir, "credentials")
	creds := DefaultCredentials("http://relayer.example.com:9000", "AK", "SK", "", "")

	warning, err := SaveTo(path, creds)
	if err != nil {
		t.Fatalf("SaveTo into a missing folder: %v", err)
	}
	if warning != "" {
		t.Fatalf("warning = %q, want empty", warning)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0700 {
		t.Errorf("folder mode = %o, want 700", got)
	}

	// A umask of 0477 cuts a 0600 create down to 0200; the save must still
	// leave the file at 0600.
	old := syscall.Umask(0477)
	defer syscall.Umask(old)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}

	warning, err = SaveTo(path, creds)
	if err != nil {
		t.Fatalf("SaveTo under umask 0477: %v", err)
	}
	if warning != "" {
		t.Fatalf("warning = %q, want empty", warning)
	}
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Errorf("file mode under umask 0477 = %o, want 600", got)
	}
}
