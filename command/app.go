package command

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/urfave/cli/v2"

	"gitlab.com/scpcorp/xns-s5cmd/internal/credentials"
	"gitlab.com/scpcorp/xns-s5cmd/log"
	"gitlab.com/scpcorp/xns-s5cmd/log/stat"
	"gitlab.com/scpcorp/xns-s5cmd/parallel"
	"gitlab.com/scpcorp/xns-s5cmd/storage"
)

const (
	defaultWorkerCount = 256
	defaultRetryCount  = 10

	appName = "xns"

	// selectRemovedSentence is printed for every form of the removed select
	// command, directly or as a line of a run file.
	selectRemovedSentence = "XNS storage does not support S3 Select."
)

var app = &cli.App{
	Name:                 appName,
	Usage:                "Blazing fast S3 and local filesystem execution tool",
	EnableBashCompletion: true,
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  "json",
			Usage: "enable JSON formatted output",
		},
		&cli.IntFlag{
			Name:  "numworkers",
			Value: defaultWorkerCount,
			Usage: "number of workers execute operation on each object",
		},
		&cli.IntFlag{
			Name:    "retry-count",
			Aliases: []string{"r"},
			Value:   defaultRetryCount,
			Usage:   "number of times that a request will be retried for failures",
		},
		&cli.StringFlag{
			Name:    "endpoint-url",
			Usage:   "override default S3 host for custom services",
			EnvVars: []string{"S3_ENDPOINT_URL"},
		},
		&cli.BoolFlag{
			Name:  "no-verify-ssl",
			Usage: "disable SSL certificate verification",
		},
		&cli.GenericFlag{
			Name: "log",
			Value: &EnumValue{
				Enum:    []string{"trace", "debug", "info", "error"},
				Default: "info",
			},
			Usage: "log level: (trace, debug, info, error)",
		},
		&cli.BoolFlag{
			Name:  "install-completion",
			Usage: "get completion installation instructions for your shell (only available for bash, pwsh, and zsh)",
		},
		&cli.BoolFlag{
			Name:  "dry-run",
			Usage: "fake run; show what commands will be executed without actually executing them",
		},
		&cli.BoolFlag{
			Name:  "stat",
			Usage: "collect statistics of program execution and display it at the end",
		},
		&cli.BoolFlag{
			Name:  "no-sign-request",
			Usage: "do not sign requests: credentials will not be loaded if --no-sign-request is provided",
		},
		&cli.BoolFlag{
			Name:  "use-list-objects-v1",
			Usage: "use ListObjectsV1 API for services that don't support ListObjectsV2",
		},
		&cli.StringFlag{
			Name:  "profile",
			Usage: "use the specified profile from the credentials file",
		},
		&cli.StringFlag{
			Name:  "credentials-file",
			Usage: "use the specified credentials file instead of the default credentials file",
		},
	},
	Before: func(c *cli.Context) error {
		retryCount := c.Int("retry-count")
		workerCount := c.Int("numworkers")
		printJSON := c.Bool("json")
		logLevel := c.String("log")
		isStat := c.Bool("stat")
		endpointURL := c.String("endpoint-url")

		log.Init(logLevel, printJSON)
		parallel.Init(workerCount)

		if retryCount < 0 {
			err := fmt.Errorf("retry count cannot be a negative value")
			printError(commandFromContext(c), c.Command.Name, err)
			return err
		}
		if c.Bool("no-sign-request") && c.String("profile") != "" {
			err := fmt.Errorf(`"no-sign-request" and "profile" flags cannot be used together`)
			printError(commandFromContext(c), c.Command.Name, err)
			return err
		}
		if c.Bool("no-sign-request") && c.String("credentials-file") != "" {
			err := fmt.Errorf(`"no-sign-request" and "credentials-file" flags cannot be used together`)
			printError(commandFromContext(c), c.Command.Name, err)
			return err
		}

		if isStat {
			stat.InitStat()
		}

		// XNS-native commands (auth, register, mcp) read and write the XNS
		// credentials store directly and need the raw --credentials-file /
		// --profile values — do not consume the flags or inject env for them.
		if !isXNSNativeCommand(c.Args().First()) {
			// Route explicit --credentials-file/--profile through the XNS JSON
			// store when they point at it. Consumed flags are cleared so the
			// AWS INI loader in storage (NewSharedCredentials) never sees them
			// — feeding XNS JSON to the INI parser is beta feedback #1.
			profile, consumed, err := resolveStoreCredentials(
				c.String("credentials-file"), c.String("profile"))
			if err != nil {
				printError(commandFromContext(c), c.Command.Name, err)
				return err
			}
			if consumed {
				os.Setenv("AWS_ACCESS_KEY_ID", profile.AccessKeyID)
				os.Setenv("AWS_SECRET_ACCESS_KEY", profile.SecretAccessKey)
				if endpointURL == "" && profile.Endpoint != "" {
					endpointURL = profile.Endpoint
					c.Set("endpoint-url", profile.Endpoint) //nolint:errcheck
				}
				c.Set("credentials-file", "") //nolint:errcheck
				c.Set("profile", "")          //nolint:errcheck
			} else if c.String("credentials-file") == "" && c.String("profile") == "" {
				// Flagless default: inject ~/.xns/credentials into AWS SDK env
				// vars if not already set. AWS_ACCESS_KEY_ID /
				// AWS_SECRET_ACCESS_KEY take precedence if present.
				if os.Getenv("AWS_ACCESS_KEY_ID") == "" {
					if creds, err := credentials.Load(); err == nil {
						profile := creds.Profiles[creds.ActiveProfile]
						os.Setenv("AWS_ACCESS_KEY_ID", profile.AccessKeyID)
						os.Setenv("AWS_SECRET_ACCESS_KEY", profile.SecretAccessKey)
						if endpointURL == "" && profile.Endpoint != "" {
							endpointURL = profile.Endpoint
							c.Set("endpoint-url", profile.Endpoint) //nolint:errcheck
						}
					}
				}
			}
		}

		if endpointURL != "" {
			if !strings.HasPrefix(endpointURL, "http") {
				err := fmt.Errorf(`bad value for --endpoint-url %v: scheme is missing. Must be of the form http://<hostname>/ or https://<hostname>/`, endpointURL)
				printError(commandFromContext(c), c.Command.Name, err)
				return err
			}
		}

		return nil
	},
	CommandNotFound: func(c *cli.Context, command string) {
		msg := log.ErrorMessage{
			Command: command,
			Err:     "command not found",
		}
		if command == "select" {
			msg.Err = selectRemovedSentence
		}
		log.Error(msg)

		// After callback is not called if app exists with cli.Exit.
		parallel.Close()
		log.Close()
		// The help command (`xns help <name>`) returns normally after this
		// call, which would run After and close the logger a second time.
		// Exit here so every not-found path ends once, with exit code 1.
		cli.OsExiter(1)
	},
	OnUsageError: func(c *cli.Context, err error, isSubcommand bool) error {
		if err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "%s %s\n", "Incorrect Usage:", err.Error())
			_, _ = fmt.Fprintf(os.Stderr, "See 'xns --help' for usage\n")
			return err
		}

		return nil
	},
	Action: func(c *cli.Context) error {
		if c.Bool("install-completion") {
			printAutocompletionInstructions(os.Getenv("SHELL"))
			return nil
		}
		args := c.Args()
		if args.Present() {
			cli.ShowCommandHelp(c, args.First())
			return cli.Exit("", 1)
		}

		return cli.ShowAppHelp(c)
	},
	After: func(c *cli.Context) error {
		if c.Bool("stat") && len(stat.Statistics()) > 0 {
			log.Stat(stat.Statistics())
		}

		parallel.Close()
		log.Close()
		return nil
	},
}

