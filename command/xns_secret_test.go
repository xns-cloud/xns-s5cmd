package command

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/urfave/cli/v2"
	"golang.org/x/term"

	"gitlab.com/scpcorp/xns-s5cmd/internal/credentials"
)

const (
	secretKeySentence = "No secret key given: pipe it in with --secret-key-stdin, set AWS_SECRET_ACCESS_KEY, or run in a terminal to be asked for it."
	museTokenSentence = "No Muse token given: pipe it in with --muse-token-stdin, set XNS_MUSE_TOKEN, or run in a terminal to be asked for it."
	passwordSentence  = "No password given: pipe it in with --password-stdin, set XNS_PASSWORD, or run in a terminal to be asked for it."
)

// cmdResult is what one run of the CLI produced.
type cmdResult struct {
	out    string
	errOut string
	code   int
}

// runXNS runs the CLI with args (without the program name) under ctx and
// returns its stdout, stderr and exit code.
func runXNS(t *testing.T, ctx context.Context, args ...string) cmdResult {
	t.Helper()
	old := cli.OsExiter
	cli.OsExiter = func(int) {}
	t.Cleanup(func() { cli.OsExiter = old })

	var err error
	var res cmdResult
	res.errOut = captureStderr(func() {
		res.out = captureStdout(func() {
			err = buildTestApp().RunContext(ctx, append([]string{"xns"}, args...))
		})
	})
	var exitErr cli.ExitCoder
	switch {
	case errors.As(err, &exitErr):
		res.code = exitErr.ExitCode()
	case err != nil:
		res.code = 1
	}
	return res
}

// clearSecretEnv makes the three secret variables empty for the test.
func clearSecretEnv(t *testing.T) {
	t.Helper()
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("XNS_MUSE_TOKEN", "")
	t.Setenv("XNS_PASSWORD", "")
}

// trackingReader is a standard input that records whether it was read.
type trackingReader struct {
	r    io.Reader
	read atomic.Bool
}

func (tr *trackingReader) Read(p []byte) (int, error) {
	tr.read.Store(true)
	return tr.r.Read(p)
}

// setStdin makes standard input hold s for the test.
func setStdin(t *testing.T, s string) *trackingReader {
	t.Helper()
	tr := &trackingReader{r: strings.NewReader(s)}
	old := secretStdin
	secretStdin = tr
	t.Cleanup(func() { secretStdin = old })
	return tr
}

// entry is one answer of the fake no-echo reader.
type entry struct {
	text string
	err  error
}

// fakeTerminal stands in for the terminal: whether standard input is one,
// what each no-echo read returns, and how often the state is restored.
type fakeTerminal struct {
	mu       sync.Mutex
	entries  []entry
	reads    int
	restores int
	restored *term.State
	// state is the terminal state before any prompt; current is what the
	// terminal holds now: turning echo off switches it to echoOff.
	state   *term.State
	echoOff *term.State
	current *term.State
	// block, when set, makes every read after the first blockAfter reads
	// wait until it is closed.
	block      chan struct{}
	blockAfter int
	// readStarted receives once per read, after the prompt was written.
	readStarted chan struct{}
}

func useTerminal(t *testing.T, isTerminal bool, entries ...entry) *fakeTerminal {
	t.Helper()
	ft := &fakeTerminal{entries: entries, state: new(term.State), echoOff: new(term.State), readStarted: make(chan struct{}, 8)}
	ft.current = ft.state
	oldIs, oldRead, oldGet, oldRestore, oldEchoOff := stdinIsTerminal, readNoEcho, termGetState, termRestore, termEchoOff
	stdinIsTerminal = func() bool { return isTerminal }
	readNoEcho = func() ([]byte, error) {
		ft.mu.Lock()
		ft.reads++
		n := ft.reads
		block := ft.block
		if n <= ft.blockAfter {
			block = nil
		}
		ft.mu.Unlock()
		ft.readStarted <- struct{}{}
		if block != nil {
			<-block
			return nil, io.EOF
		}
		if n > len(ft.entries) {
			return nil, io.EOF
		}
		e := ft.entries[n-1]
		return []byte(e.text), e.err
	}
	termGetState = func() (*term.State, error) {
		ft.mu.Lock()
		defer ft.mu.Unlock()
		return ft.current, nil
	}
	termEchoOff = func() error {
		ft.mu.Lock()
		defer ft.mu.Unlock()
		ft.current = ft.echoOff
		return nil
	}
	termRestore = func(s *term.State) error {
		ft.mu.Lock()
		defer ft.mu.Unlock()
		ft.restores++
		ft.restored = s
		ft.current = s
		return nil
	}
	t.Cleanup(func() {
		stdinIsTerminal, readNoEcho, termGetState, termRestore, termEchoOff = oldIs, oldRead, oldGet, oldRestore, oldEchoOff
	})
	return ft
}

