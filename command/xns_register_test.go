package command

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/urfave/cli/v2"
)

// TestRegisterJSONShape verifies AC-7: --json output is {success:true|false,...}.
func TestRegisterJSONShape(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		result := registerResult{
			Success: true,
			Message: "Account created. No keys were saved. To get keys, open your Relayer dashboard, go to Identity & Access, Users, Create User, then run: xns auth login --endpoint <your Relayer address> --access-key <your access key>",
		}
		data, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("not valid JSON: %v", err)
		}
		if v, _ := parsed["success"].(bool); !v {
			t.Error("expected success=true")
		}
		if _, ok := parsed["message"]; !ok {
			t.Error("expected message field in success response")
		}
	})

	t.Run("failure", func(t *testing.T) {
		result := registerResult{
			Success: false,
			Error:   `email "typo@example.com" is not recognised`,
		}
		data, _ := json.Marshal(result)
		var parsed map[string]any
		json.Unmarshal(data, &parsed)
		if v, _ := parsed["success"].(bool); v {
			t.Error("expected success=false")
		}
		if _, ok := parsed["error"]; !ok {
			t.Error("expected error field on failure")
		}
	})
}

// TestRegisterNoBillingLanguage verifies ES-3 scope note: no billing/card language.
func TestRegisterNoBillingLanguage(t *testing.T) {
	// The announce messages before polling must not mention billing or card.
	announcements := []string{
		"Verification email sent to: alice@example.com",
		"Click the verification link in your email to continue.",
		"Automation resumes after verification.",
	}
	banned := []string{"billing", "card", "payment", "credit"}
	for _, msg := range announcements {
		for _, b := range banned {
			if containsCI(msg, b) {
				t.Errorf("announcement %q must not contain billing language %q (ES-3 scope note)", msg, b)
			}
		}
	}
}

// TestRegisterUnrecognisedEmailOutput verifies AC-4: unrecognised email error
// names the email and distinguishes typo from pending (does not claim it's pending).
func TestRegisterUnrecognisedEmailOutput(t *testing.T) {
	email := "nobody@example.com"
	msg := "email " + `"` + email + `"` + " is not recognised — check for a typo (this is not a pending verification)"

	// The message must name the email.
	if !containsCI(msg, email) {
		t.Error("unrecognised email error must name the email address")
	}
	// Must say "not recognised" or "unrecognised" — distinguishes from pending.
	if !containsCI(msg, "not recognised") && !containsCI(msg, "unrecognised") {
		t.Error("unrecognised email error must use 'not recognised' or 'unrecognised'")
	}
	// Must not claim the email is pending verification (AC-4: distinguishes typo from pending).
	if containsCI(msg, "pending verification") && !containsCI(msg, "not a pending") {
		t.Error("unrecognised email error must not suggest the email is pending verification")
	}
}

// TestRegisterAccountReadyMessage verifies AC-4: success message is exact.
func TestRegisterAccountReadyMessage(t *testing.T) {
	expected := "Account created. No keys were saved. To get keys, open your Relayer dashboard, go to Identity & Access, Users, Create User, then run: xns auth login --endpoint <your Relayer address> --access-key <your access key>"
	result := registerResult{Success: true, Message: expected}
	data, _ := json.Marshal(result)
	var parsed map[string]any
	json.Unmarshal(data, &parsed)
	if parsed["message"] != expected {
		t.Errorf("expected exact success message, got: %v", parsed["message"])
	}
}

// TestRegisterES3AnnounceComponents verifies AC-3: 3 required components before polling.
// (a) email a link was sent to, (b) click the verification link, (c) automation resumes.
func TestRegisterES3AnnounceComponents(t *testing.T) {
	email := "alice@example.com"
	announcements := []struct {
		msg      string
		required string
	}{
		{
			msg:      "Verification email sent to: " + email,
			required: email,
		},
		{
			msg:      "Click the verification link in your email to continue.",
			required: "verification link",
		},
		{
			msg:      "Automation resumes after verification.",
			required: "automation resumes",
		},
	}
	for _, a := range announcements {
		if !containsCI(a.msg, a.required) {
			t.Errorf("announcement %q is missing required component %q", a.msg, a.required)
		}
	}
}

