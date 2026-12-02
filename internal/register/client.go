// Package register provides an HTTP client for the XNS account registration API.
// Endpoints consumed:
//   - POST /api/auth/register
//   - GET  /api/auth/email-verified?email=<email>
//
// Poll cadence: every 15s (at most 180 requests an hour).
package register

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// PollInterval is the cadence for email-verified polling (15s = ≤180/hr).
// A variable so tests can poll faster; nothing else changes it.
var PollInterval = 15 * time.Second

// Client is an HTTP client for the XNS registration API.
type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

// NewClient returns a Client targeting baseURL (e.g. "https://console.xns.tech").
func NewClient(baseURL string) *Client {
	return &Client{
		BaseURL: baseURL,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// RegisterRequest is the payload for POST /api/auth/register.
type RegisterRequest struct {
	Email     string `json:"email"`
	Password  string `json:"password"`
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
}

// RegisterResponse is the response from POST /api/auth/register.
type RegisterResponse struct {
	Success bool   `json:"success"`
	UserID  string `json:"userId,omitempty"`
	Message string `json:"message,omitempty"`
}

// VerifiedState is the 3-state result from GET /api/auth/email-verified.
type VerifiedState int

const (
	VerifiedTrue         VerifiedState = iota // {verified:true}
	VerifiedPending                           // {verified:false, exists:true}
	VerifiedUnrecognized                      // {verified:false, exists:false}
)

// Register calls POST /api/auth/register. Returns the response or an error.
// HTTP 201 success is returned as a nil error. HTTP 409/422/429 returns the
// server message as an error.
func (c *Client) Register(ctx context.Context, req RegisterRequest) (*RegisterResponse, int, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, 0, fmt.Errorf("marshalling register request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.BaseURL+"/api/auth/register", bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("building register request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return nil, 0, fmt.Errorf("calling register endpoint: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("reading register response: %w", err)
	}

	var result RegisterResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("parsing register response: %w", err)
	}

	if resp.StatusCode == http.StatusCreated {
		return &result, resp.StatusCode, nil
	}

	// 409 Conflict, 422 Unprocessable, 429 Rate-limit, etc.
	msg := result.Message
	if msg == "" {
		msg = fmt.Sprintf("registration failed (HTTP %d)", resp.StatusCode)
	}
	return &result, resp.StatusCode, errors.New(msg)
}

// CheckEmailVerified calls GET /api/auth/email-verified?email=<email> once
// and returns the 3-state result.
func (c *Client) CheckEmailVerified(ctx context.Context, email string) (VerifiedState, error) {
	endpoint := c.BaseURL + "/api/auth/email-verified?email=" + url.QueryEscape(email)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return VerifiedUnrecognized, fmt.Errorf("building email-verified request: %w", err)
	}

	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return VerifiedUnrecognized, fmt.Errorf("calling email-verified endpoint: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return VerifiedUnrecognized, fmt.Errorf("reading email-verified response: %w", err)
	}

	var result struct {
		Verified bool `json:"verified"`
		Exists   bool `json:"exists"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return VerifiedUnrecognized, fmt.Errorf("parsing email-verified response: %w", err)
	}

	switch {
	case result.Verified:
		return VerifiedTrue, nil
	case result.Exists:
		return VerifiedPending, nil
	default:
		return VerifiedUnrecognized, nil
	}
}

// PollEmailVerified polls GET /api/auth/email-verified every PollInterval until
// verified or ctx is canceled. The progress callback is called after each poll
// (including VerifiedPending). The done channel signals VerifiedTrue. Returns
// VerifiedUnrecognized + error if the email is not found.
func (c *Client) PollEmailVerified(ctx context.Context, email string, onProgress func()) (VerifiedState, error) {
	ticker := time.NewTicker(PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return VerifiedPending, fmt.Errorf("polling canceled: %w", ctx.Err())
		case <-ticker.C:
			state, err := c.CheckEmailVerified(ctx, email)
			if err != nil {
				return state, err
			}
			switch state {
			case VerifiedTrue:
				return VerifiedTrue, nil
			case VerifiedPending:
				if onProgress != nil {
					onProgress()
				}
				// continue polling
			case VerifiedUnrecognized:
				return VerifiedUnrecognized, nil
			}
		}
	}
}
