package command

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"unicode/utf8"

	"github.com/urfave/cli/v2"
	"golang.org/x/term"
)

// secretSpec describes one secret the tool asks for and the three ways it can
// be given: standard input when its switch is set, an environment variable,
// or a prompt that does not echo.
type secretSpec struct {
	stdinSwitch  string
	env          string
	prompt       string
	nothingGiven string
	// notPlainText is printed when the line from standard input is not
	// plain text (see readFirstLine).
	notPlainText string
	// trimTrailingBlanks removes trailing spaces and tabs from a line read
	// from standard input (a Windows `echo <secret> | xns ...` adds a space
	// before the line end). Passwords keep every space.
	trimTrailingBlanks bool
}

var (
	secretKeySpec = secretSpec{
		stdinSwitch:        "secret-key-stdin",
		env:                "AWS_SECRET_ACCESS_KEY",
		prompt:             "Secret key: ",
		nothingGiven:       "No secret key given: pipe it in with --secret-key-stdin, set AWS_SECRET_ACCESS_KEY, or run in a terminal to be asked for it.",
		notPlainText:       "The secret key from standard input is not plain text: save it as UTF-8 on one line.",
		trimTrailingBlanks: true,
	}
	museTokenSpec = secretSpec{
		stdinSwitch:        "muse-token-stdin",
		env:                "XNS_MUSE_TOKEN",
		prompt:             "Muse token: ",
		nothingGiven:       "No Muse token given: pipe it in with --muse-token-stdin, set XNS_MUSE_TOKEN, or run in a terminal to be asked for it.",
		notPlainText:       "The Muse token from standard input is not plain text: save it as UTF-8 on one line.",
		trimTrailingBlanks: true,
	}
	passwordSpec = secretSpec{
		stdinSwitch:  "password-stdin",
		env:          "XNS_PASSWORD",
		prompt:       "Password: ",
		nothingGiven: "No password given: pipe it in with --password-stdin, set XNS_PASSWORD, or run in a terminal to be asked for it.",
		// DECISION: the not-plain-text sentence names the secret and says
		// how to save the file; it never shows what was read.
		notPlainText: "The password from standard input is not plain text: save it as UTF-8 on one line.",
	}
)

const (
	passwordRepeatPrompt = "Repeat password: "
	passwordMismatch     = "The passwords do not match."
)

// oldSecretOptions are the options that took a secret on the command line.
// They stay defined (hidden) for one release so that using one prints how to
// give the secret now, instead of an unknown-option error.
var oldSecretOptions = []struct {
	names    []string
	sentence string
}{
	{
		names:    []string{"secret-key", "secret-key-id"},
		sentence: "--secret-key is no longer accepted: give the secret key with --secret-key-stdin, the AWS_SECRET_ACCESS_KEY variable, or at the prompt.",
	},
	{
		names:    []string{"muse-token", "token"},
		sentence: "--muse-token is no longer accepted: give the token with --muse-token-stdin, the XNS_MUSE_TOKEN variable, or at the prompt.",
	},
	{
		names:    []string{"password"},
		sentence: "--password is no longer accepted: give the password with --password-stdin, the XNS_PASSWORD variable, or at the prompt.",
	},
}

// Terminal access, replaced in tests.
var (
	secretStdin io.Reader = os.Stdin
	promptOut             = func() io.Writer { return os.Stderr }

	stdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
	readNoEcho      = func() ([]byte, error) { return readTerminalLine(os.Stdin) }
	termEchoOff     = func() error { return echoOff(int(os.Stdin.Fd())) }
	termGetState    = func() (*term.State, error) { return term.GetState(int(os.Stdin.Fd())) }
	termRestore     = func(state *term.State) error { return term.Restore(int(os.Stdin.Fd()), state) }
)

// errPromptCanceled is returned when the command is interrupted at a prompt.
// The terminal is already restored and a newline written; the caller exits 1
// without printing anything else.
var errPromptCanceled = errors.New("interrupted at the prompt")

// errPromptNothing is an empty entry, end of input or a read error at a prompt.
var errPromptNothing = errors.New("nothing entered")