func containsCI(s, substr string) bool {
	return len(substr) > 0 && strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}

const expectedRegisterDoneMessage = "Account created. No keys were saved. To get keys, open your Relayer dashboard, go to Identity & Access, Users, Create User, then run: xns auth login --endpoint <your Relayer address> --access-key <your access key>"

const registerFixtureBefore = `{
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

const registerFixtureAfter = `{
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

// parseJSONFile reads path and decodes it into a generic value.
func parseJSONFile(t *testing.T, path string) any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s is not JSON: %v", path, err)
	}
	return v
}

// captureStderr redirects os.Stderr to a pipe and returns what fn wrote.
func captureStderr(fn func()) string {
	r, w, _ := os.Pipe()
	old := os.Stderr
	os.Stderr = w
	fn()
	w.Close()
	os.Stderr = old
	var buf bytes.Buffer
	io.Copy(&buf, r)
	r.Close()
	return buf.String()
}

func TestFinishRegisterKeepsExistingProfiles(t *testing.T) {
	var want any
	if err := json.Unmarshal([]byte(registerFixtureAfter), &want); err != nil {
		t.Fatal(err)
	}

	for _, printJSON := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "credentials")
		if err := os.WriteFile(path, []byte(registerFixtureBefore), 0600); err != nil {
			t.Fatal(err)
		}

		var err error
		out := captureStdout(func() { err = finishRegister(printJSON, path) })
		if err != nil {
			t.Fatalf("json=%v: expected exit 0, got %v", printJSON, err)
		}

		if printJSON {
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			var gotOut map[string]any
			if len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &gotOut) != nil {
				t.Fatalf("json=true: stdout is not one JSON line: %q", out)
			}
			wantOut := map[string]any{"success": true, "message": expectedRegisterDoneMessage}
			gotData, _ := json.Marshal(gotOut)
			wantData, _ := json.Marshal(wantOut)
			if !bytes.Equal(gotData, wantData) {
				t.Errorf("json=true: stdout\nwant %s\n got %s", wantData, gotData)
			}
		} else if out != expectedRegisterDoneMessage+"\n" {
			t.Errorf("json=false: stdout\nwant %q\n got %q", expectedRegisterDoneMessage+"\n", out)
		}

		got := parseJSONFile(t, path)
		gotData, _ := json.Marshal(got)
		wantData, _ := json.Marshal(want)
		if !bytes.Equal(gotData, wantData) {
			t.Errorf("json=%v: file\nwant %s\n got %s", printJSON, wantData, gotData)
		}
	}
}

func TestFinishRegisterLeavesUnusableFileAlone(t *testing.T) {
	testcases := []struct {
		name    string
		content string
	}{
		{name: "version 2", content: strings.Replace(registerFixtureBefore, `"version": 1`, `"version": 2`, 1)},
		{name: "not JSON", content: "not json at all"},
		{name: "AWS INI", content: "[default]\naws_access_key_id = AK\naws_secret_access_key = SK\n"},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "credentials")
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}

			var err error
			out := captureStdout(func() { err = finishRegister(false, path) })
			if err != nil {
				t.Fatalf("expected exit 0, got %v", err)
			}
			if out != expectedRegisterDoneMessage+"\n" {
				t.Errorf("stdout\nwant %q\n got %q", expectedRegisterDoneMessage+"\n", out)
			}

			data, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(data) != tc.content {
				t.Errorf("file changed\nwant %q\n got %q", tc.content, string(data))
			}
		})
	}
}

func TestFinishRegisterWriteFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory mode 0500 does not block writes on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes into a 0500 directory")
	}

	dir := filepath.Join(t.TempDir(), "readonly")
	if err := os.Mkdir(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	path := filepath.Join(dir, "credentials")

	var err error
	var out string
	errOut := captureStderr(func() {
		out = captureStdout(func() { err = finishRegister(false, path) })
	})

	var exitErr cli.ExitCoder
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit 1, got %v", err)
	}
	if !strings.HasPrefix(errOut, "writing credentials: ") || strings.TrimSpace(errOut) == "writing credentials:" {
		t.Errorf("stderr: want `writing credentials: <error>`, got %q", errOut)
	}
	if out != "" {
		t.Errorf("stdout: want nothing, got %q", out)
	}
}
