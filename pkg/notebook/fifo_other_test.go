//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package notebook

import "errors"

var errFIFOUnsupported = errors.New("FIFO tests are unsupported")

func makeFIFO(string) error { return errFIFOUnsupported }