// secretUsageError returns an OnUsageError for a command that takes secrets.
// DECISION: it prints one fixed sentence naming the command's help and never
// the parser's text, which quotes the value given (--secret-key-stdin=<value>
// would print the secret).
func secretUsageError(command string) cli.OnUsageErrorFunc {
	return func(*cli.Context, error, bool) error {
		fmt.Fprintf(os.Stderr, "Incorrect Usage. See 'xns %s --help'.\n", command)
		return cli.Exit("", 1)
	}
}

// refuseArguments refuses any positional argument: the flag parser stops at
// the first one, so every option after it would go unchecked. It prints on
// stderr in plain and --json mode alike and returns an exit-1 error.
// DECISION: the sentence gives only the count; an argument may be a secret.
func refuseArguments(c *cli.Context, command string) error {
	if n := c.Args().Len(); n > 0 {
		fmt.Fprintf(os.Stderr, "%s takes no arguments: %d given.\n", command, n)
		return cli.Exit("", 1)
	}
	return nil
}

// refuseOldOptions prints the sentence for the first old secret option that
// was given, whatever its value, and returns an exit-1 error. It prints on
// stderr in plain and --json mode alike. It returns nil when none was given.
func refuseOldOptions(c *cli.Context) error {
	for _, old := range oldSecretOptions {
		for _, name := range old.names {
			if c.IsSet(name) {
				fmt.Fprintln(os.Stderr, old.sentence)
				return cli.Exit("", 1)
			}
		}
	}
	return nil
}

// readSecret returns the secret described by spec, taken from standard input
// when useStdin is set, else from its environment variable when that is not
// empty, else from a no-echo prompt when a terminal is attached. prompted
// reports whether it came from the prompt. When nothing is given the error's
// text is the spec's sentence; errPromptCanceled means the command was
// interrupted at the prompt. The secret itself never appears in an error.
func readSecret(ctx context.Context, useStdin bool, spec secretSpec) (secret string, prompted bool, err error) {
	if useStdin && stdinIsTerminal() {
		// DECISION: with the switch given but standard input a terminal,
		// the line is typed by a person: it is read through the same
		// no-echo prompt (and, for the password, asked twice), never with
		// an echoing line read.
		return readAtPrompt(ctx, spec)
	}
	if useStdin {
		// DECISION: the switch names the only source; an empty first line or
		// no input is nothing given and does not fall through to the
		// variable or the prompt.
		line, plain := readFirstLine(secretStdin, spec.trimTrailingBlanks)
		if !plain {
			return "", false, errors.New(spec.notPlainText)
		}
		if line == "" {
			return "", false, errors.New(spec.nothingGiven)
		}
		return line, false, nil
	}
	if v := os.Getenv(spec.env); v != "" {
		return v, false, nil
	}
	if !stdinIsTerminal() {
		return "", false, errors.New(spec.nothingGiven)
	}
	return readAtPrompt(ctx, spec)
}

// readAtPrompt reads the secret at its no-echo prompt; anything but an entry
// is the spec's sentence, or errPromptCanceled.
func readAtPrompt(ctx context.Context, spec secretSpec) (secret string, prompted bool, err error) {
	s, err := promptNoEcho(ctx, spec.prompt)
	if errors.Is(err, errPromptCanceled) {
		return "", true, err
	}
	if err != nil {
		return "", true, errors.New(spec.nothingGiven)
	}
	return s, true, nil
}

// maxStdinLine caps the first line read from standard input.
// DECISION: 64 KiB, far above any key, token or password.
const maxStdinLine = 64 * 1024

// readFirstLine returns the first line of r with its \r\n or \n removed, one
// leading UTF-8 byte order mark dropped and, when trimBlanks is set, its
// trailing spaces and tabs. plain is false when the line is not plain text:
// it holds NUL, a CR other than the one before the \n, bytes that are not
// UTF-8 (UTF-16 among them), or more than maxStdinLine bytes.
func readFirstLine(r io.Reader, trimBlanks bool) (line string, plain bool) {
	line, err := bufio.NewReader(io.LimitReader(r, maxStdinLine+3+2)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		// A read that fails partway gives nothing, never the part read.
		return "", true
	}
	if strings.HasSuffix(line, "\n") {
		line = strings.TrimSuffix(line, "\n")
		line = strings.TrimSuffix(line, "\r")
	}
	line = strings.TrimPrefix(line, "\xef\xbb\xbf")
	if len(line) > maxStdinLine || strings.ContainsAny(line, "\x00\r") || !utf8.ValidString(line) {
		return "", false
	}
	if trimBlanks {
		line = strings.TrimRight(line, " \t")
	}
	return line, true
}