// isXNSNativeCommand reports whether name is a command that operates on the
// XNS credentials store itself (rather than running S3 operations) and must
// therefore see the raw --credentials-file/--profile flag values.
func isXNSNativeCommand(name string) bool {
	switch name {
	case "auth", "register", "mcp":
		return true
	}
	return false
}

// resolveStoreCredentials routes the global --credentials-file/--profile flags
// between the XNS JSON store and the inherited AWS INI loader.
//
// Returns (profile, consumed=true) when the flags resolve to an XNS store
// profile that the caller should inject; (nil, consumed=false) when the flags
// don't concern the XNS store (genuine AWS INI file, or no flags) and the
// inherited s5cmd behavior should proceed untouched. A file that is
// JSON-shaped but unreadable as XNS credentials is a hard error — it must
// never fall through to the INI parser (beta feedback #1: INIParseError).
func resolveStoreCredentials(credFile, profileName string) (*credentials.Profile, bool, error) {
	if credFile != "" {
		if !isJSONShapedFile(credFile) {
			// Missing or non-JSON file: inherited AWS INI path handles it.
			return nil, false, nil
		}
		creds, err := credentials.LoadFrom(credFile)
		if err != nil {
			return nil, false, fmt.Errorf("%s is not a valid XNS credentials file: %w", credFile, err)
		}
		name := profileName
		if name == "" {
			name = creds.ActiveProfile
		}
		p, ok := creds.Profiles[name]
		if !ok {
			return nil, false, fmt.Errorf("profile %q not found in %s", name, credFile)
		}
		return &p, true, nil
	}

	if profileName != "" {
		// --profile alone selects from ~/.xns/credentials when it exists.
		creds, err := credentials.Load()
		if err != nil {
			// No XNS store — fall through to the AWS INI default file.
			return nil, false, nil
		}
		p, ok := creds.Profiles[profileName]
		if !ok {
			return nil, false, fmt.Errorf(
				"profile %q not found in ~/.xns/credentials (pass --credentials-file for an AWS INI profile)",
				profileName)
		}
		return &p, true, nil
	}

	return nil, false, nil
}

