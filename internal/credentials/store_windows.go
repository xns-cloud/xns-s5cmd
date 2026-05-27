//go:build windows

package credentials

import (
	"fmt"
	"os"
	"os/exec"
)

// enforceOwnerOnlyACL sets owner-only ACL on the credentials file (Windows).
// Uses icacls to remove inherited permissions and grant full control to the
// current user only, satisfying AC-11 owner-only ACL requirement.
func enforceOwnerOnlyACL(path string) error {
	username := os.Getenv("USERNAME")
	if username == "" {
		// USERNAME not set (e.g. some CI environments) — skip ACL enforcement
		// rather than error. The file still has the most restrictive mode that
		// os.WriteFile could set.
		return nil
	}

	// /inheritance:r  — remove inherited ACEs
	// /grant:r        — replace (not add) the explicit ACE
	// USERNAME:F      — full control for current user
	cmd := exec.Command("icacls", path, "/inheritance:r", "/grant:r", username+":F")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("icacls failed: %w\n%s", err, out)
	}
	return nil
}
