package command

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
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
		},
	}
}

func newAuthLoginCommand() *cli.Command {
	return &cli.Command{
		Name:      "login",
		HelpName:  "auth login",
		Usage:     "configure XNS credentials from S3 IAM keys",
		ArgsUsage: " ",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "json",
				Usage: "emit JSON output",
			},
			&cli.StringFlag{
				Name:     "endpoint",
				Usage:    "XNS S3 endpoint URL (e.g. https://s3.xns.tech)",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "access-key",
				Aliases:  []string{"access-key-id"},
				Usage:    "S3 IAM access key ID (from s3gateway admin API)",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "secret-key",
				Aliases:  []string{"secret-key-id"},
				Usage:    "S3 IAM secret access key",
				Required: true,
			},
		},
		Action: runAuthLogin,
	}
}

func runAuthLogin(c *cli.Context) error {
	printJSON := jsonFromContext(c)
	endpoint := c.String("endpoint")
	accessKey := c.String("access-key")
	secretKey := c.String("secret-key")

	// Builder Warning B4: access_key_id must never start tok_ (Muse token misuse).
	if strings.HasPrefix(accessKey, "tok_") {
		return emitAuthResult(printJSON, false,
			"invalid access key: keys starting with tok_ are Muse tokens, not S3 IAM keys — obtain S3 keys from the s3gateway admin API")
	}

	// AC-2: verify TCP reachability within 30s before writing credentials.
	// SF-2: use c.Context so Ctrl-C cancels the dial promptly.
	if err := checkEndpointReachableCtx(c.Context, endpoint, 30*time.Second); err != nil {
		return emitAuthResult(printJSON, false,
			fmt.Sprintf("Cannot reach XNS endpoint at %s — check your endpoint in ~/.xns/credentials.", endpoint))
	}

	// AC-8c: translate unreachable endpoint error (already handled above, but
	// ensure the credential file is not touched on any reachability failure).
	creds := credentials.DefaultCredentials(endpoint, accessKey, secretKey, "", "")
	if err := credentials.Save(creds); err != nil {
		return emitAuthResult(printJSON, false,
			fmt.Sprintf("writing credentials: %v", err))
	}

	return emitAuthResult(printJSON, true, "Credentials written to ~/.xns/credentials.")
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
	// Strip scheme for net.Dial.
	host := endpoint
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	// Strip path
	if idx := strings.Index(host, "/"); idx >= 0 {
		host = host[:idx]
	}
	// Ensure port for net.Dial — default to 443 for https, 80 for http or bare.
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
