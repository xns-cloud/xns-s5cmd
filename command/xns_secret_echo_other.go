//go:build !(aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris || zos || windows)

package command

import (
	"errors"
	"os"
)

// echoOff is not available here, so no prompt is shown: the secret must come
// from standard input or its variable.
func echoOff(int) error {
	return errors.New("turning off terminal echo is not supported on this system")
}

// quitSignals: no quit key to catch on this platform.
var quitSignals []os.Signal
