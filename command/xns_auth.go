package command

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v2"

	"gitlab.com/scpcorp/xns-s5cmd/internal/credentials"
)

// authResult is the --json output shape for xns auth login.
type authResult struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// NewAuthCommand returns the `xns auth` top-level command (AC-1/AC-2).
func NewAuthCommand() *cli.Command {
	return &cli.Command{
		Name:      "auth",
		HelpName:  "auth",
		Usage:     "manage XNS authentication",
		ArgsUsage: " ",
		Subcommands: []*cli.Command{
			newAuthLoginCommand(),
			newAuthStatusCommand(),
			newAuthWhoamiCommand(),
		},
	}
}

func newAuthLoginCommand() *cli.Command {
	return &cli.Command{
		Name:      "login",
		HelpName:  "auth login",
		Usage:     "configure XNS credentials",
		ArgsUsage: " ",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "json",
				Usage: "emit JSON output",
			},
			&cli.StringFlag{
				Name:  "endpoint",
				Usage: "Relayer UI URL for --muse-token (e.g. http://localhost:8888) or S3 URL for --access-key (e.g. http://localhost:9000)",
			},
			&cli.StringFlag{
				Name:    "muse-token",
				Aliases: []string{"token"},
				Usage:   "Muse/Keycloak token — fetches S3 IAM keys from Relayer automatically",
			},
			&cli.StringFlag{
				Name:  "cost-center-id",
				Usage: "cost center ID (installation_id from claim — optional, used with --muse-token)",
			},
			&cli.StringFlag{
				Name:    "access-key",
				Aliases: []string{"access-key-id"},
				Usage:   "S3 IAM access key ID (manual — from s3gateway admin API)",
			},
			&cli.StringFlag{
				Name:    "secret-key",
				Aliases: []string{"secret-key-id"},
				Usage:   "S3 IAM secret access key (manual)",
			},
		},
		Action: runAuthLogin,
	}
}

func runAuthLogin(c *cli.Context) error {
	printJSON := jsonFromContext(c)
	museToken := c.String("muse-token")
	endpoint := c.String("endpoint")

	if museToken != "" {
		return runMuseTokenLogin(c.Context, printJSON, endpoint, museToken, c.String("cost-center-id"))
	}

	// Manual Branch B: --access-key + --secret-key + --endpoint all required.
	accessKey := c.String("access-key")
	secretKey := c.String("secret-key")

	if accessKey == "" || secretKey == "" || endpoint == "" {
		return emitAuthResult(printJSON, false,
			"provide either --muse-token or all of --endpoint, --access-key, --secret-key")
	}

	// Builder Warning B4: access_key_id must never start tok_ (Muse token misuse).
	if strings.HasPrefix(accessKey, "tok_") {
		return emitAuthResult(printJSON, false,
			"invalid access key: keys starting with tok_ are Muse tokens, not S3 IAM keys")
	}

	// RISK-5: normalize before reachability check — hostname-only input must reach
	// the gateway on its default S3 port (:9000). normalizeEndpointPort adds the
	// scheme and port when absent so the TCP dial targets the correct address.
	endpoint = normalizeEndpointPort(endpoint)

	// AC-2: verify TCP reachability within 30s before writing credentials.
	if err := checkEndpointReachableCtx(c.Context, endpoint, 30*time.Second); err != nil {
		return emitAuthResult(printJSON, false,
			fmt.Sprintf("Cannot reach XNS endpoint at %s — check your endpoint in ~/.xns/credentials.", endpoint))
	}

	creds := credentials.DefaultCredentials(endpoint, accessKey, secretKey, "", "")
	if err := credentials.Save(creds); err != nil {
		return emitAuthResult(printJSON, false,
			fmt.Sprintf("writing credentials: %v", err))
	}

	return emitAuthResult(printJSON, true, "Credentials written to ~/.xns/credentials.")
}

// runMuseTokenLogin exchanges a Muse/Keycloak token for S3 IAM credentials
// via the Relayer UI MC proxy (POST /api/v1/mc/user), then writes
// ~/.xns/credentials. The S3 endpoint is derived from the Relayer UI URL
// (same host, port 9000).
func runMuseTokenLogin(ctx context.Context, printJSON bool, uiEndpoint, museToken, costCenterID string) error {
	if uiEndpoint == "" {
		uiEndpoint = "http://localhost:8888"
	}

	ak, sk, err := fetchCredsFromRelayer(ctx, uiEndpoint, museToken)
	if err != nil {
		return emitAuthResult(printJSON, false, err.Error())
	}

	s3Endpoint := deriveS3Endpoint(uiEndpoint)

	creds := credentials.DefaultCredentials(s3Endpoint, ak, sk, costCenterID, museToken)
	if err := credentials.Save(creds); err != nil {
		return emitAuthResult(printJSON, false,
			fmt.Sprintf("writing credentials: %v", err))
	}

	return emitAuthResult(printJSON, true, "Credentials written to ~/.xns/credentials.")
}

