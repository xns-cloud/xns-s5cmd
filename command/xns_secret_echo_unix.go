//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris || zos

package command

import "golang.org/x/sys/unix"

// echoOff turns off echo on the terminal fd and leaves line editing and
// signals (Ctrl-C) on, with CR read as the line end, so a plain read of fd
// returns one line not shown.
func echoOff(fd int) error {
	termios, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return err
	}
	termios.Lflag &^= unix.ECHO
	termios.Lflag |= unix.ICANON | unix.ISIG
	// As term.ReadPassword does: Enter (CR) becomes the line end even on a
	// terminal set with `stty -icrnl`, so an entry never keeps a CR.
	termios.Iflag |= unix.ICRNL
	return unix.IoctlSetTermios(fd, ioctlWriteTermios, termios)
}
