//go:build windows

package command

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"gitlab.com/scpcorp/xns-s5cmd/internal/credentials"
)

// These tests drive the real binary in a new Windows console: they attach to
// that console, type into its input buffer, read its screen, and send Ctrl-C
// to it. They run on a Windows machine with a console session.

var (
	kernel32                        = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole               = kernel32.NewProc("AttachConsole")
	procFreeConsole                 = kernel32.NewProc("FreeConsole")
	procWriteConsoleInputW          = kernel32.NewProc("WriteConsoleInputW")
	procReadConsoleOutputCharacterW = kernel32.NewProc("ReadConsoleOutputCharacterW")
	procSetConsoleCtrlHandler       = kernel32.NewProc("SetConsoleCtrlHandler")
)

const (
	keyEvent       = 0x0001
	vkReturn       = 0x0D
	attachParent   = ^uint32(0)
	consoleTimeout = 30 * time.Second
)

// keyInputRecord is an INPUT_RECORD holding a KEY_EVENT_RECORD.
type keyInputRecord struct {
	eventType       uint16
	_               uint16
	keyDown         int32
	repeatCount     uint16
	virtualKeyCode  uint16
	virtualScanCode uint16
	unicodeChar     uint16
	controlKeyState uint32
}

// consoleMu serializes the tests: a process has one console at a time.
var consoleMu sync.Mutex

// buildXNS builds the binary under test into a temporary folder. When
// XNS_TEST_BINARY names a prebuilt binary, that one is used instead, so the
// cross-compiled test can run on a Windows machine without a Go toolchain.
func buildXNS(t *testing.T) string {
	t.Helper()
	if prebuilt := os.Getenv("XNS_TEST_BINARY"); prebuilt != "" {
		return prebuilt
	}
	exe := filepath.Join(t.TempDir(), "xns.exe")
	cmd := exec.Command("go", "build", "-mod=vendor", "-o", exe, ".")
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the binary: %v\n%s", err, out)
	}
	return exe
}

// acceptingListener accepts and closes TCP connections, standing in for the
// S3 address that sign-in checks.
func acceptingListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	return "http://" + ln.Addr().String()
}

// consoleSession is cmd.exe /c <line> running in a new console that this
// process is attached to. It reads the screen and writes keystrokes; close,
// run at test cleanup, detaches and goes back to the parent console.
type consoleSession struct {
	t        *testing.T
	process  windows.Handle
	pid      uint32
	conin    windows.Handle
	conot    windows.Handle
	done     chan uint32
	exited   bool
	exitCode uint32
	sigs     chan os.Signal
}

