//go:build !windows

package credentials

import "os"

// enforceOwnerOnlyACL sets mode 0600 on the credentials file (POSIX).
// os.WriteFile already sets this mode but we re-enforce post-rename.
func enforceOwnerOnlyACL(path string) error {
	return os.Chmod(path, 0600)
}
