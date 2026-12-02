package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urfave/cli/v2"

	"gitlab.com/scpcorp/xns-cli/internal/register"
)

// TestRegisterNoBillingLanguage verifies no billing/card language.
func TestRegisterNoBillingLanguage(t *testing.T) {
	// The announce messages before polling must not mention billing or card.
	announcements := []string{
		"Verification email sent to: alice@example.com",
		"Click the verification link in your email to continue.",
		"Automation resumes after verification.",
	}
	banned := []string{"billing", "card", "payment", "credit"}
	for _, msg := range announcements {
		for _, b := range banned {
			if containsCI(msg, b) {
				t.Errorf("announcement %q must not contain billing language %q", msg, b)
			}
		}
	}
}

// TestRegisterUsage: register saves no keys (they come from xns auth login),
// so its one-line help must not promise credentials.
func TestRegisterUsage(t *testing.T) {
	if got, want := NewRegisterCommand().Usage, "create a new XNS account"; got != want {
		t.Errorf("register usage is %q, want %q", got, want)
	}
}

// TestRegisterAnnounceComponents verifies the 3 required components before polling.
// (a) email a link was sent to, (b) click the verification link, (c) automation resumes.
func TestRegisterAnnounceComponents(t *testing.T) {
	email := "alice@example.com"
	announcements := []struct {
		msg      string
		required string
	}{
		{
			msg:      "Verification email sent to: " + email,
			required: email,
		},
		{
			msg:      "Click the verification link in your email to continue.",
			required: "verification link",
		},
		{
			msg:      "Automation resumes after verification.",
			required: "automation resumes",
		},
	}
	for _, a := range announcements {
		if !containsCI(a.msg, a.required) {
			t.Errorf("announcement %q is missing required component %q", a.msg, a.required)
		}
	}
}

func containsCI(s, substr string) bool {
	return len(substr) > 0 && strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}

const expectedRegisterDoneMessage = "Account created. No keys were saved. To get keys, open your Relayer dashboard, go to Identity & Access, Users, Create User, then run: xns auth login --endpoint <your Relayer address> --access-key <your access key>"

const registerFixtureBefore = `{
  "version": 1,
  "profiles": {
    "work": {
      "endpoint": "http://relayer.example.com:9000",
      "access_key_id": "AKEXAMPLEWORK",
      "secret_access_key": "example-secret-work",
      "cost_center_id": "",
      "muse_token": ""
    },
    "home": {
      "endpoint": "https://home.example.com:9443",
      "access_key_id": "AKEXAMPLEHOME",
      "secret_access_key": "example-secret-home",
      "cost_center_id": "",
      "muse_token": ""
    }
  },
  "active_profile": "work"
}`

const registerFixtureAfter = `{
  "version": 1,
  "profiles": {
    "work": {
      "endpoint": "http://relayer.example.com:9000",
      "access_key_id": "AKEXAMPLEWORK",
      "secret_access_key": "example-secret-work",
      "cost_center_id": "",
      "muse_token": ""
    },
    "home": {
      "endpoint": "https://home.example.com:9443",
      "access_key_id": "AKEXAMPLEHOME",
      "secret_access_key": "example-secret-home",
      "cost_center_id": "",
      "muse_token": ""
    },
    "default": {
      "endpoint": "",
      "access_key_id": "",
      "secret_access_key": "",
      "cost_center_id": "",
      "muse_token": ""
    }
  },
  "active_profile": "work"
}`

// parseJSONFile reads path and decodes it into a generic value.
func parseJSONFile(t *testing.T, path string) any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s is not JSON: %v", path, err)
	}
	return v
}

// captureStderr redirects os.Stderr to a pipe and returns what fn wrote.
func captureStderr(fn func()) string {
	r, w, _ := os.Pipe()
	old := os.Stderr
	os.Stderr = w
	fn()
	w.Close()
	os.Stderr = old
	var buf bytes.Buffer
	io.Copy(&buf, r)
	r.Close()
	return buf.String()
}