// isJSONShapedFile reports whether the file's first non-whitespace byte is
// '{'. Reads at most 512 bytes — the flag value is user-supplied, so an
// unbounded read of an arbitrary path is a self-DoS hazard.
func isJSONShapedFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	for _, b := range buf[:n] {
		switch b {
		case ' ', '\t', '\r', '\n':
			continue
		default:
			return b == '{'
		}
	}
	return false
}

// NewStorageOpts creates storage.Options object from the given context.
func NewStorageOpts(c *cli.Context) storage.Options {
	return storage.Options{
		DryRun:                 c.Bool("dry-run"),
		Endpoint:               c.String("endpoint-url"),
		MaxRetries:             c.Int("retry-count"),
		NoSignRequest:          c.Bool("no-sign-request"),
		NoVerifySSL:            c.Bool("no-verify-ssl"),
		UseListObjectsV1:       c.Bool("use-list-objects-v1"),
		Profile:                c.String("profile"),
		CredentialFile:         c.String("credentials-file"),
		LogLevel:               log.LevelFromString(c.String("log")),
		NoSuchUploadRetryCount: c.Int("no-such-upload-retry-count"),
	}
}

func Commands() []*cli.Command {
	return []*cli.Command{
		NewRegisterCommand(),
		NewAuthCommand(),
		NewMCPCommand(),
		NewListCommand(),
		NewCopyCommand(),
		NewDeleteCommand(),
		NewMoveCommand(),
		NewMakeBucketCommand(),
		NewRemoveBucketCommand(),
		NewSizeCommand(),
		NewCatCommand(),
		NewPipeCommand(),
		NewRunCommand(),
		NewSyncCommand(),
		NewVersionCommand(),
		NewBucketVersionCommand(),
		NewPresignCommand(),
		NewHeadCommand(),
	}
}

func AppCommand(name string) *cli.Command {
	for _, c := range Commands() {
		if c.HasName(name) {
			return c
		}
	}

	return nil
}

// Main is the entrypoint function to run given commands.
func Main(ctx context.Context, args []string) error {
	app.Commands = Commands()

	return app.RunContext(ctx, args)
}
