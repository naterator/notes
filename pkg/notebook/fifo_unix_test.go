//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package notebook

import (
	"errors"
	"syscall"
)

var errFIFOUnsupported = errors.New("FIFO tests are unsupported")

func makeFIFO(path string) error { return syscall.Mkfifo(path, 0600) }
