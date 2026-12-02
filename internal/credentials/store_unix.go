//go:build !windows

package credentials

import "os"

// enforceOwnerOnlyACL sets mode 0600 on the credentials file (POSIX). The
// mode a file is created with is cut by the umask, so it is set here.
func enforceOwnerOnlyACL(path string) error {
	return os.Chmod(path, 0600)
}
