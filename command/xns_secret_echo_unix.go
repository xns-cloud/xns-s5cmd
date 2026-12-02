//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris || zos

package command

import "golang.org/x/sys/unix"

// echoOff turns off echo on the terminal fd and leaves line editing and
// signals (Ctrl-C) on, so a plain read of fd returns one line not shown.
func echoOff(fd int) error {
	termios, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return err
	}
	termios.Lflag &^= unix.ECHO
	termios.Lflag |= unix.ICANON | unix.ISIG
	return unix.IoctlSetTermios(fd, ioctlWriteTermios, termios)
}