// maxTerminalLine caps one entry typed at a prompt.
const maxTerminalLine = 64 * 1024

// readTerminalLine reads one line from r a byte at a time, so nothing after
// the line end is consumed, and returns it without its \n or \r\n. End of
// input before the \n is io.EOF, whatever was read. It changes no terminal
// mode.
func readTerminalLine(r io.Reader) ([]byte, error) {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 {
			if b[0] == '\n' {
				return bytes.TrimSuffix(line, []byte("\r")), nil
			}
			line = append(line, b[0])
			if len(line) > maxTerminalLine {
				return nil, errors.New("entry too long")
			}
			continue
		}
		// DECISION: end of input before the line end is nothing given, even
		// after text. On Windows, Go's console reader drops Ctrl-Z and
		// reports end of input, so ab, Ctrl-Z, Enter would otherwise save
		// "ab"; on Unix, a second Ctrl-D after text ends the same way.
		if err == io.EOF {
			return nil, io.EOF
		}
		if err != nil {
			return nil, err
		}
	}
}

// promptNoEcho writes prompt to stderr and reads one entry without echo. The
// read races the command's context: main turns Ctrl-C into a canceled
// context instead of ending the process, so a blocking read alone would hang
// with echo off. Every terminal mode change happens on this goroutine: the
// state is saved and echo turned off before the reader starts, and the saved
// state is restored once when the read ends or the context is canceled.
func promptNoEcho(ctx context.Context, prompt string) (string, error) {
	// A cancel that came before the prompt (Ctrl-C or SIGTERM a moment
	// earlier) ends here, with the terminal untouched.
	if ctx.Err() != nil {
		return "", errPromptCanceled
	}
	var quit chan os.Signal
	if len(quitSignals) > 0 {
		quit = make(chan os.Signal, 1)
		signal.Notify(quit, quitSignals...)
		defer signal.Stop(quit)
	}
	out := promptOut()
	state, err := termGetState()
	if err != nil {
		return "", errPromptNothing
	}
	// DECISION: echo is turned off here, on the calling goroutine, and the
	// reader only reads a line. A reader that switched echo off itself (as
	// term.ReadPassword does) could do so after a cancel had restored the
	// terminal, leaving the shell without echo. When echo cannot be turned
	// off, nothing is read: the secret is never read with echo on.
	if err := termEchoOff(); err != nil {
		termRestore(state) //nolint:errcheck
		return "", errPromptNothing
	}
	fmt.Fprint(out, prompt)

	type result struct {
		entry []byte
		err   error
	}
	done := make(chan result, 1)
	go func() {
		entry, err := readNoEcho()
		done <- result{entry, err}
	}()

	select {
	case <-ctx.Done():
		termRestore(state) //nolint:errcheck
		fmt.Fprintln(out)
		return "", errPromptCanceled
	case <-quit:
		// DECISION: Ctrl-\ at the prompt ends it like Ctrl-C (a nil channel
		// never fires where there is no quit key).
		termRestore(state) //nolint:errcheck
		fmt.Fprintln(out)
		return "", errPromptCanceled
	case r := <-done:
		termRestore(state) //nolint:errcheck
		// The no-echo read swallows the Enter; end the prompt line here.
		fmt.Fprintln(out)
		if r.err != nil || len(r.entry) == 0 {
			return "", errPromptNothing
		}
		// DECISION: an entry holding Ctrl-Z (0x1A), anywhere in it, is
		// nothing given. On Windows, Ctrl-Z then Enter ends input but the
		// no-echo read keeps the byte; a secret never holds it, and refusing
		// keeps a working profile from being overwritten.
		if bytes.IndexByte(r.entry, 0x1a) >= 0 {
			return "", errPromptNothing
		}
		return string(r.entry), nil
	}
}
