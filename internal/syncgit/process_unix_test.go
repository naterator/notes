//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package syncgit

import "golang.org/x/sys/unix"

func probeProcessAlive(pid int) error {
	return unix.Kill(pid, 0)
}

func makeSnapshotFIFO(path string) error {
	return unix.Mkfifo(path, 0600)
}
