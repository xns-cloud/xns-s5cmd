//go:build windows

package command

import (
	"os"

	"golang.org/x/sys/windows"
)

// echoOff turns off echo on the console input handle fd and leaves line
// input and Ctrl-C processing on, so a plain read of fd returns one line not
// shown.
func echoOff(fd int) error {
	var mode uint32
	if err := windows.GetConsoleMode(windows.Handle(fd), &mode); err != nil {
		return err
	}
	mode &^= windows.ENABLE_ECHO_INPUT
	mode |= windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT
	return windows.SetConsoleMode(windows.Handle(fd), mode)
}

// quitSignals: no quit key to catch on this platform.
var quitSignals []os.Signal
