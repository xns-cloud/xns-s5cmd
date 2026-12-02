//go:build unix

package command

import (
	"context"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Ctrl-\ (SIGQUIT) at the prompt ends the entry like Ctrl-C: exit 1 and the
// terminal restored once, instead of a stack dump that leaves echo off.
func TestReadSecretQuitAtPrompt(t *testing.T) {
	clearSecretEnv(t)
	ft := useTerminal(t, true)
	ft.block = make(chan struct{})
	t.Cleanup(func() { close(ft.block) })
	srv := newCountingServer(t, nil)
	path := filepath.Join(t.TempDir(), "c.json")

	go func() {
		<-ft.readStarted
		syscall.Kill(syscall.Getpid(), syscall.SIGQUIT) //nolint:errcheck
	}()

	done := make(chan cmdResult, 1)
	go func() {
		done <- runXNS(t, context.Background(), "auth", "login",
			"--endpoint", srv.URL, "--access-key", "AK1", "--credentials-file", path)
	}()
	var res cmdResult
	select {
	case res = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the command did not return after SIGQUIT")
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
	assertNoFile(t, path)
}
