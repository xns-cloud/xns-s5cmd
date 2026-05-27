package command

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/urfave/cli/v2"

	"gitlab.com/scpcorp/xns-s5cmd/internal/credentials"
	"gitlab.com/scpcorp/xns-s5cmd/internal/register"
)

// registerResult is the --json output shape for xns register.
type registerResult struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

// NewRegisterCommand returns the `xns register` command (AC-3/AC-4/AC-5).
func NewRegisterCommand() *cli.Command {
	return &cli.Command{
		Name:      "register",
		HelpName:  "register",
		Usage:     "create a new XNS account and configure credentials",
		ArgsUsage: " ",
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "json",
				Usage: "emit JSON output",
			},
			&cli.StringFlag{
				Name:     "endpoint",
				Usage:    "XNS Console endpoint (e.g. https://console.xns.tech)",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "email",
				Usage:    "account email address",
				Required: true,
			},
			&cli.StringFlag{
				Name:     "password",
				Usage:    "account password",
				Required: true,
			},
			&cli.StringFlag{
				Name:  "first-name",
				Usage: "first name",
			},
			&cli.StringFlag{
				Name:  "last-name",
				Usage: "last name",
			},
		},
		Action: runRegister,
	}
}

func runRegister(c *cli.Context) error {
	printJSON := jsonFromContext(c)
	endpoint := c.String("endpoint")
	email := c.String("email")
	password := c.String("password")
	firstName := c.String("first-name")
	lastName := c.String("last-name")

	client := register.NewClient(endpoint)

	// Step 1: call POST /api/auth/register
	_, _, err := client.Register(c.Context, register.RegisterRequest{
		Email:     email,
		Password:  password,
		FirstName: firstName,
		LastName:  lastName,
	})
	if err != nil {
		return emitRegisterResult(printJSON, false, "", err.Error())
	}

	// AC-3: before polling, print the three announcement components.
	if !printJSON {
		fmt.Printf("Verification email sent to: %s\n", email)
		fmt.Println("Click the verification link in your email to continue.")
		fmt.Println("Automation resumes after verification.")
		fmt.Println()
	}

	// Step 2: poll GET /api/auth/email-verified
	progress := func() {
		if !printJSON {
			fmt.Printf("Waiting for email verification at %s...\n", email)
		}
	}

	state, err := client.PollEmailVerified(c.Context, email, progress)
	if err != nil {
		return emitRegisterResult(printJSON, false, "", fmt.Sprintf("polling failed: %v", err))
	}

	switch state {
	case register.VerifiedTrue:
		// AC-4: write credentials and report success.
		// SF-1: Endpoint here is the Console URL, not the S3 endpoint.
		// Leave S3 endpoint blank — user must run `xns auth login` to configure it.
		creds := credentials.DefaultCredentials(
			"", "", "", "", "",
		)
		if saveErr := credentials.Save(creds); saveErr != nil {
			return emitRegisterResult(printJSON, false, "", fmt.Sprintf("writing credentials: %v", saveErr))
		}
		return emitRegisterResult(printJSON, true,
			"Account ready. Credentials written to ~/.xns/credentials.", "")

	case register.VerifiedPending:
		// Should not reach here (only returned on cancellation).
		return emitRegisterResult(printJSON, false, "", "verification polling interrupted")

	case register.VerifiedUnrecognised:
		// AC-4: exit non-zero naming the email as unrecognised.
		msg := fmt.Sprintf("email %q is not recognised — check for a typo (this is not a pending verification)", email)
		return emitRegisterResult(printJSON, false, "", msg)
	}

	return nil
}

func emitRegisterResult(printJSON bool, success bool, message, errMsg string) error {
	if printJSON {
		result := registerResult{Success: success, Message: message, Error: errMsg}
		data, _ := json.Marshal(result)
		fmt.Println(string(data))
	} else {
		if success {
			fmt.Println(message)
		} else {
			fmt.Fprintln(os.Stderr, errMsg)
		}
	}
	if !success {
		return cli.Exit("", 1)
	}
	return nil
}
