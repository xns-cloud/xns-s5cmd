package credentials

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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

	if _, err := Save(creds); err != nil {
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
	// profiles.default must have exactly 5 keys in serialized JSON.
	// The original test used struct field accesses which prove nothing — a struct
	// access can't catch a 6th JSON key being added. This test checks the serialized
	// byte stream directly.
	dir := t.TempDir()
	overrideHome(t, dir)

	creds := DefaultCredentials("https://relayer.example.com", "AK", "SK", "cc", "")
	if _, err := Save(creds); err != nil {
		t.Fatal(err)
	}

	// Read raw bytes to inspect the serialized shape.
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
		t.Fatalf("parsing serialized credentials: %v", err)
	}
	def, ok := raw.Profiles["default"]
	if !ok {
		t.Fatal("profiles.default not present in serialized JSON")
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
	if _, err := Save(creds); err != nil {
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
	if _, err := Save(creds); err != nil {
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

func TestSaveToLoadFromRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "creds.json")

	creds := DefaultCredentials("http://relayer.example.com:9000", "AK", "SK", "", "")
	if _, err := SaveTo(path, creds); err != nil {
		t.Fatalf("SaveTo failed: %v", err)
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom failed: %v", err)
	}
	p, err := loaded.GetActiveProfile()
	if err != nil {
		t.Fatalf("GetActiveProfile failed: %v", err)
	}
	if p.AccessKeyID != "AK" || p.Endpoint != "http://relayer.example.com:9000" {
		t.Errorf("roundtrip mismatch: %+v", p)
	}
}

func TestLoadFromMissing(t *testing.T) {
	_, err := LoadFrom(filepath.Join(t.TempDir(), "absent"))
	if err != ErrNoCredentials {
		t.Fatalf("expected ErrNoCredentials, got %v", err)
	}
}

func TestUpsertCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "creds.json")

	_, err := Upsert(path, "relayer", Profile{
		Endpoint:        "http://host:9000",
		AccessKeyID:     "AK",
		SecretAccessKey: "SK",
	})
	if err != nil {
		t.Fatalf("Upsert failed: %v", err)
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom failed: %v", err)
	}
	if loaded.ActiveProfile != "relayer" {
		t.Errorf("active_profile = %q, want relayer", loaded.ActiveProfile)
	}
	if loaded.Profiles["relayer"].AccessKeyID != "AK" {
		t.Errorf("profile not written: %+v", loaded.Profiles)
	}
}

func TestUpsertPreservesOtherProfiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "creds.json")

	if _, err := Upsert(path, "default", Profile{Endpoint: "http://a:9000", AccessKeyID: "AK1", SecretAccessKey: "SK1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Upsert(path, "relayer", Profile{Endpoint: "http://b:9000", AccessKeyID: "AK2", SecretAccessKey: "SK2"}); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Profiles) != 2 {
		t.Fatalf("expected 2 profiles, got %d: %v", len(loaded.Profiles), loaded.Profiles)
	}
	if loaded.Profiles["default"].AccessKeyID != "AK1" {
		t.Errorf("default profile clobbered: %+v", loaded.Profiles["default"])
	}
	if loaded.ActiveProfile != "relayer" {
		t.Errorf("active_profile = %q, want relayer (login switches active)", loaded.ActiveProfile)
	}
}

func TestUpsertReplacesProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "creds.json")

	if _, err := Upsert(path, "default", Profile{Endpoint: "http://a:9000", AccessKeyID: "OLD", SecretAccessKey: "S"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Upsert(path, "default", Profile{Endpoint: "http://a:9000", AccessKeyID: "NEW", SecretAccessKey: "S"}); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Profiles["default"].AccessKeyID != "NEW" {
		t.Errorf("profile not replaced: %+v", loaded.Profiles["default"])
	}
}

func TestUpsertRefusesNonXNSFile(t *testing.T) {
	// An AWS INI shared-credentials file passed via --credentials-file must
	// never be clobbered by auth login.
	path := filepath.Join(t.TempDir(), "credentials")
	ini := "[default]\naws_access_key_id = AK\naws_secret_access_key = SK\n"
	if err := os.WriteFile(path, []byte(ini), 0600); err != nil {
		t.Fatal(err)
	}

	_, err := Upsert(path, "default", Profile{Endpoint: "http://a:9000", AccessKeyID: "X", SecretAccessKey: "Y"})
	if err == nil {
		t.Fatal("expected error upserting into a non-XNS file, got nil")
	}

	data, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(data) != ini {
		t.Error("non-XNS file content was modified")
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

const ensureFixtureBefore = `{
  "version": 1,
  "profiles": {
    "work": {
      "endpoint": "http://relayer.example.com:9000",
      "access_key_id": "AKEXAMPLEWORK",
      "secret_access_key": "example-secret-work",
      "cost_center_id": "",
      "muse_token": ""
    },
    "home": {
      "endpoint": "https://home.example.com:9443",
      "access_key_id": "AKEXAMPLEHOME",
      "secret_access_key": "example-secret-home",
      "cost_center_id": "",
      "muse_token": ""
    }
  },
  "active_profile": "work"
}`

const ensureFixtureAfter = `{
  "version": 1,
  "profiles": {
    "work": {
      "endpoint": "http://relayer.example.com:9000",
      "access_key_id": "AKEXAMPLEWORK",
      "secret_access_key": "example-secret-work",
      "cost_center_id": "",
      "muse_token": ""
    },
    "home": {
      "endpoint": "https://home.example.com:9443",
      "access_key_id": "AKEXAMPLEHOME",
      "secret_access_key": "example-secret-home",
      "cost_center_id": "",
      "muse_token": ""
    },
    "default": {
      "endpoint": "",
      "access_key_id": "",
      "secret_access_key": "",
      "cost_center_id": "",
      "muse_token": ""
    }
  },
  "active_profile": "work"
}`

// assertFileJSON fails unless the file at path decodes to the same value as want.
func assertFileJSON(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got, expected any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("file is not JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	gotData, _ := json.Marshal(got)
	wantData, _ := json.Marshal(expected)
	if string(gotData) != string(wantData) {
		t.Errorf("file\nwant %s\n got %s", wantData, gotData)
	}
}

func TestEnsureDefaultProfileAddsEmptyDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials")
	if err := os.WriteFile(path, []byte(ensureFixtureBefore), 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := EnsureDefaultProfileAt(path); err != nil {
		t.Fatalf("EnsureDefaultProfileAt: %v", err)
	}

	assertFileJSON(t, path, ensureFixtureAfter)

	creds, err := LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}
	if creds.ActiveProfile != "work" {
		t.Errorf("active_profile: want work, got %q", creds.ActiveProfile)
	}
}

func TestEnsureDefaultProfileCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials")

	if _, err := EnsureDefaultProfileAt(path); err != nil {
		t.Fatalf("EnsureDefaultProfileAt: %v", err)
	}

	assertFileJSON(t, path, `{
  "version": 1,
  "profiles": {
    "default": {
      "endpoint": "",
      "access_key_id": "",
      "secret_access_key": "",
      "cost_center_id": "",
      "muse_token": ""
    }
  },
  "active_profile": "default"
}`)

	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0600 {
		t.Errorf("expected mode 0600, got %o", mode)
	}
}

func TestEnsureDefaultProfileLeavesExistingDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials")
	content := strings.Replace(ensureFixtureBefore, `"home"`, `"default"`, 1)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	past := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}

	if _, err := EnsureDefaultProfileAt(path); err != nil {
		t.Fatalf("EnsureDefaultProfileAt: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != content {
		t.Errorf("file changed\nwant %q\n got %q", content, string(data))
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Errorf("modification time changed: want %v, got %v", past, info.ModTime())
	}
}

// failProtect makes Protect fail for the rest of the test.
func failProtect(t *testing.T) {
	t.Helper()
	orig := Protect
	Protect = func(string) error { return errors.New("access could not be limited") }
	t.Cleanup(func() { Protect = orig })
}

func TestSaveToWarnsWhenAccessCannotBeLimited(t *testing.T) {
	failProtect(t)
	path := filepath.Join(t.TempDir(), "creds.json")

	creds := DefaultCredentials("http://relayer.example.com:9000", "AKNEW", "SKNEW", "", "")
	warning, err := SaveTo(path, creds)
	if err != nil {
		t.Fatalf("SaveTo returned an error, want nil: %v", err)
	}
	want := "Warning: the credentials file " + path + " was saved, but it could not be limited to your user account; restrict access to it yourself."
	if warning != want {
		t.Fatalf("warning = %q\nwant      %q", warning, want)
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom failed: %v", err)
	}
	p, err := loaded.GetActiveProfile()
	if err != nil {
		t.Fatal(err)
	}
	if p.AccessKeyID != "AKNEW" || p.SecretAccessKey != "SKNEW" {
		t.Errorf("saved profile = %+v, want the new keys", p)
	}
}

func TestSaveToLimitsFileBeforeKeysAreWritten(t *testing.T) {
	orig := Protect
	t.Cleanup(func() { Protect = orig })
	var sizes []int64
	Protect = func(p string) error {
		info, err := os.Stat(p)
		if err != nil {
			t.Errorf("Protect was handed %q, which does not exist: %v", p, err)
			sizes = append(sizes, -1)
			return orig(p)
		}
		sizes = append(sizes, info.Size())
		return orig(p)
	}

	path := filepath.Join(t.TempDir(), "creds.json")
	creds := DefaultCredentials("http://relayer.example.com:9000", "AK", "SK", "", "")
	if _, err := SaveTo(path, creds); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	if len(sizes) != 1 || sizes[0] != 0 {
		t.Fatalf("Protect saw file sizes %v, want one call on an empty file", sizes)
	}
}

func TestSaveToOntoDirectoryIsAnError(t *testing.T) {
	path := t.TempDir()

	creds := DefaultCredentials("http://relayer.example.com:9000", "AK", "SK", "", "")
	warning, err := SaveTo(path, creds)
	if err == nil {
		t.Fatal("SaveTo onto a directory returned nil error")
	}
	if warning != "" {
		t.Errorf("warning = %q, want empty", warning)
	}
}
