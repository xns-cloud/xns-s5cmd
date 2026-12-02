//go:build windows

package credentials

import (
	"errors"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// accessEntries runs icacls on path and returns its access entries, one per
// line, with the path itself removed.
func accessEntries(t *testing.T, path string) []string {
	t.Helper()
	out, err := exec.Command("icacls", path).CombinedOutput()
	if err != nil {
		t.Fatalf("icacls %s: %v\n%s", path, err, out)
	}
	var entries []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), path))
		if strings.Contains(line, ":(") {
			entries = append(entries, line)
		}
	}
	t.Logf("icacls %s:\n%s", path, out)
	return entries
}

func assertOnlyCurrentUser(t *testing.T, path string) {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	entries := accessEntries(t, path)
	if len(entries) != 1 {
		t.Fatalf("access entries = %q, want exactly one", entries)
	}
	want := strings.ToLower(u.Username + ":(F)")
	if got := strings.ToLower(entries[0]); got != want {
		t.Errorf("access entry = %q, want %q", entries[0], u.Username+":(F)")
	}
	if strings.Contains(entries[0], "(I)") {
		t.Errorf("access entry %q is inherited", entries[0])
	}
}

func TestSaveToLimitsFileToCurrentUser(t *testing.T) {
	// A service session has no USERNAME; the file must be limited anyway.
	t.Setenv("USERNAME", "")
	path := filepath.Join(t.TempDir(), "credentials")
	creds := DefaultCredentials("http://relayer.example.com:9000", "AK", "SK", "", "")

	for _, round := range []string{"first save", "second save over the file"} {
		warning, err := SaveTo(path, creds)
		if err != nil {
			t.Fatalf("%s: %v", round, err)
		}
		if warning != "" {
			t.Fatalf("%s: warning = %q, want empty", round, warning)
		}
		assertOnlyCurrentUser(t, path)
	}
}

func TestProtectFailsWhenCurrentUserUnknown(t *testing.T) {
	orig := currentUser
	currentUser = func() (*user.User, error) { return nil, errors.New("no user") }
	t.Cleanup(func() { currentUser = orig })

	path := filepath.Join(t.TempDir(), "credentials")
	creds := DefaultCredentials("http://relayer.example.com:9000", "AK", "SK", "", "")

	if err := enforceOwnerOnlyACL(t.TempDir()); err == nil {
		t.Fatal("enforceOwnerOnlyACL returned nil with no current user")
	}
	warning, err := SaveTo(path, creds)
	if err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	want := "Warning: the credentials file " + path + " was saved, but it could not be limited to your user account; restrict access to it yourself."
	if warning != want {
		t.Errorf("warning = %q, want %q", warning, want)
	}
}
