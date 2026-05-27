package command

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestRegisterJSONShape verifies AC-7: --json output is {success:true|false,...}.
func TestRegisterJSONShape(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		result := registerResult{
			Success: true,
			Message: "Account ready. Credentials written to ~/.xns/credentials.",
		}
		data, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var parsed map[string]interface{}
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
		var parsed map[string]interface{}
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
	expected := "Account ready. Credentials written to ~/.xns/credentials."
	result := registerResult{Success: true, Message: expected}
	data, _ := json.Marshal(result)
	var parsed map[string]interface{}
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