func (ft *fakeTerminal) readCount() int {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	return ft.reads
}

// countingServer is an HTTP server that counts every connection opened to it
// (a bare TCP dial included) and every request.
type countingServer struct {
	*httptest.Server
	conns    atomic.Int32
	requests atomic.Int32
}

func newCountingServer(t *testing.T, h http.HandlerFunc) *countingServer {
	t.Helper()
	cs := &countingServer{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.requests.Add(1)
		if h != nil {
			h(w, r)
		}
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			cs.conns.Add(1)
		}
	}
	srv.Start()
	cs.Server = srv
	t.Cleanup(srv.Close)
	return cs
}

// connCount waits briefly so that a dial made just before the command ended
// is counted.
func (cs *countingServer) connCount() int32 {
	time.Sleep(50 * time.Millisecond)
	return cs.conns.Load()
}

// savedProfile reads profile name from the credentials file at path.
func savedProfile(t *testing.T, path, name string) credentials.Profile {
	t.Helper()
	creds, err := credentials.LoadFrom(path)
	if err != nil {
		t.Fatalf("reading saved credentials: %v", err)
	}
	p, ok := creds.Profiles[name]
	if !ok {
		t.Fatalf("profile %q not saved", name)
	}
	return p
}

// checkSecret compares a secret by equality and reports only lengths.
func checkSecret(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got a value of length %d, want the expected value of length %d", what, len(got), len(want))
	}
}

func assertNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("credentials file %s exists after a failed run (stat: %v)", path, err)
	}
}

func TestReadSecretPromptKeepsJSONOnStdout(t *testing.T) {
	clearSecretEnv(t)
	useTerminal(t, true, entry{text: "SK-typed"})
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")

	res := runXNS(t, context.Background(), "--json", "auth", "login",
		"--endpoint", srv.URL, "--access-key", "AK1", "--credentials-file", path)

	if res.code != 0 {
		t.Fatalf("exit %d, stderr %q", res.code, res.errOut)
	}
	if res.errOut != "Secret key: \n" {
		t.Errorf("stderr = %q, want the prompt and a newline", res.errOut)
	}
	var result map[string]any
	if strings.Count(res.out, "\n") != 1 || json.Unmarshal([]byte(res.out), &result) != nil {
		t.Fatalf("stdout is not one JSON line: %q", res.out)
	}
	if v, _ := result["success"].(bool); !v {
		t.Errorf("success = %v, want true", result["success"])
	}
	checkSecret(t, "saved secret", savedProfile(t, path, "default").SecretAccessKey, "SK-typed")
}

func TestReadSecretEmptyVariablePrompts(t *testing.T) {
	clearSecretEnv(t)
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	ft := useTerminal(t, true, entry{text: "SK-typed"})
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")

	res := runXNS(t, context.Background(), "--json", "auth", "login",
		"--endpoint", srv.URL, "--access-key", "AK1", "--credentials-file", path)

	if res.code != 0 {
		t.Fatalf("exit %d, stderr %q", res.code, res.errOut)
	}
	if ft.readCount() != 1 || !strings.Contains(res.errOut, "Secret key: ") {
		t.Errorf("prompt not shown: reads %d, stderr %q", ft.readCount(), res.errOut)
	}
	checkSecret(t, "saved secret", savedProfile(t, path, "default").SecretAccessKey, "SK-typed")
}

func TestReadSecretCtrlCAtPrompt(t *testing.T) {
	clearSecretEnv(t)
	ft := useTerminal(t, true)
	ft.block = make(chan struct{})
	t.Cleanup(func() { close(ft.block) })
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-ft.readStarted
		cancel()
	}()

	start := time.Now()
	done := make(chan cmdResult, 1)
	go func() {
		done <- runXNS(t, ctx, "auth", "login",
			"--endpoint", srv.URL, "--access-key", "AK1", "--credentials-file", path)
	}()
	var res cmdResult
	select {
	case res = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the command did not return after the context was canceled")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("returned after %v, want within 1s", elapsed)
	}
	if res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	ft.mu.Lock()
	restores, restored := ft.restores, ft.restored
	ft.mu.Unlock()
	if restores != 1 || restored != ft.state {
		t.Errorf("terminal restored %d times (same state: %v), want once with the saved state", restores, restored == ft.state)
	}
	if !strings.HasSuffix(res.errOut, "\n") {
		t.Errorf("stderr does not end with a newline: %q", res.errOut)
	}
	assertNoFile(t, path)
	if n := srv.connCount(); n != 0 {
		t.Errorf("listener saw %d connections, want 0", n)
	}
}

