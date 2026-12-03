//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd && !solaris

package notebook

import "os"

func notebookReadFlags() int { return os.O_RDONLY }

func notebookCreateFlags() int { return os.O_WRONLY | os.O_CREATE | os.O_EXCL }

func openExternalRead(path string) (*os.File, error) {
	return os.OpenFile(path, notebookReadFlags(), 0)
}