// fetchCredsFromRelayer calls POST <uiEndpoint>/api/v1/mc/user with the
// provided Muse token and returns the IAM access/secret key pair.
func fetchCredsFromRelayer(ctx context.Context, uiEndpoint, museToken string) (string, string, error) {
	body, _ := json.Marshal(map[string]string{"user": "xns-cli"})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		uiEndpoint+"/api/v1/mc/user", bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("keycloaktoken", museToken)

	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", "", fmt.Errorf("cannot reach Relayer at %s: %w", uiEndpoint, err)
	}
	defer resp.Body.Close()

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", "", fmt.Errorf("parsing Relayer response: %w", err)
	}

	ak := stringField(result, "access_key", "AccessKey")
	sk := stringField(result, "secret_key", "SecretKey")

	if ak == "" || sk == "" {
		msg := stringField(result, "message", "Message", "error", "Error")
		if msg == "" {
			msg = "no credentials in response"
		}
		// User may already exist — surface a helpful message.
		return "", "", fmt.Errorf("Relayer: %s — if credentials already exist, use --access-key/--secret-key to reconfigure", msg)
	}
	return ak, sk, nil
}

// deriveS3Endpoint returns the S3 gateway URL from the Relayer UI URL.
// Convention: UI runs on port 8888, S3 gateway on port 9000, same host.
func deriveS3Endpoint(uiEndpoint string) string {
	u, err := url.Parse(uiEndpoint)
	if err != nil || u.Host == "" {
		return uiEndpoint
	}
	host, _, err := net.SplitHostPort(u.Host)
	if err != nil {
		host = u.Host
	}
	u.Host = net.JoinHostPort(host, "9000")
	return u.String()
}

// normalizeEndpointPort ensures endpoint has a scheme and the S3 gateway port
// (:9000). Operator may supply a bare hostname (e.g. "relayer.example.com");
// this function produces "http://relayer.example.com:9000" so that both the TCP
// reachability check and credential storage target the correct address (RISK-5,
// W2-AC1). PORT DEFAULT IS :9000 — the S3 gateway port (RISK-2).
//
// Rules:
//   - No scheme → add "http://" and ":9000".
//   - Has scheme, no port → add ":9000".
//   - Has scheme and port → leave unchanged.
func normalizeEndpointPort(endpoint string) string {
	if endpoint == "" {
		return endpoint
	}
	// Add scheme if missing so url.Parse works correctly.
	raw := endpoint
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return endpoint
	}
	_, port, splitErr := net.SplitHostPort(u.Host)
	if splitErr != nil || port == "" {
		// No port present — add the default S3 gateway port.
		u.Host = u.Host + ":9000"
	}
	return u.String()
}

// stringField returns the first non-empty string value found under any of
// the given keys in m.
func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

// checkEndpointReachable tries to open a TCP connection to the host extracted
// from endpoint. Returns nil if reachable within timeout.
// Kept for tests; production code uses checkEndpointReachableCtx.
func checkEndpointReachable(endpoint string, timeout time.Duration) error {
	return checkEndpointReachableCtx(context.Background(), endpoint, timeout)
}

// checkEndpointReachableCtx tries to open a TCP connection using ctx so that
// Ctrl-C (context cancellation) interrupts the dial promptly (SF-2).
func checkEndpointReachableCtx(ctx context.Context, endpoint string, timeout time.Duration) error {
	host := endpoint
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	if idx := strings.Index(host, "/"); idx >= 0 {
		host = host[:idx]
	}
	if !strings.Contains(host, ":") {
		if strings.HasPrefix(endpoint, "https://") {
			host = host + ":443"
		} else {
			host = host + ":80"
		}
	}

	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dialCtx, "tcp", host)
	if err != nil {
		return fmt.Errorf("cannot reach %s: %w", host, err)
	}
	conn.Close()
	return nil
}

// jsonFromContext returns true if --json was set at the current subcommand
// level or at any parent context (e.g. `xns --json auth login` or
// `xns auth login --json` both return true).
func jsonFromContext(c *cli.Context) bool {
	for _, ctx := range c.Lineage() {
		if ctx.Bool("json") {
			return true
		}
	}
	return false
}

func emitAuthResult(printJSON bool, success bool, msg string) error {
	if printJSON {
		result := authResult{Success: success}
		if success {
			result.Message = msg
		} else {
			result.Error = msg
		}
		data, _ := json.Marshal(result)
		fmt.Println(string(data))
	} else {
		if success {
			fmt.Println(msg)
		} else {
			fmt.Fprintln(os.Stderr, msg)
		}
	}
	if !success {
		return cli.Exit("", 1)
	}
	return nil
}