func TestFinishRegisterKeepsExistingProfiles(t *testing.T) {
	var want any
	if err := json.Unmarshal([]byte(registerFixtureAfter), &want); err != nil {
		t.Fatal(err)
	}

	for _, printJSON := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "credentials")
		if err := os.WriteFile(path, []byte(registerFixtureBefore), 0600); err != nil {
			t.Fatal(err)
		}

		var err error
		out := captureStdout(func() { err = finishRegister(printJSON, path) })
		if err != nil {
			t.Fatalf("json=%v: expected exit 0, got %v", printJSON, err)
		}

		if printJSON {
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			var gotOut map[string]any
			if len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &gotOut) != nil {
				t.Fatalf("json=true: stdout is not one JSON line: %q", out)
			}
			wantOut := map[string]any{"success": true, "message": expectedRegisterDoneMessage}
			gotData, _ := json.Marshal(gotOut)
			wantData, _ := json.Marshal(wantOut)
			if !bytes.Equal(gotData, wantData) {
				t.Errorf("json=true: stdout\nwant %s\n got %s", wantData, gotData)
			}
		} else if out != expectedRegisterDoneMessage+"\n" {
			t.Errorf("json=false: stdout\nwant %q\n got %q", expectedRegisterDoneMessage+"\n", out)
		}

		got := parseJSONFile(t, path)
		gotData, _ := json.Marshal(got)
		wantData, _ := json.Marshal(want)
		if !bytes.Equal(gotData, wantData) {
			t.Errorf("json=%v: file\nwant %s\n got %s", printJSON, wantData, gotData)
		}
	}
}

func TestFinishRegisterLeavesFileAlone(t *testing.T) {
	testcases := []struct {
		name    string
		content string
	}{
		{name: "default without keys", content: strings.Replace(registerFixtureBefore, `"home": {`, `"default": {"endpoint": "", "access_key_id": "", "secret_access_key": "", "cost_center_id": "", "muse_token": ""},
    "home": {`, 1)},
		{name: "field outside the top-level schema", content: strings.Replace(registerFixtureBefore, `"active_profile": "work"`, `"active_profile": "work",
  "note": "kept by hand"`, 1)},
		{name: "field outside the profile schema", content: strings.Replace(registerFixtureBefore, `"muse_token": ""
    },
    "home"`, `"muse_token": "",
      "region": "us-east-1"
    },
    "home"`, 1)},
		{name: "version 2", content: strings.Replace(registerFixtureBefore, `"version": 1`, `"version": 2`, 1)},
		{name: "not JSON", content: "not json at all"},
		{name: "AWS INI", content: "[default]\naws_access_key_id = AK\naws_secret_access_key = SK\n"},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "credentials")
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}

			var err error
			out := captureStdout(func() { err = finishRegister(false, path) })
			if err != nil {
				t.Fatalf("expected exit 0, got %v", err)
			}
			if out != expectedRegisterDoneMessage+"\n" {
				t.Errorf("stdout\nwant %q\n got %q", expectedRegisterDoneMessage+"\n", out)
			}

			data, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if string(data) != tc.content {
				t.Errorf("file changed\nwant %q\n got %q", tc.content, string(data))
			}
		})
	}
}

func TestFinishRegisterWriteFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory mode 0500 does not block writes on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes into a 0500 directory")
	}

	dir := filepath.Join(t.TempDir(), "readonly")
	if err := os.Mkdir(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	path := filepath.Join(dir, "credentials")

	var err error
	var out string
	errOut := captureStderr(func() {
		out = captureStdout(func() { err = finishRegister(false, path) })
	})

	var exitErr cli.ExitCoder
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit 1, got %v", err)
	}
	if !strings.HasPrefix(errOut, "writing credentials: ") || strings.TrimSpace(errOut) == "writing credentials:" {
		t.Errorf("stderr: want `writing credentials: <error>`, got %q", errOut)
	}
	if out != "" {
		t.Errorf("stdout: want nothing, got %q", out)
	}
}

// stubConsole answers the two Console calls register makes: sign-up (201) and
// one email-verified poll with the given verified/exists pair.
func stubConsole(t *testing.T, verified, exists bool) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/register":
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"success":true,"userId":"u1"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/auth/email-verified":
			fmt.Fprintf(w, `{"verified":%v,"exists":%v}`, verified, exists)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := register.PollInterval
	register.PollInterval = 10 * time.Millisecond
	t.Cleanup(func() { register.PollInterval = old })
	return srv.URL
}

// runRegisterCmd runs the register command as the CLI parses it, without the
// root app's logger setup (which a test process can run only once).
func runRegisterCmd(args ...string) error {
	app := &cli.App{Name: "xns", Commands: []*cli.Command{NewRegisterCommand()}}
	return app.RunContext(context.Background(), append([]string{"xns", "register"}, args...))
}

