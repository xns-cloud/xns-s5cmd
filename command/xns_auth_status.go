package command

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/sts"
	"github.com/urfave/cli/v2"

	xnscreds "gitlab.com/scpcorp/xns-s5cmd/internal/credentials"
)

// statusResult is the --json output shape for xns auth status / xns auth whoami.
type statusResult struct {
	Success  bool   `json:"success"`
	UserID   string `json:"user_id,omitempty"`
	Account  string `json:"account,omitempty"`
	ARN      string `json:"arn,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	Error    string `json:"error,omitempty"`
}

// statusFlags are shared by auth status and its whoami alias.
func statusFlags() []cli.Flag {
	return []cli.Flag{
		&cli.BoolFlag{
			Name:  "json",
			Usage: "emit JSON output",
		},
		&cli.StringFlag{
			Name:  "profile",
			Usage: "check this profile instead of the active one",
		},
		&cli.StringFlag{
			Name:  "credentials-file",
			Usage: "read credentials from this file instead of ~/.xns/credentials",
		},
	}
}

// newAuthStatusCommand returns the `xns auth status` subcommand (W2-AC3).
func newAuthStatusCommand() *cli.Command {
	return &cli.Command{
		Name:      "status",
		HelpName:  "auth status",
		Usage:     "show current IAM identity and configured endpoint",
		ArgsUsage: " ",
		Flags:     statusFlags(),
		Action:    runAuthStatus,
	}
}

// newAuthWhoamiCommand returns `xns auth whoami` as an alias for auth status.
func newAuthWhoamiCommand() *cli.Command {
	return &cli.Command{
		Name:      "whoami",
		HelpName:  "auth whoami",
		Usage:     "alias for auth status — show current IAM identity and configured endpoint",
		ArgsUsage: " ",
		Flags:     statusFlags(),
		Action:    runAuthStatus,
	}
}

// runAuthStatus implements the auth status / whoami action.
// Credential precedence follows app.go:127-135: AWS env vars (set by Before
// hook from ~/.xns/credentials) take priority; we also read the stored
// endpoint from ~/.xns/credentials for display.
func runAuthStatus(c *cli.Context) error {
	printJSON := jsonFromContext(c)

	// Resolve the endpoint to use for the STS call. Honor the credential
	// precedence: if the AWS env vars are already set (by app.go Before hook),
	// the endpoint-url flag carries the configured endpoint. Fall back to
	// reading ~/.xns/credentials directly.
	endpoint := c.String("endpoint-url")
	if endpoint == "" {
		// Walk up the lineage to find --endpoint-url set by app.go Before hook.
		for _, ctx := range c.Lineage() {
			if ep := ctx.String("endpoint-url"); ep != "" {
				endpoint = ep
				break
			}
		}
	}

	// Resolve the store profile once, honoring --credentials-file/--profile
	// in either flag position. An explicit flag that fails to resolve is a
	// HARD error — silently falling back to ambient AWS env credentials would
	// verify and report the wrong identity as if it were the requested profile.
	flagsExplicit := stringFromContext(c, "credentials-file") != "" ||
		stringFromContext(c, "profile") != ""
	storeProfile, storeErr := loadStatusProfile(c)
	if flagsExplicit && storeErr != nil {
		return emitStatusResult(printJSON, statusResult{Error: storeErr.Error()})
	}

	// If we still have no endpoint, fall back to the store profile's.
	var storedEndpoint string
	if endpoint == "" {
		if storeErr == nil {
			storedEndpoint = storeProfile.Endpoint
			endpoint = storeProfile.Endpoint
		}
	} else {
		storedEndpoint = endpoint
	}

	if endpoint == "" {
		return emitStatusResult(printJSON, statusResult{
			Error: "no XNS credentials configured — run `xns auth login` first",
		})
	}

	// Derive the STS endpoint from the S3 endpoint.
	// The S3 gateway serves STS on the same host:port under the STS path.
	stsEndpoint := endpoint

	// Credential precedence: explicit --credentials-file/--profile flags win
	// over ambient AWS env vars; otherwise env vars win over the default
	// ~/.xns/credentials file (matching the S3 commands' Before-hook order).
	awsCreds := credentials.NewEnvCredentials()
	if v, _ := awsCreds.Get(); v.AccessKeyID == "" || flagsExplicit {
		if storeErr == nil {
			awsCreds = credentials.NewStaticCredentials(
				storeProfile.AccessKeyID, storeProfile.SecretAccessKey, "")
		}
	}

	sess, err := session.NewSession(&aws.Config{
		Credentials:      awsCreds,
		Endpoint:         aws.String(stsEndpoint),
		Region:           aws.String("us-east-1"),
		DisableSSL:       aws.Bool(strings.HasPrefix(stsEndpoint, "http://")),
		S3ForcePathStyle: aws.Bool(true),
	})
	if err != nil {
		return emitStatusResult(printJSON, statusResult{
			Error: "failed to configure S3 session — check your credentials",
		})
	}

	stsClient := sts.New(sess)
	identity, err := callGetCallerIdentity(c.Context, stsClient)
	if err != nil {
		return emitStatusResult(printJSON, statusResult{
			Error: humanizeSTSError(err),
		})
	}

	// Display the endpoint hostname only (not the full URL with port/path) —
	// W2-AC3a: show the configured endpoint hostname, no config-file digging.
	endpointHost := endpointHostname(storedEndpoint)

	if printJSON {
		return emitStatusResult(printJSON, statusResult{
			Success:  true,
			UserID:   aws.StringValue(identity.UserId),
			Account:  aws.StringValue(identity.Account),
			ARN:      aws.StringValue(identity.Arn),
			Endpoint: endpointHost,
		})
	}

	fmt.Printf("UserID:   %s\n", aws.StringValue(identity.UserId))
	fmt.Printf("Account:  %s\n", aws.StringValue(identity.Account))
	fmt.Printf("ARN:      %s\n", aws.StringValue(identity.Arn))
	fmt.Printf("Endpoint: %s\n", endpointHost)
	return nil
}

// loadStatusProfile loads the store profile selected by --credentials-file /
// --profile (either flag position), defaulting to the active profile of
// ~/.xns/credentials.
func loadStatusProfile(c *cli.Context) (*xnscreds.Profile, error) {
	var (
		creds *xnscreds.Credentials
		err   error
	)
	if path := stringFromContext(c, "credentials-file"); path != "" {
		creds, err = xnscreds.LoadFrom(path)
	} else {
		creds, err = xnscreds.Load()
	}
	if err != nil {
		return nil, err
	}

	name := stringFromContext(c, "profile")
	if name == "" {
		return creds.GetActiveProfile()
	}
	p, ok := creds.Profiles[name]
	if !ok {
		return nil, fmt.Errorf("profile %q not found in credentials file", name)
	}
	return &p, nil
}

// callGetCallerIdentity calls STS GetCallerIdentity and returns the output.
// Separated for testability.
func callGetCallerIdentity(ctx context.Context, stsClient *sts.STS) (*sts.GetCallerIdentityOutput, error) {
	return stsClient.GetCallerIdentityWithContext(ctx, &sts.GetCallerIdentityInput{})
}

// humanizeSTSError converts raw AWS/HTTP errors into user-readable messages.
// W2-AC3b / RISK-1 / R3: no HTTP status codes, no stack traces in output.
func humanizeSTSError(err error) string {
	if err == nil {
		return ""
	}

	// RISK-1: GetCallerIdentity 404 = stsStore gate not configured.
	if awsErr, ok := err.(awserr.RequestFailure); ok {
		if awsErr.StatusCode() == 404 {
			return "S3 gateway identity endpoint not available — ensure credentials database is configured"
		}
		if awsErr.StatusCode() == 403 || awsErr.Code() == "InvalidClientTokenId" ||
			awsErr.Code() == "AccessDenied" || awsErr.Code() == "AuthFailure" {
			return "invalid credentials — verify your access key and secret key with `xns auth login`"
		}
		if awsErr.StatusCode() == 503 || awsErr.StatusCode() == 502 {
			return "S3 gateway is unavailable — check that your Relayer is running"
		}
		// All other HTTP errors: surface code only, no status integer or stack.
		return fmt.Sprintf("S3 gateway error: %s", awsErr.Code())
	}

	// Network/dial errors — check for "no such host", "connection refused" etc.
	msg := err.Error()
	if strings.Contains(msg, "no such host") || strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "dial ") || strings.Contains(msg, "i/o timeout") {
		return "cannot reach S3 gateway — check your endpoint with `xns auth login`"
	}

	// Generic fallback — strip any raw HTTP codes or stack-trace-like content.
	return "authentication check failed — verify credentials and endpoint with `xns auth login`"
}

// endpointHostname extracts the hostname from a URL, falling back to the raw
// string if parsing fails. Used for W2-AC3a display (hostname only, no port/scheme).
func endpointHostname(endpoint string) string {
	if endpoint == "" {
		return ""
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return endpoint
	}
	host := u.Hostname() // strips port
	return host
}

func emitStatusResult(printJSON bool, result statusResult) error {
	if printJSON {
		data, _ := json.Marshal(result)
		fmt.Println(string(data))
	} else {
		if result.Success {
			// Already printed inline in runAuthStatus
		} else {
			fmt.Fprintln(os.Stderr, result.Error)
		}
	}
	if !result.Success {
		return cli.Exit("", 1)
	}
	return nil
}