// environmentBlock returns os.Environ() with env applied over it (a later
// name wins, names compared without case) as a sorted UTF-16 environment
// block for CreateProcess.
func environmentBlock(env []string) *uint16 {
	vars := map[string]string{}
	for _, kv := range append(os.Environ(), env...) {
		i := strings.Index(kv[1:], "=") + 1
		if i <= 0 {
			continue
		}
		vars[strings.ToUpper(kv[:i])] = kv
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var block []uint16
	for _, k := range keys {
		block = append(block, utf16.Encode([]rune(vars[k]))...)
		block = append(block, 0)
	}
	block = append(block, 0)
	return &block[0]
}

// newConsoleSession starts cmd.exe /c <line> in a new console. It uses
// CreateProcess without STARTF_USESTDHANDLES so that cmd.exe and the command
// get the new console's own input and output, as in a Command Prompt
// (exec.Cmd would hand them the null device instead).
func newConsoleSession(t *testing.T, env []string, line string) *consoleSession {
	t.Helper()
	return startConsoleSession(t, env, `cmd.exe /c "`+line+`"`)
}

// newDirectConsoleSession starts line itself, with no cmd.exe around it, in a
// new console. cmd.exe puts the console's input mode back when it exits, so
// only a direct start shows whether the command left echo off.
func newDirectConsoleSession(t *testing.T, env []string, line string) *consoleSession {
	t.Helper()
	return startConsoleSession(t, env, line)
}

func startConsoleSession(t *testing.T, env []string, line string) *consoleSession {
	t.Helper()
	consoleMu.Lock()
	cmdLine, err := windows.UTF16PtrFromString(line)
	if err != nil {
		consoleMu.Unlock()
		t.Fatalf("command line: %v", err)
	}
	// A process started by a service (a remote shell, a scheduled task) may
	// ignore Ctrl-C, and children inherit that. Turn normal Ctrl-C handling
	// back on so the command sees Ctrl-C as it does in a Command Prompt.
	procSetConsoleCtrlHandler.Call(0, 0) //nolint:errcheck
	si := &windows.StartupInfo{}
	si.Cb = uint32(unsafe.Sizeof(*si))
	var pi windows.ProcessInformation
	err = windows.CreateProcess(nil, cmdLine, nil, nil, false,
		windows.CREATE_NEW_CONSOLE|windows.CREATE_UNICODE_ENVIRONMENT,
		environmentBlock(env), nil, si, &pi)
	if err != nil {
		consoleMu.Unlock()
		t.Fatalf("starting the console: %v", err)
	}
	windows.CloseHandle(pi.Thread) //nolint:errcheck
	s := &consoleSession{t: t, process: pi.Process, pid: pi.ProcessId,
		done: make(chan uint32, 1), sigs: make(chan os.Signal, 4)}
	t.Cleanup(s.close)
	// Ctrl-C sent to the console reaches this process too once attached.
	signal.Notify(s.sigs, os.Interrupt)
	go func() {
		var code uint32
		if _, err := windows.WaitForSingleObject(pi.Process, windows.INFINITE); err == nil {
			windows.GetExitCodeProcess(pi.Process, &code) //nolint:errcheck
		}
		s.done <- code
	}()

	procFreeConsole.Call() //nolint:errcheck
	deadline := time.Now().Add(consoleTimeout)
	for {
		r, _, err := procAttachConsole.Call(uintptr(s.pid))
		if r != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("attaching to the new console: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.conin = openConsoleFile(t, "CONIN$")
	s.conot = openConsoleFile(t, "CONOUT$")
	return s
}

func openConsoleFile(t *testing.T, name string) windows.Handle {
	t.Helper()
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(name),
		windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatalf("opening %s: %v", name, err)
	}
	return h
}

func (s *consoleSession) close() {
	if s.conin != 0 {
		windows.CloseHandle(s.conin) //nolint:errcheck
	}
	if s.conot != 0 {
		windows.CloseHandle(s.conot) //nolint:errcheck
	}
	procFreeConsole.Call()                        //nolint:errcheck
	procAttachConsole.Call(uintptr(attachParent)) //nolint:errcheck
	signal.Stop(s.sigs)
	if !s.exited {
		windows.TerminateProcess(s.process, 1) //nolint:errcheck
		<-s.done
	}
	windows.CloseHandle(s.process) //nolint:errcheck
	consoleMu.Unlock()
}

// screen returns the text of the console's screen buffer.
func (s *consoleSession) screen() string {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(s.conot, &info); err != nil {
		s.t.Fatalf("reading the screen size: %v", err)
	}
	n := int(info.Size.X) * int(info.Size.Y)
	buf := make([]uint16, n)
	var read uint32
	r, _, err := procReadConsoleOutputCharacterW.Call(uintptr(s.conot),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(n), 0, uintptr(unsafe.Pointer(&read)))
	if r == 0 {
		s.t.Fatalf("reading the screen: %v", err)
	}
	return windows.UTF16ToString(buf[:read])
}

// waitScreen waits until the screen shows want.
func (s *consoleSession) waitScreen(want string) {
	s.t.Helper()
	deadline := time.Now().Add(consoleTimeout)
	for !strings.Contains(s.screen(), want) {
		if time.Now().After(deadline) {
			s.t.Fatalf("screen never showed %q; it shows %q", want, strings.TrimSpace(s.screen()))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// typeLine writes text and Enter into the console's input buffer as key
// presses.
func (s *consoleSession) typeLine(text string) {
	s.t.Helper()
	var recs []keyInputRecord
	press := func(ch uint16, vk uint16) {
		recs = append(recs,
			keyInputRecord{eventType: keyEvent, keyDown: 1, repeatCount: 1, virtualKeyCode: vk, unicodeChar: ch},
			keyInputRecord{eventType: keyEvent, keyDown: 0, repeatCount: 1, virtualKeyCode: vk, unicodeChar: ch})
	}
	for _, r := range text {
		press(uint16(r), 0)
	}
	press('\r', vkReturn)
	var written uint32
	r, _, err := procWriteConsoleInputW.Call(uintptr(s.conin),
		uintptr(unsafe.Pointer(&recs[0])), uintptr(len(recs)), uintptr(unsafe.Pointer(&written)))
	if r == 0 || int(written) != len(recs) {
		s.t.Fatalf("typing into the console: wrote %d of %d events: %v", written, len(recs), err)
	}
}

// wait returns the exit code of the started process (cmd.exe passes on the
// exit code of xns.exe).
func (s *consoleSession) wait() int {
	s.t.Helper()
	select {
	case s.exitCode = <-s.done:
		s.exited = true
	case <-time.After(consoleTimeout):
		s.t.Fatal("the command did not exit")
	}
	return int(s.exitCode)
}

func savedSecret(t *testing.T, path string) string {
	t.Helper()
	creds, err := credentials.LoadFrom(path)
	if err != nil {
		t.Fatalf("reading saved credentials: %v", err)
	}
	return creds.Profiles["default"].SecretAccessKey
}

func TestConsolePromptDoesNotEcho(t *testing.T) {
	exe := buildXNS(t)

	t.Run("auth login", func(t *testing.T) {
		endpoint := acceptingListener(t)
		path := filepath.Join(t.TempDir(), "c.json")
		s := newConsoleSession(t, []string{"AWS_SECRET_ACCESS_KEY="},
			fmt.Sprintf(`"%s" auth login --endpoint %s --access-key AK1 --credentials-file "%s"`, exe, endpoint, path))

		s.waitScreen("Secret key: ")
		s.typeLine("SK-win")
		code := s.wait()
		if strings.Contains(s.screen(), "SK-win") {
			t.Error("the typed secret key is shown on the screen")
		}
		if code != 0 {
			t.Fatalf("exit %d, want 0", code)
		}
		checkSecret(t, "saved secret", savedSecret(t, path), "SK-win")
	})

	t.Run("register", func(t *testing.T) {
		var mu sync.Mutex
		var passwords []string
		console := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/api/auth/register":
				var body struct {
					Password string `json:"password"`
				}
				json.NewDecoder(r.Body).Decode(&body) //nolint:errcheck
				mu.Lock()
				passwords = append(passwords, body.Password)
				mu.Unlock()
				w.WriteHeader(http.StatusCreated)
				fmt.Fprint(w, `{"success":true,"userId":"u1"}`)
			case r.Method == http.MethodGet && r.URL.Path == "/api/auth/email-verified":
				fmt.Fprint(w, `{"verified":true,"exists":true}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer console.Close()
		home := t.TempDir()
		s := newConsoleSession(t, []string{"XNS_PASSWORD=", "USERPROFILE=" + home},
			fmt.Sprintf(`"%s" register --endpoint %s --email a@example.com`, exe, console.URL))

		s.waitScreen("Password: ")
		s.typeLine("Pw-win")
		s.waitScreen("Repeat password: ")
		s.typeLine("Pw-win")
		code := s.wait()
		if strings.Contains(s.screen(), "Pw-win") {
			t.Error("the typed password is shown on the screen")
		}
		if code != 0 {
			t.Fatalf("exit %d, want 0", code)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(passwords) != 1 {
			t.Fatalf("Console got %d sign-up calls, want 1", len(passwords))
		}
		checkSecret(t, "password sent", passwords[0], "Pw-win")
	})
}

func TestConsoleRedirectAndCtrlC(t *testing.T) {
	exe := buildXNS(t)

	t.Run("redirected CRLF file", func(t *testing.T) {
		endpoint := acceptingListener(t)
		dir := t.TempDir()
		path := filepath.Join(dir, "c.json")
		input := filepath.Join(dir, "s.txt")
		if err := os.WriteFile(input, []byte("SK-win\r\nnext\r\n"), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("cmd.exe")
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: fmt.Sprintf(
			`cmd.exe /c ""%s" auth login --endpoint %s --access-key AK1 --secret-key-stdin --credentials-file "%s" < "%s""`,
			exe, endpoint, path, input)}
		cmd.Env = append(os.Environ(), "AWS_SECRET_ACCESS_KEY=")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("exit: %v\n%s", err, out)
		}
		checkSecret(t, "saved secret", savedSecret(t, path), "SK-win")
	})

	t.Run("Ctrl-C at the prompt", func(t *testing.T) {
		endpoint := acceptingListener(t)
		path := filepath.Join(t.TempDir(), "c.json")
		s := newDirectConsoleSession(t, []string{"AWS_SECRET_ACCESS_KEY="},
			fmt.Sprintf(`"%s" auth login --endpoint %s --access-key AK1 --credentials-file "%s"`, exe, endpoint, path))

		s.waitScreen("Secret key: ")
		// Give the prompt time to switch the console to no-echo mode.
		time.Sleep(500 * time.Millisecond)
		// The event reaches every process on the console, this one included:
		// ignore it here so only the command under test acts on it.
		procSetConsoleCtrlHandler.Call(0, 1) //nolint:errcheck
		if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_C_EVENT, 0); err != nil {
			t.Fatalf("sending Ctrl-C: %v", err)
		}
		if code := s.wait(); code != 1 {
			t.Errorf("exit %d, want 1", code)
		}
		var mode uint32
		if err := windows.GetConsoleMode(s.conin, &mode); err != nil {
			t.Fatalf("reading the console mode: %v", err)
		}
		if mode&windows.ENABLE_ECHO_INPUT == 0 {
			t.Error("the console does not echo after Ctrl-C")
		}
		assertNoFile(t, path)
	})
}