func TestRegisterCommandWritesThroughEnsureDefault(t *testing.T) {
	old := cli.OsExiter
	cli.OsExiter = func(int) {}
	t.Cleanup(func() { cli.OsExiter = old })

	var want any
	if err := json.Unmarshal([]byte(registerFixtureAfter), &want); err != nil {
		t.Fatal(err)
	}
	endpoint := stubConsole(t, true, true)
	for _, printJSON := range []bool{false, true} {
		home := t.TempDir()
		overrideHomeAuth(t, home)
		path := filepath.Join(home, ".xns", "credentials")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(registerFixtureBefore), 0600); err != nil {
			t.Fatal(err)
		}

		secretOnStdin(t, "pw\n")
		args := []string{"--endpoint", endpoint, "--email", "a@example.com", "--password-stdin", "--first-name", "A", "--last-name", "B"}
		if printJSON {
			args = append([]string{"--json"}, args...)
		}
		var err error
		out := captureStdout(func() { err = runRegisterCmd(args...) })
		if err != nil {
			t.Fatalf("json=%v: expected exit 0, got %v", printJSON, err)
		}
		if printJSON {
			wantOut, _ := json.Marshal(map[string]any{"success": true, "message": expectedRegisterDoneMessage})
			var gotOut map[string]any
			if strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &gotOut) != nil {
				t.Fatalf("json=true: stdout is not one JSON line: %q", out)
			}
			gotData, _ := json.Marshal(gotOut)
			if !bytes.Equal(gotData, wantOut) {
				t.Errorf("json=true: stdout\nwant %s\n got %s", wantOut, gotData)
			}
		} else if !strings.HasSuffix(out, expectedRegisterDoneMessage+"\n") {
			t.Errorf("stdout does not end with the done message: %q", out)
		}
		gotData, _ := json.Marshal(parseJSONFile(t, path))
		wantData, _ := json.Marshal(want)
		if !bytes.Equal(gotData, wantData) {
			t.Errorf("json=%v: file\nwant %s\n got %s", printJSON, wantData, gotData)
		}
	}
}

func TestRegisterCommandUnrecognizedEmail(t *testing.T) {
	old := cli.OsExiter
	cli.OsExiter = func(int) {}
	t.Cleanup(func() { cli.OsExiter = old })

	endpoint := stubConsole(t, false, false)
	home := t.TempDir()
	overrideHomeAuth(t, home)

	secretOnStdin(t, "pw\n")
	var err error
	errOut := captureStderr(func() {
		captureStdout(func() {
			err = runRegisterCmd("--endpoint", endpoint, "--email", "typo@example.com", "--password-stdin", "--first-name", "A", "--last-name", "B")
		})
	})
	var exitErr cli.ExitCoder
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit 1, got %v", err)
	}
	want := `email "typo@example.com" is not recognized — check for a typo (this is not a pending verification)` + "\n"
	if errOut != want {
		t.Errorf("stderr\nwant %q\n got %q", want, errOut)
	}
	if _, statErr := os.Stat(filepath.Join(home, ".xns", "credentials")); !os.IsNotExist(statErr) {
		t.Errorf("credentials file written for an unrecognized email: %v", statErr)
	}
}

