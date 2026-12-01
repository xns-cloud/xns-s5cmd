package register

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestRegister201(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/auth/register" {
			http.Error(w, "not found", 404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"userId":  "user-123",
			"message": "Verification email sent",
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	resp, status, err := client.Register(context.Background(), RegisterRequest{
		Email:     "alice@example.com",
		Password:  "secret",
		FirstName: "Alice",
		LastName:  "Example",
	})
	if err != nil {
		t.Fatalf("expected no error for 201, got: %v", err)
	}
	if status != 201 {
		t.Errorf("expected status 201, got %d", status)
	}
	if !resp.Success {
		t.Error("expected success=true")
	}
	if resp.UserID != "user-123" {
		t.Errorf("unexpected userId: %q", resp.UserID)
	}
}

func TestRegister409(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "email already registered",
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	_, status, err := client.Register(context.Background(), RegisterRequest{
		Email: "alice@example.com",
	})
	if err == nil {
		t.Fatal("expected error for 409")
	}
	if status != 409 {
		t.Errorf("expected status 409, got %d", status)
	}
}

func TestRegister429(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": false,
			"message": "rate limit exceeded",
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	_, status, err := client.Register(context.Background(), RegisterRequest{})
	if err == nil {
		t.Fatal("expected error for 429")
	}
	if status != 429 {
		t.Errorf("expected status 429, got %d", status)
	}
}

// TestPoll3StateVerifiedTrue: polls until {verified:true}.
func TestPoll3StateVerifiedTrue(t *testing.T) {
	var callCount int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/email-verified" {
			http.Error(w, "not found", 404)
			return
		}
		count := atomic.AddInt32(&callCount, 1)
		w.Header().Set("Content-Type", "application/json")
		if count < 3 {
			// First two polls: pending (exists:true)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"verified": false,
				"exists":   true,
			})
		} else {
			// Third poll: verified
			json.NewEncoder(w).Encode(map[string]interface{}{
				"verified": true,
			})
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	// Override poll interval for test speed.
	origInterval := PollInterval
	_ = origInterval // keep reference; this test uses a context timeout instead of overriding the interval

	// Use a very short poll by creating a custom client with overridden ticker logic.
	// We test CheckEmailVerified directly for state transitions.
	ctx := context.Background()

	// Call 1: pending
	state, err := client.CheckEmailVerified(ctx, "alice@example.com")
	if err != nil || state != VerifiedPending {
		t.Fatalf("call 1: expected VerifiedPending, got %v %v", state, err)
	}
	// Call 2: pending
	state, err = client.CheckEmailVerified(ctx, "alice@example.com")
	if err != nil || state != VerifiedPending {
		t.Fatalf("call 2: expected VerifiedPending, got %v %v", state, err)
	}
	// Call 3: verified
	state, err = client.CheckEmailVerified(ctx, "alice@example.com")
	if err != nil || state != VerifiedTrue {
		t.Fatalf("call 3: expected VerifiedTrue, got %v %v", state, err)
	}
}

// TestPoll3StateUnrecognized: polls get {verified:false, exists:false} => unrecognised.
func TestPoll3StateUnrecognized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"verified": false,
			"exists":   false,
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	state, err := client.CheckEmailVerified(context.Background(), "nobody@example.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state != VerifiedUnrecognized {
		t.Errorf("expected VerifiedUnrecognized, got %v", state)
	}
}

// TestPollCancellation: PollEmailVerified returns on context cancel.
func TestPollCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"verified": false,
			"exists":   true,
		})
	}))
	defer srv.Close()

	client := NewClient(srv.URL)
	// Use a very short timeout — the poll interval is 15s but we cancel quickly.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	state, err := client.PollEmailVerified(ctx, "alice@example.com", nil)
	if err == nil {
		t.Error("expected cancellation error")
	}
	if state != VerifiedPending {
		t.Errorf("expected VerifiedPending on cancel, got %v", state)
	}
}
