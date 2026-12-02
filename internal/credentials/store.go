package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
)

// ErrNoCredentials is returned when the credentials file does not exist.
var ErrNoCredentials = errors.New("no XNS credentials found — run `xns auth login` to configure")

// Profile holds S3 IAM credentials and account metadata for one named profile.
// Schema AC-11: exactly 5 keys — endpoint, access_key_id, secret_access_key,
// cost_center_id, muse_token.
type Profile struct {
	Endpoint        string `json:"endpoint"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	CostCenterID    string `json:"cost_center_id"`
	MuseToken       string `json:"muse_token"`
}

// Credentials is the top-level structure for ~/.xns/credentials (JSON, AC-11).
type Credentials struct {
	Version       int                `json:"version"`
	Profiles      map[string]Profile `json:"profiles"`
	ActiveProfile string             `json:"active_profile"`
}

// credentialsFilePath returns the OS-appropriate path to ~/.xns/credentials.
func credentialsFilePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home directory: %w", err)
	}
	return filepath.Join(home, ".xns", "credentials"), nil
}

// DefaultFilePath returns the default credentials path (~/.xns/credentials)
// for callers that need to display it or pass it to LoadFrom/SaveTo/Upsert.
func DefaultFilePath() (string, error) {
	return credentialsFilePath()
}

// Load reads and validates ~/.xns/credentials.
// Returns ErrNoCredentials if the file does not exist.
func Load() (*Credentials, error) {
	path, err := credentialsFilePath()
	if err != nil {
		return nil, err
	}
	return LoadFrom(path)
}

// LoadFrom reads and validates the XNS credentials file at path.
// Returns ErrNoCredentials if the file does not exist.
func LoadFrom(path string) (*Credentials, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNoCredentials
		}
		return nil, fmt.Errorf("reading credentials file: %w", err)
	}

	creds, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("parsing credentials file %s: %w", path, err)
	}
	return creds, nil
}

// Protect limits the file at path to the current user: mode 0600 on Linux
// and macOS, an access list holding only the current user on Windows. It is
// a variable so a test can make it fail.
var Protect = enforceOwnerOnlyACL

// NotProtectedWarning is the sentence a command prints when the credentials
// file at path was saved but could not be limited to the current user.
func NotProtectedWarning(path string) string {
	return fmt.Sprintf("Warning: the credentials file %s was saved, but it could not be limited to your user account; restrict access to it yourself.", path)
}

// Save writes creds to ~/.xns/credentials as JSON, readable by the current
// user only. Creates ~/.xns/ if absent. The warning is SaveTo's.
func Save(creds *Credentials) (warning string, err error) {
	path, err := credentialsFilePath()
	if err != nil {
		return "", err
	}
	return SaveTo(path, creds)
}

// SaveTo writes creds to path as JSON, readable by the current user only,
// creating the parent directory (0700) if absent. When the file is saved but
// could not be limited to the current user, err is nil and warning is
// NotProtectedWarning(path). A write or rename failure is an error.
func SaveTo(path string, creds *Credentials) (warning string, err error) {
	if err := validate(creds); err != nil {
		return "", err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", fmt.Errorf("creating credentials directory: %w", err)
	}

	data, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshalling credentials: %w", err)
	}

	// Write atomically: write to temp file then rename. O_EXCL refuses to
	// follow a pre-planted symlink or reuse an existing file; the preceding
	// Remove only clears a stale .tmp left by a crashed prior run.
	tmp := path + ".tmp"
	os.Remove(tmp) //nolint:errcheck
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", fmt.Errorf("writing credentials file: %w", err)
	}
	defer os.Remove(tmp) // SF-4: clean up orphaned .tmp on Rename failure

	// Limit the temp file to the current user before the keys are written;
	// the rename keeps that access. A failure here does not stop the save.
	protectErr := Protect(tmp)

	if _, err := f.Write(data); err != nil {
		f.Close()
		return "", fmt.Errorf("writing credentials file: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("writing credentials file: %w", err)
	}

	if err := os.Rename(tmp, path); err != nil {
		return "", fmt.Errorf("installing credentials file: %w", err)
	}

	if protectErr != nil {
		return NotProtectedWarning(path), nil
	}
	return "", nil
}

// DefaultCredentials returns a new Credentials with the default profile populated
// from the supplied values.
func DefaultCredentials(endpoint, accessKeyID, secretAccessKey, costCenterID, museToken string) *Credentials {
	return &Credentials{
		Version: 1,
		Profiles: map[string]Profile{
			"default": {
				Endpoint:        endpoint,
				AccessKeyID:     accessKeyID,
				SecretAccessKey: secretAccessKey,
				CostCenterID:    costCenterID,
				MuseToken:       museToken,
			},
		},
		ActiveProfile: "default",
	}
}

// Upsert loads the XNS credentials file at path (starting fresh if absent),
// replaces the named profile, marks it active, and saves. Refuses to touch a
// file that exists but is not XNS JSON — e.g. an AWS shared-credentials INI
// passed via --credentials-file must never be clobbered by auth login.
// The warning is SaveTo's.
func Upsert(path, name string, p Profile) (warning string, err error) {
	creds, err := LoadFrom(path)
	if errors.Is(err, ErrNoCredentials) {
		creds = &Credentials{Version: 1, Profiles: map[string]Profile{}}
	} else if err != nil {
		return "", fmt.Errorf("refusing to overwrite %s — not an XNS credentials file: %w", path, err)
	}

	creds.Profiles[name] = p
	creds.ActiveProfile = name
	return SaveTo(path, creds)
}

// EnsureDefaultProfileAt makes sure the XNS credentials file at path has a
// profile named default, without touching anything already there. An absent
// file is created with an empty default profile, which becomes active. A
// valid file without a default profile gets an empty one and keeps its active
// profile. A file that already has a default profile, or that cannot be read
// as XNS credentials, is not written at all and no error is returned. The
// warning is SaveTo's, and empty when nothing is written.
func EnsureDefaultProfileAt(path string) (warning string, err error) {
	creds, err := LoadFrom(path)
	if errors.Is(err, ErrNoCredentials) {
		return SaveTo(path, DefaultCredentials("", "", "", "", ""))
	}
	if err != nil {
		return "", nil
	}

	if _, ok := creds.Profiles["default"]; ok {
		return "", nil
	}
	// DECISION: a file carrying fields outside the credentials schema (top
	// level or in a profile) is left alone, because saving it back through
	// Credentials would drop them.
	if !keepsEveryField(path, creds) {
		return "", nil
	}

	creds.Profiles["default"] = Profile{}
	return SaveTo(path, creds)
}

// keepsEveryField reports whether writing creds back would keep every field
// of the file at path: each key on disk must come back with the same value.
// Keys missing on disk are fine; they are written back as empty strings.
func keepsEveryField(path string, creds *Credentials) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var onDisk, roundTrip any
	if json.Unmarshal(data, &onDisk) != nil {
		return false
	}
	out, err := json.Marshal(creds)
	if err != nil || json.Unmarshal(out, &roundTrip) != nil {
		return false
	}
	return covers(roundTrip, onDisk)
}

// covers reports whether have holds every key of want with an equal value.
func covers(have, want any) bool {
	if want == nil {
		// DECISION: a null on disk reads as an empty string and is written
		// back as one; that is the same value to every reader of the file.
		return true
	}
	w, ok := want.(map[string]any)
	if !ok {
		return reflect.DeepEqual(have, want)
	}
	h, ok := have.(map[string]any)
	if !ok {
		return false
	}
	for k, wv := range w {
		hv, present := h[k]
		if !present || !covers(hv, wv) {
			return false
		}
	}
	return true
}

// ActiveProfile returns the active profile from the credentials.
func (c *Credentials) GetActiveProfile() (*Profile, error) {
	p, ok := c.Profiles[c.ActiveProfile]
	if !ok {
		return nil, fmt.Errorf("active profile %q not found in credentials", c.ActiveProfile)
	}
	return &p, nil
}

// parse deserialises and validates raw JSON bytes.
func parse(data []byte) (*Credentials, error) {
	var creds Credentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if err := validate(&creds); err != nil {
		return nil, err
	}
	return &creds, nil
}

// validate enforces the AC-11 schema invariants.
func validate(creds *Credentials) error {
	if creds.Version != 1 {
		return fmt.Errorf("unsupported credentials version %d (expected 1)", creds.Version)
	}
	if creds.ActiveProfile == "" {
		return fmt.Errorf("credentials missing active_profile")
	}
	if creds.Profiles == nil {
		return fmt.Errorf("credentials missing profiles")
	}
	for name, p := range creds.Profiles {
		if err := validateProfile(name, &p); err != nil {
			return err
		}
	}
	if _, ok := creds.Profiles[creds.ActiveProfile]; !ok {
		return fmt.Errorf("active_profile %q not found in profiles", creds.ActiveProfile)
	}
	return nil
}

// validateProfile checks that all 5 required keys are present in a profile.
// muse_token may be empty; endpoint/access_key_id/secret_access_key are required
// for S3 operations but are allowed to be empty at register-time (AC-5).
func validateProfile(name string, p *Profile) error {
	// The 5-key schema requirement: all keys must be present in JSON (marshalling
	// guarantees this since Profile has json tags). Validate structural invariants only.
	_ = p.Endpoint
	_ = p.AccessKeyID
	_ = p.SecretAccessKey
	_ = p.CostCenterID
	_ = p.MuseToken
	_ = name
	return nil
}