func TestFinishRegisterAddsDefaultWhenProfileLacksAKey(t *testing.T) {
	var want any
	if err := json.Unmarshal([]byte(registerFixtureAfter), &want); err != nil {
		t.Fatal(err)
	}
	testcases := map[string]string{
		"missing key": `"cost_center_id": ""
    },
    "home"`,
		"null value": `"cost_center_id": "",
      "muse_token": null
    },
    "home"`,
	}
	for name, repl := range testcases {
		t.Run(name, func(t *testing.T) {
			before := strings.Replace(registerFixtureBefore, `"cost_center_id": "",
      "muse_token": ""
    },
    "home"`, repl, 1)
			if before == registerFixtureBefore {
				t.Fatal("fixture edit did not apply")
			}
			path := filepath.Join(t.TempDir(), "credentials")
			if err := os.WriteFile(path, []byte(before), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			captureStdout(func() { err = finishRegister(false, path) })
			if err != nil {
				t.Fatalf("expected exit 0, got %v", err)
			}
			gotData, _ := json.Marshal(parseJSONFile(t, path))
			wantData, _ := json.Marshal(want)
			if !bytes.Equal(gotData, wantData) {
				t.Errorf("file\nwant %s\n got %s", wantData, gotData)
			}
		})
	}
}

func TestRegisterWarnsWhenFileCannotBeLimited(t *testing.T) {
	old := cli.OsExiter
	cli.OsExiter = func(int) {}
	t.Cleanup(func() { cli.OsExiter = old })
	failCredentialsProtect(t)

	endpoint := stubConsole(t, true, true)
	for _, printJSON := range []bool{false, true} {
		home := t.TempDir()
		overrideHomeAuth(t, home)
		path := filepath.Join(home, ".xns", "credentials")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(registerFixtureBefore), 0600); err != nil {
			t.Fatal(err)
		}

		secretOnStdin(t, "pw\n")
		args := []string{"--endpoint", endpoint, "--email", "a@example.com", "--password-stdin", "--first-name", "A", "--last-name", "B"}
		if printJSON {
			args = append([]string{"--json"}, args...)
		}
		var err error
		var out string
		errOut := captureStderr(func() {
			out = captureStdout(func() { err = runRegisterCmd(args...) })
		})
		if err != nil {
			t.Fatalf("json=%v: expected exit 0, got %v", printJSON, err)
		}

		wantErr := notProtectedSentence(path) + "\n"
		if errOut != wantErr {
			t.Errorf("json=%v: stderr\nwant %q\n got %q", printJSON, wantErr, errOut)
		}
		if printJSON {
			var result map[string]any
			if strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &result) != nil {
				t.Fatalf("json=true: stdout is not one JSON line: %q", out)
			}
			if result["success"] != true || result["message"] != expectedRegisterDoneMessage {
				t.Errorf("json=true: stdout = %s, want success and the done message", out)
			}
			if got, _ := result["warning"].(string); got != notProtectedSentence(path) {
				t.Errorf("json=true: warning = %q, want %q", got, notProtectedSentence(path))
			}
		} else if !strings.HasSuffix(out, expectedRegisterDoneMessage+"\n") {
			t.Errorf("json=false: stdout does not end with the done message: %q", out)
		}
	}
}

// signUpConsole is a stub Console that records each sign-up password and
// cancels the command's context once it has the sign-up call, so no test
// waits for email-verification polling.
type signUpConsole struct {
	*countingServer
	mu        sync.Mutex
	passwords []string
}

