//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package notebook

import (
	"os"

	"golang.org/x/sys/unix"
)

func notebookReadFlags() int {
	return os.O_RDONLY | unix.O_NONBLOCK | unix.O_CLOEXEC | unix.O_NOFOLLOW
}

func notebookCreateFlags() int {
	return os.O_WRONLY | os.O_CREATE | os.O_EXCL | unix.O_CLOEXEC | unix.O_NOFOLLOW
}

func openExternalRead(path string) (*os.File, error) {
	return os.OpenFile(path, notebookReadFlags(), 0)
}
