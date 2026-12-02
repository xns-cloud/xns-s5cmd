//go:build windows

package credentials

import (
	"errors"
	"fmt"
	"os/exec"
	"os/user"
)

// currentUser looks up the account the credentials file is limited to. It is
// a variable so a test can make the lookup fail.
var currentUser = user.Current

// enforceOwnerOnlyACL limits the credentials file to the current user
// (Windows): icacls removes inherited access and grants full control to the
// current user's security identifier only. The account is named by its SID,
// which is known in every session, including one with no USERNAME set. When
// the user cannot be determined it returns an error, never nil.
func enforceOwnerOnlyACL(path string) error {
	u, err := currentUser()
	if err != nil {
		return fmt.Errorf("looking up the current user: %w", err)
	}
	if u.Uid == "" {
		return errors.New("the current user has no security identifier")
	}

	// /inheritance:r  — remove inherited ACEs
	// /grant:r        — replace (not add) the explicit ACE
	// *<SID>:F        — full control for the current user
	cmd := exec.Command("icacls", path, "/inheritance:r", "/grant:r", "*"+u.Uid+":F")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("icacls failed: %w\n%s", err, out)
	}
	return nil
}