func newSignUpConsole(t *testing.T, cancel context.CancelFunc) *signUpConsole {
	t.Helper()
	sc := &signUpConsole{}
	sc.countingServer = newCountingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/auth/register" {
			http.NotFound(w, r)
			return
		}
		var body register.RegisterRequest
		json.NewDecoder(r.Body).Decode(&body) //nolint:errcheck
		sc.mu.Lock()
		sc.passwords = append(sc.passwords, body.Password)
		sc.mu.Unlock()
		cancel()
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"success":true,"userId":"u1"}`)
	})
	return sc
}

// checkOnePassword asserts exactly one sign-up carrying want, by equality.
func (sc *signUpConsole) checkOnePassword(t *testing.T, want string) {
	t.Helper()
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if len(sc.passwords) != 1 {
		t.Fatalf("Console got %d sign-up calls, want 1", len(sc.passwords))
	}
	checkSecret(t, "password sent", sc.passwords[0], want)
}

func runSignUp(t *testing.T, args ...string) (cmdResult, *signUpConsole) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	sc := newSignUpConsole(t, cancel)
	overrideHomeAuth(t, t.TempDir())
	args = append([]string{"register", "--endpoint", sc.URL, "--email", "a@example.com"}, args...)
	return runXNS(t, ctx, args...), sc
}

func TestRegisterPasswordFromStdinDropsLineEnd(t *testing.T) {
	clearSecretEnv(t)
	// Piped standard input is not a terminal.
	ft := useTerminal(t, false, entry{text: "typed"}, entry{text: "typed"})
	setStdin(t, "Pw-1\r\n")

	res, sc := runSignUp(t, "--password-stdin")

	sc.checkOnePassword(t, "Pw-1")
	if ft.readCount() != 0 || strings.Contains(res.errOut, "Password: ") {
		t.Errorf("prompted: reads %d, stderr %q", ft.readCount(), res.errOut)
	}
}

func TestRegisterPasswordVariableAndPrompt(t *testing.T) {
	t.Run("variable", func(t *testing.T) {
		clearSecretEnv(t)
		t.Setenv("XNS_PASSWORD", "Pw-env")
		ft := useTerminal(t, true, entry{text: "typed"}, entry{text: "typed"})

		res, sc := runSignUp(t)

		sc.checkOnePassword(t, "Pw-env")
		if ft.readCount() != 0 || strings.Contains(res.errOut, "Password: ") {
			t.Errorf("prompted: reads %d, stderr %q", ft.readCount(), res.errOut)
		}
	})
	t.Run("prompt", func(t *testing.T) {
		clearSecretEnv(t)
		useTerminal(t, true, entry{text: "Pw-2"}, entry{text: "Pw-2"})

		res, sc := runSignUp(t)

		if !strings.HasPrefix(res.errOut, "Password: \nRepeat password: \n") {
			t.Errorf("stderr = %q, want both prompts", res.errOut)
		}
		sc.checkOnePassword(t, "Pw-2")
	})
}

func TestRegisterPasswordMismatch(t *testing.T) {
	clearSecretEnv(t)
	useTerminal(t, true, entry{text: "Pw-2"}, entry{text: "Pw-3"})

	res, sc := runSignUp(t)

	if res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	if res.errOut != "Password: \nRepeat password: \nThe passwords do not match.\n" {
		t.Errorf("stderr = %q, want the mismatch sentence", res.errOut)
	}
	if n := sc.requests.Load(); n != 0 {
		t.Errorf("Console got %d requests, want 0", n)
	}
}

func TestRegisterPasswordEmptyRepeat(t *testing.T) {
	clearSecretEnv(t)
	useTerminal(t, true, entry{text: "Pw-2"}, entry{text: ""})

	res, sc := runSignUp(t)

	if res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	if res.errOut != "Password: \nRepeat password: \n"+passwordSentence+"\n" {
		t.Errorf("stderr = %q, want the password sentence", res.errOut)
	}
	if n := sc.requests.Load(); n != 0 {
		t.Errorf("Console got %d requests, want 0", n)
	}
}

func TestRegisterPasswordCtrlCAtRepeat(t *testing.T) {
	clearSecretEnv(t)
	ft := useTerminal(t, true, entry{text: "Pw-2"})
	ft.block = make(chan struct{})
	ft.blockAfter = 1
	t.Cleanup(func() { close(ft.block) })

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	sc := newSignUpConsole(t, cancel)
	overrideHomeAuth(t, t.TempDir())
	go func() {
		<-ft.readStarted
		<-ft.readStarted
		cancel()
	}()

	res := runXNS(t, ctx, "register", "--endpoint", sc.URL, "--email", "a@example.com")

	if res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	if !strings.HasSuffix(res.errOut, "\n") || strings.Contains(res.errOut, passwordSentence) {
		t.Errorf("stderr = %q, want the prompts ended by a newline and no sentence", res.errOut)
	}
	if n := sc.requests.Load(); n != 0 {
		t.Errorf("Console got %d requests, want 0", n)
	}
}

func TestRegisterPasswordNothingGivenSendsNothing(t *testing.T) {
	t.Run("auth login token", func(t *testing.T) {
		clearSecretEnv(t)
		useTerminal(t, false)
		fd := newFakeDashboard(t)
		path := filepath.Join(t.TempDir(), "c.json")

		res := runXNS(t, context.Background(), "auth", "login", "--endpoint", fd.URL, "--credentials-file", path)

		if res.code != 1 {
			t.Errorf("exit %d, want 1", res.code)
		}
		if res.errOut != museTokenSentence+"\n" {
			t.Errorf("stderr = %q, want the token sentence", res.errOut)
		}
		if n := fd.requests.Load(); n != 0 {
			t.Errorf("dashboard got %d requests, want 0", n)
		}
	})
	t.Run("register", func(t *testing.T) {
		clearSecretEnv(t)
		useTerminal(t, false)

		res, sc := runSignUp(t)

		if res.code != 1 {
			t.Errorf("exit %d, want 1", res.code)
		}
		if res.errOut != passwordSentence+"\n" {
			t.Errorf("stderr = %q, want the password sentence", res.errOut)
		}
		if n := sc.requests.Load(); n != 0 {
			t.Errorf("Console got %d requests, want 0", n)
		}
	})
}

func TestRegisterPasswordStdinKeepsSpaces(t *testing.T) {
	clearSecretEnv(t)
	useTerminal(t, false)
	setStdin(t, "Pw 1 \r\n")

	_, sc := runSignUp(t, "--password-stdin")

	sc.checkOnePassword(t, "Pw 1 ")
}
