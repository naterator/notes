//go:build windows || plan9 || js || wasip1

package syncgit

import (
	"errors"
)

func probeProcessAlive(_ int) error {
	return errors.New("process liveness probes are unavailable on this platform")
}

func makeSnapshotFIFO(string) error {
	return errors.New("FIFOs are unavailable on this platform")
}