func TestReadSecretCtrlCRestoresStateFromBeforeRead(t *testing.T) {
	clearSecretEnv(t)
	ft := useTerminal(t, true)
	ft.block = make(chan struct{})
	t.Cleanup(func() { close(ft.block) })
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-ft.readStarted
		cancel()
	}()

	res := runXNS(t, ctx, "auth", "login",
		"--endpoint", srv.URL, "--access-key", "AK1", "--credentials-file", path)

	if res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	ft.mu.Lock()
	defer ft.mu.Unlock()
	if ft.restored != ft.state {
		t.Errorf("restored the echo-off state taken after the read began (%v), want the state saved before the prompt",
			ft.restored == ft.echoOff)
	}
}

func TestReadSecretCanceledBeforePrompt(t *testing.T) {
	clearSecretEnv(t)
	ft := useTerminal(t, true, entry{text: "SK-typed"})
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res := runXNS(t, ctx, "auth", "login",
		"--endpoint", srv.URL, "--access-key", "AK1", "--credentials-file", path)

	if res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	if strings.Contains(res.errOut, "Secret key: ") || ft.readCount() != 0 {
		t.Errorf("prompted after the cancel: reads %d, stderr %q", ft.readCount(), res.errOut)
	}
	ft.mu.Lock()
	defer ft.mu.Unlock()
	if ft.current != ft.state {
		t.Error("the terminal was left in a changed state")
	}
	assertNoFile(t, path)
}

func TestReadSecretStdinSwitchAtTerminalDoesNotEcho(t *testing.T) {
	clearSecretEnv(t)
	ft := useTerminal(t, true, entry{text: "SK-typed"})
	stdin := setStdin(t, "SK-line\n")
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")

	res := runXNS(t, context.Background(), "auth", "login", "--endpoint", srv.URL,
		"--access-key", "AK1", "--secret-key-stdin", "--credentials-file", path)

	if res.code != 0 {
		t.Fatalf("exit %d, stderr %q", res.code, res.errOut)
	}
	if res.errOut != "Secret key: \n" || ft.readCount() != 1 || stdin.read.Load() {
		t.Errorf("not read through the no-echo prompt: reads %d, line read %v, stderr %q",
			ft.readCount(), stdin.read.Load(), res.errOut)
	}
	checkSecret(t, "saved secret", savedProfile(t, path, "default").SecretAccessKey, "SK-typed")
}

func TestReadSecretStdinPlainTextOnly(t *testing.T) {
	const notPlain = "The secret key from standard input is not plain text: save it as UTF-8 on one line."
	cases := []struct {
		name  string
		input string
		saved string // empty: refused
	}{
		{"UTF-8 BOM dropped", "\xef\xbb\xbfSK-bom\r\n", "SK-bom"},
		{"NUL", "SK\x00x\n", ""},
		{"UTF-16LE", "\xff\xfeS\x00K\x00\r\x00\n\x00", ""},
		{"CR-only line ends", "SK-cr\rnext\r", ""},
		{"longer than 64 KiB", strings.Repeat("a", 64*1024+1) + "\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			secretOnStdin(t, tc.input)
			srv := newCountingServer(t, nil)
			path := filepath.Join(t.TempDir(), "c.json")

			res := runXNS(t, context.Background(), "auth", "login", "--endpoint", srv.URL,
				"--access-key", "AK1", "--secret-key-stdin", "--credentials-file", path)

			if tc.saved != "" {
				if res.code != 0 {
					t.Fatalf("exit %d, stderr %q", res.code, res.errOut)
				}
				checkSecret(t, "saved secret", savedProfile(t, path, "default").SecretAccessKey, tc.saved)
				return
			}
			if res.code != 1 {
				t.Errorf("exit %d, want 1", res.code)
			}
			if res.errOut != notPlain+"\n" {
				t.Errorf("stderr = %q, want the not-plain-text sentence", res.errOut)
			}
			assertNoFile(t, path)
			if n := srv.connCount(); n != 0 {
				t.Errorf("listener saw %d connections, want 0", n)
			}
		})
	}
}

