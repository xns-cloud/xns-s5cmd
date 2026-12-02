package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/urfave/cli/v2"

	"gitlab.com/scpcorp/xns-s5cmd/internal/credentials"
	"gitlab.com/scpcorp/xns-s5cmd/internal/register"
)

// registerDoneMessage is printed once the account is created.
const registerDoneMessage = "Account created. No keys were saved. To get keys, open your Relayer dashboard, " +
	"go to Identity & Access, Users, Create User, then run: " +
	"xns auth login --endpoint <your Relayer address> --access-key <your access key>"

// registerDescription is the help text of `xns register`. It never shows a
// password typed into a command.
const registerDescription = `The account password is taken from the first of:
   - standard input, with --password-stdin (first line only; spaces are kept)
   - the XNS_PASSWORD variable, when set and not empty
   - a prompt on the terminal, asked twice, without echo

   > xns register --endpoint https://console.xns.tech --email you@example.com
   > printf '%s\n' "$XNS_NEW_PASSWORD" | xns register --endpoint https://console.xns.tech --email you@example.com --password-stdin

Once the email is confirmed, the done message prints the next step: get keys from your
Relayer dashboard (Identity & Access, Users, Create User) and run xns auth login.`

// registerResult is the --json output shape for xns register.
type registerResult struct {
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// NewRegisterCommand returns the `xns register` command (AC-3/AC-4/AC-5).
func NewRegisterCommand() *cli.Command {
	return &cli.Command{
		Name:         "register",
		HelpName:     "register",
		Usage:        "create a new XNS account and configure credentials",
		ArgsUsage:    " ",
		Description:  registerDescription,
		OnUsageError: secretUsageError("register"),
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
			&cli.BoolFlag{
				Name:  "password-stdin",
				Usage: "read the account password from the first line of standard input",
			},
			// Old password option: hidden and refused for one release, so
			// that using it prints how to give the password now.
			&cli.StringFlag{
				Name:   "password",
				Hidden: true,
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
	if err := refuseArguments(c, "register"); err != nil {
		return err
	}
	if err := refuseOldOptions(c); err != nil {
		return err
	}
	printJSON := jsonFromContext(c)
	endpoint := c.String("endpoint")
	email := c.String("email")
	firstName := c.String("first-name")
	lastName := c.String("last-name")

	password, prompted, err := readSecret(c.Context, c.Bool("password-stdin"), passwordSpec)
	if errors.Is(err, errPromptCanceled) {
		return cli.Exit("", 1)
	}
	if err != nil {
		return emitRegisterResult(printJSON, false, "", err.Error())
	}
	if prompted {
		repeat, err := promptNoEcho(c.Context, passwordRepeatPrompt)
		if errors.Is(err, errPromptCanceled) {
			return cli.Exit("", 1)
		}
		// DECISION: an empty, ended or failed repeat entry is nothing given,
		// like the first entry.
		if err != nil {
			return emitRegisterResult(printJSON, false, "", passwordSpec.nothingGiven)
		}
		if repeat != password {
			return emitRegisterResult(printJSON, false, "", passwordMismatch)
		}
	}

	client := register.NewClient(endpoint)

	// Step 1: call POST /api/auth/register
	_, _, err = client.Register(c.Context, register.RegisterRequest{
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
		path, err := credentials.DefaultFilePath()
		if err != nil {
			return emitRegisterResult(printJSON, false, "", fmt.Sprintf("writing credentials: %v", err))
		}
		return finishRegister(printJSON, path)

	case register.VerifiedPending:
		// Should not reach here (only returned on cancellation).
		return emitRegisterResult(printJSON, false, "", "verification polling interrupted")

	case register.VerifiedUnrecognized:
		// Exit non-zero naming the email as unrecognized.
		msg := fmt.Sprintf("email %q is not recognized — check for a typo (this is not a pending verification)", email)
		return emitRegisterResult(printJSON, false, "", msg)
	}

	return nil
}

// finishRegister makes sure the credentials file at path has a default
// profile once the email is confirmed, and reports the result. It saves no
// keys and never changes a profile that is already there.
func finishRegister(printJSON bool, path string) error {
	warning, err := credentials.EnsureDefaultProfileAt(path)
	if err != nil {
		return emitRegisterResult(printJSON, false, "", fmt.Sprintf("writing credentials: %v", err))
	}
	return emitRegisterResultWarning(printJSON, true, registerDoneMessage, "", warning)
}

func emitRegisterResult(printJSON bool, success bool, message, errMsg string) error {
	return emitRegisterResultWarning(printJSON, success, message, errMsg, "")
}

// emitRegisterResultWarning is emitRegisterResult with the save's warning: a
// non-empty warning goes to stderr as one line in both modes and into the
// JSON result.
func emitRegisterResultWarning(printJSON bool, success bool, message, errMsg, warning string) error {
	if warning != "" {
		fmt.Fprintln(os.Stderr, warning)
	}
	if printJSON {
		result := registerResult{Success: success, Message: message, Error: errMsg, Warning: warning}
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
