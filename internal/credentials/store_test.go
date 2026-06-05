package credentials

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	overrideHome(t, dir)

	creds := DefaultCredentials(
		"https://relayer.example.com",
		"XNSAK1A2B3C4D5E6F7G8",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		"cc-test-001",
		"",
	)

	if err := Save(creds); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	p, err := loaded.GetActiveProfile()
	if err != nil {
		t.Fatalf("GetActiveProfile failed: %v", err)
	}

	if p.Endpoint != "https://relayer.example.com" {
		t.Errorf("endpoint mismatch: got %q", p.Endpoint)
	}
	if p.AccessKeyID != "XNSAK1A2B3C4D5E6F7G8" {
		t.Errorf("access_key_id mismatch: got %q", p.AccessKeyID)
	}
	if p.SecretAccessKey != "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY" {
		t.Errorf("secret_access_key mismatch: got %q", p.SecretAccessKey)
	}
	if p.CostCenterID != "cc-test-001" {
		t.Errorf("cost_center_id mismatch: got %q", p.CostCenterID)
	}
	if p.MuseToken != "" {
		t.Errorf("muse_token should be empty, got %q", p.MuseToken)
	}
	if loaded.Version != 1 {
		t.Errorf("version mismatch: got %d", loaded.Version)
	}
	if loaded.ActiveProfile != "default" {
		t.Errorf("active_profile mismatch: got %q", loaded.ActiveProfile)
	}
}

func TestMissingCredentials(t *testing.T) {
	dir := t.TempDir()
	overrideHome(t, dir)

	_, err := Load()
	if err != ErrNoCredentials {
		t.Fatalf("expected ErrNoCredentials, got %v", err)
	}
}

func TestCorruptCredentials(t *testing.T) {
	dir := t.TempDir()
	overrideHome(t, dir)

	credDir := filepath.Join(dir, ".xns")
	if err := os.MkdirAll(credDir, 0700); err != nil {
		t.Fatal(err)
	}
	credFile := filepath.Join(credDir, "credentials")
	if err := os.WriteFile(credFile, []byte("not json {{{{"), 0600); err != nil {
		t.Fatal(err)
	}

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for corrupt credentials, got nil")
	}
}

func TestSchemaVersion(t *testing.T) {
	creds := &Credentials{
		Version: 2,
		Profiles: map[string]Profile{
			"default": {},
		},
		ActiveProfile: "default",
	}
	if err := validate(creds); err == nil {
		t.Error("expected error for version != 1")
	}
}

func TestFiveKeySchema(t *testing.T) {
	// AC-11: profiles.default must have exactly 5 keys in serialised JSON.
	// The original test used struct field accesses which prove nothing — a struct
	// access can't catch a 6th JSON key being added. This test checks the serialised
	// byte stream directly.
	dir := t.TempDir()
	overrideHome(t, dir)

	creds := DefaultCredentials("https://relayer.example.com", "AK", "SK", "cc", "")
	if err := Save(creds); err != nil {
		t.Fatal(err)
	}

	// Read raw bytes to inspect the serialised shape.
	credFile, err := credentialsFilePath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(credFile)
	if err != nil {
		t.Fatal(err)
	}

	// Parse into a generic map to count JSON keys at the profiles.default level.
	var raw struct {
		Profiles map[string]map[string]any `json:"profiles"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("parsing serialised credentials: %v", err)
	}
	def, ok := raw.Profiles["default"]
	if !ok {
		t.Fatal("profiles.default not present in serialised JSON")
	}

	want := map[string]bool{
		"endpoint":          true,
		"access_key_id":     true,
		"secret_access_key": true,
		"cost_center_id":    true,
		"muse_token":        true,
	}
	if len(def) != 5 {
		t.Errorf("expected exactly 5 keys in profiles.default, got %d: %v", len(def), keys(def))
	}
	for k := range def {
		if !want[k] {
			t.Errorf("unexpected key %q in profiles.default", k)
		}
	}
	for k := range want {
		if _, present := def[k]; !present {
			t.Errorf("required key %q missing from profiles.default", k)
		}
	}
}

func TestVersionIsInteger(t *testing.T) {
	// AC-11: version must be integer 1, not string "1".
	// json.Unmarshal silently accepts "1" into an int field; we must check the
	// raw JSON bytes to ensure the value was written without quotes.
	dir := t.TempDir()
	overrideHome(t, dir)

	creds := DefaultCredentials("https://relayer.example.com", "AK", "SK", "cc", "")
	if err := Save(creds); err != nil {
		t.Fatal(err)
	}

	credFile, err := credentialsFilePath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(credFile)
	if err != nil {
		t.Fatal(err)
	}

	raw := string(data)
	// Must contain bare integer 1, not quoted string "1".
	if !strings.Contains(raw, `"version": 1`) && !strings.Contains(raw, `"version":1`) {
		t.Errorf("expected version to be written as integer 1; got excerpt: %q",
			raw[:min(80, len(raw))])
	}
	if strings.Contains(raw, `"version": "1"`) || strings.Contains(raw, `"version":"1"`) {
		t.Error("version was written as string \"1\" — must be integer 1")
	}
}

// keys returns the key names of a map (helper for error output).
func keys(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode check not applicable on Windows")
	}
	dir := t.TempDir()
	overrideHome(t, dir)

	creds := DefaultCredentials("https://relayer.example.com", "AK", "SK", "cc", "")
	if err := Save(creds); err != nil {
		t.Fatal(err)
	}

	credFile := filepath.Join(dir, ".xns", "credentials")
	info, err := os.Stat(credFile)
	if err != nil {
		t.Fatal(err)
	}
	mode := info.Mode().Perm()
	if mode != 0600 {
		t.Errorf("expected mode 0600, got %o", mode)
	}
}

// overrideHome temporarily sets the user's home directory environment variable
// to dir so that credentialsFilePath() resolves under a temp directory.
func overrideHome(t *testing.T, dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		old := os.Getenv("USERPROFILE")
		os.Setenv("USERPROFILE", dir)
		t.Cleanup(func() { os.Setenv("USERPROFILE", old) })
	} else {
		old := os.Getenv("HOME")
		os.Setenv("HOME", dir)
		t.Cleanup(func() { os.Setenv("HOME", old) })
	}
}