// endlessReader returns 'a' with no line end. It stops at a safety ceiling
// so that a reader with no limit fails the test instead of eating memory.
type endlessReader struct {
	read atomic.Int64
}

const endlessCeiling = 8 << 20

func (e *endlessReader) Read(p []byte) (int, error) {
	if e.read.Load() >= endlessCeiling {
		return 0, io.EOF
	}
	for i := range p {
		p[i] = 'a'
	}
	e.read.Add(int64(len(p)))
	return len(p), nil
}

func TestReadSecretStdinEndlessInputBounded(t *testing.T) {
	const notPlain = "The secret key from standard input is not plain text: save it as UTF-8 on one line."
	secretOnStdin(t, "")
	stdin := &endlessReader{}
	secretStdin = stdin
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")

	start := time.Now()
	res := runXNS(t, context.Background(), "auth", "login", "--endpoint", srv.URL,
		"--access-key", "AK1", "--secret-key-stdin", "--credentials-file", path)

	if res.code != 1 || res.errOut != notPlain+"\n" {
		t.Errorf("exit %d, stderr %q; want 1 and the not-plain-text sentence", res.code, res.errOut)
	}
	// The line limit plus a byte order mark, a line end and one read buffer.
	if n := stdin.read.Load(); n > 64*1024+5+4096 {
		t.Errorf("read %d bytes of standard input, want at most the 64 KiB line limit and one buffer", n)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("took %v", elapsed)
	}
	assertNoFile(t, path)
}

func TestReadSecretEmptyStdinIsNothingGiven(t *testing.T) {
	for name, input := range map[string]string{"empty line": "\n", "no input": ""} {
		t.Run(name, func(t *testing.T) {
			clearSecretEnv(t)
			t.Setenv("AWS_SECRET_ACCESS_KEY", "SK-env")
			useTerminal(t, false)
			setStdin(t, input)
			srv := newCountingServer(t, nil)
			path := filepath.Join(t.TempDir(), "c.json")

			res := runXNS(t, context.Background(), "auth", "login", "--endpoint", srv.URL,
				"--access-key", "AK1", "--secret-key-stdin", "--credentials-file", path)

			if res.code != 1 {
				t.Errorf("exit %d, want 1", res.code)
			}
			if res.errOut != secretKeySentence+"\n" {
				t.Errorf("stderr = %q, want the secret-key sentence", res.errOut)
			}
			assertNoFile(t, path)
		})
	}
}

func TestReadSecretStdinTrimsTrailingBlanks(t *testing.T) {
	for name, input := range map[string]string{"space and CRLF": "secret \r\n", "tab and LF": "secret\t\n"} {
		t.Run(name, func(t *testing.T) {
			clearSecretEnv(t)
			useTerminal(t, false)
			setStdin(t, input)
			srv := newCountingServer(t, nil)
			path := filepath.Join(t.TempDir(), "c.json")

			res := runXNS(t, context.Background(), "auth", "login", "--endpoint", srv.URL,
				"--access-key", "AK1", "--secret-key-stdin", "--credentials-file", path)

			if res.code != 0 {
				t.Fatalf("exit %d, stderr %q", res.code, res.errOut)
			}
			checkSecret(t, "saved secret", savedProfile(t, path, "default").SecretAccessKey, "secret")
		})
	}
}

const promptTestFile = `{
  "version": 1,
  "profiles": {
    "default": {
      "endpoint": "http://relayer.example.com:9000",
      "access_key_id": "AKEXAMPLEOLD",
      "secret_access_key": "SK-old",
      "cost_center_id": "",
      "muse_token": ""
    }
  },
  "active_profile": "default"
}
`

func TestReadSecretPromptNothingEntered(t *testing.T) {
	cases := map[string]entry{
		"empty entry":  {text: ""},
		"end of input": {err: io.EOF},
		"read error":   {err: errors.New("read failed")},
	}
	for name, e := range cases {
		t.Run(name+" key route", func(t *testing.T) {
			clearSecretEnv(t)
			useTerminal(t, true, e)
			srv := newCountingServer(t, nil)
			path := filepath.Join(t.TempDir(), "c.json")
			if err := os.WriteFile(path, []byte(promptTestFile), 0600); err != nil {
				t.Fatal(err)
			}

			res := runXNS(t, context.Background(), "auth", "login", "--endpoint", srv.URL,
				"--access-key", "AK1", "--credentials-file", path)

			if res.code != 1 {
				t.Errorf("exit %d, want 1", res.code)
			}
			if res.errOut != "Secret key: \n"+secretKeySentence+"\n" {
				t.Errorf("stderr = %q, want the prompt then the secret-key sentence", res.errOut)
			}
			if data, _ := os.ReadFile(path); string(data) != promptTestFile {
				t.Error("credentials file changed")
			}
			if n := srv.connCount(); n != 0 {
				t.Errorf("listener saw %d connections, want 0", n)
			}
		})
		t.Run(name+" register", func(t *testing.T) {
			clearSecretEnv(t)
			useTerminal(t, true, e, e)
			console := newCountingServer(t, nil)
			home := t.TempDir()
			overrideHomeAuth(t, home)
			path := filepath.Join(home, ".xns", "credentials")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(promptTestFile), 0600); err != nil {
				t.Fatal(err)
			}

			res := runXNS(t, context.Background(), "register", "--endpoint", console.URL, "--email", "a@example.com")

			if res.code != 1 {
				t.Errorf("exit %d, want 1", res.code)
			}
			if res.errOut != "Password: \n"+passwordSentence+"\n" {
				t.Errorf("stderr = %q, want the prompt then the password sentence", res.errOut)
			}
			if data, _ := os.ReadFile(path); string(data) != promptTestFile {
				t.Error("credentials file changed")
			}
			if n := console.connCount(); n != 0 {
				t.Errorf("Console saw %d connections, want 0", n)
			}
		})
	}
}

// echoStateWriter records, at each write of the prompt, whether the fake
// terminal had echo off.
type echoStateWriter struct {
	ft              *fakeTerminal
	writes          int
	echoOffAtPrompt bool
}

func (w *echoStateWriter) Write(p []byte) (int, error) {
	w.ft.mu.Lock()
	off := w.ft.current == w.ft.echoOff
	w.ft.mu.Unlock()
	if w.writes == 0 {
		w.echoOffAtPrompt = off
	}
	w.writes++
	return len(p), nil
}

func TestReadSecretEchoOffBeforePrompt(t *testing.T) {
	clearSecretEnv(t)
	ft := useTerminal(t, true, entry{text: "SK-typed"})
	w := &echoStateWriter{ft: ft}
	oldOut := promptOut
	promptOut = func() io.Writer { return w }
	t.Cleanup(func() { promptOut = oldOut })
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")

	res := runXNS(t, context.Background(), "auth", "login", "--endpoint", srv.URL,
		"--access-key", "AK1", "--credentials-file", path)

	if res.code != 0 {
		t.Fatalf("exit %d, stderr %q", res.code, res.errOut)
	}
	if w.writes == 0 || !w.echoOffAtPrompt {
		t.Errorf("prompt written %d times; echo off at the prompt: %v, want true", w.writes, w.echoOffAtPrompt)
	}
}

func TestReadSecretPromptEndOfInputAfterText(t *testing.T) {
	clearSecretEnv(t)
	useTerminal(t, true)
	// The terminal holds "ab" and then ends with no line end, as a Windows
	// console read returns for ab, Ctrl-Z, Enter.
	readNoEcho = func() ([]byte, error) { return readTerminalLine(strings.NewReader("ab")) }
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(path, []byte(promptTestFile), 0600); err != nil {
		t.Fatal(err)
	}

	res := runXNS(t, context.Background(), "auth", "login", "--endpoint", srv.URL,
		"--access-key", "AK1", "--credentials-file", path)

	if res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	if res.errOut != "Secret key: \n"+secretKeySentence+"\n" {
		t.Errorf("stderr = %q, want the prompt then the secret-key sentence", res.errOut)
	}
	if data, _ := os.ReadFile(path); string(data) != promptTestFile {
		t.Error("credentials file changed")
	}
}

func TestReadSecretPromptCtrlZIsNothingGiven(t *testing.T) {
	for name, typed := range map[string]string{"lone Ctrl-Z": "\x1a", "Ctrl-Z after text": "ab\x1a"} {
		t.Run(name, func(t *testing.T) {
			clearSecretEnv(t)
			useTerminal(t, true, entry{text: typed})
			srv := newCountingServer(t, nil)
			path := filepath.Join(t.TempDir(), "c.json")
			if err := os.WriteFile(path, []byte(promptTestFile), 0600); err != nil {
				t.Fatal(err)
			}

			res := runXNS(t, context.Background(), "auth", "login", "--endpoint", srv.URL,
				"--access-key", "AK1", "--credentials-file", path)

			if res.code != 1 {
				t.Errorf("exit %d, want 1", res.code)
			}
			if res.errOut != "Secret key: \n"+secretKeySentence+"\n" {
				t.Errorf("stderr = %q, want the prompt then the secret-key sentence", res.errOut)
			}
			if data, _ := os.ReadFile(path); string(data) != promptTestFile {
				t.Error("credentials file changed")
			}
		})
	}
}

// helpLineBans are the old secret options; none may appear in help.
var helpLineBans = []*regexp.Regexp{
	regexp.MustCompile(`--secret-key[ ,=]`),
	regexp.MustCompile(`--secret-key-id`),
	regexp.MustCompile(`--muse-token[ ,=]`),
	regexp.MustCompile(`--token`),
	regexp.MustCompile(`--password[ ,=]`),
}

// checkPipedExamples fails when a line pipes a literal (not a variable) from
// echo or printf into a -stdin switch.
func checkPipedExamples(t *testing.T, where, text string) {
	t.Helper()
	cmdWord := regexp.MustCompile(`\b(echo|printf)\s`)
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "-stdin") || !strings.Contains(line, "|") {
			continue
		}
		loc := cmdWord.FindStringIndex(line)
		if loc == nil {
			continue
		}
		feed := line[loc[1]:strings.Index(line, "|")]
		words := strings.Fields(feed)
		if strings.HasPrefix(line[loc[0]:], "printf") && len(words) > 0 && strings.Contains(words[0], "%") {
			words = words[1:]
		}
		if len(words) == 0 {
			t.Errorf("%s: example pipes nothing into a -stdin switch: %q", where, line)
		}
		for _, w := range words {
			if !strings.HasPrefix(strings.TrimLeft(w, `"'`), "$") {
				t.Errorf("%s: example pipes a literal into a -stdin switch: %q", where, line)
			}
		}
	}
}

func TestLoginHelpShowsNoSecretOptions(t *testing.T) {
	login := runXNS(t, context.Background(), "auth", "login", "--help").out
	reg := runXNS(t, context.Background(), "register", "--help").out
	help := login + reg
	if login == "" || reg == "" {
		t.Fatalf("empty help: login %d bytes, register %d bytes", len(login), len(reg))
	}

	for _, want := range []string{"--secret-key-stdin", "--muse-token-stdin", "--password-stdin",
		"AWS_SECRET_ACCESS_KEY", "XNS_MUSE_TOKEN", "XNS_PASSWORD", "Identity & Access"} {
		if !strings.Contains(help, want) {
			t.Errorf("help does not name %q", want)
		}
	}
	// Storage commands skip the saved profile when AWS_ACCESS_KEY_ID alone
	// is set, unless --profile or --credentials-file is given.
	note := strings.Join(strings.Fields(login), " ")
	if !strings.Contains(note, "skip the saved profile when AWS_ACCESS_KEY_ID is set, unless --profile or --credentials-file is given") {
		t.Error("help does not give the AWS_ACCESS_KEY_ID note as storage commands apply it")
	}
	for _, line := range strings.Split(help, "\n") {
		for _, ban := range helpLineBans {
			if ban.MatchString(line) {
				t.Errorf("help line names an old option (%s): %q", ban, line)
			}
		}
		if strings.Contains(line, "admin API") {
			t.Errorf("help line names the admin API: %q", line)
		}
	}
	checkPipedExamples(t, "help", help)
}

// failingReader returns part of a line, then a read error that is not end of
// input.
type failingReader struct{ sent bool }

func (f *failingReader) Read(p []byte) (int, error) {
	if !f.sent {
		f.sent = true
		return copy(p, "SK-part"), nil
	}
	return 0, errors.New("read failed")
}

// A read that fails partway gives nothing, never the part read before it.
func TestReadFirstLineReadErrorGivesNothing(t *testing.T) {
	line, plain := readFirstLine(&failingReader{}, true)
	if line != "" || !plain {
		t.Errorf("got a %d-byte line (plain %v), want nothing given", len(line), plain)
	}
}
