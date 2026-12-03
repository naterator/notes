//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package syncgit

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

func configureGitCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func cancelGitCommand(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	err := syscall.Kill(-pid, syscall.SIGTERM)
	// Give Git's lockfile cleanup and signal handlers a short grace period,
	// then terminate any helper that ignored cancellation. Addressing the
	// process group also handles a helper whose Git leader already exited.
	time.AfterFunc(250*time.Millisecond, func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	})
	return err
}

func openSnapshotFile(path string, expected os.FileInfo) (*os.File, error) {
	const flags = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	f, err := os.OpenFile(path, flags, 0)
	if err != nil {
		return nil, err
	}
	if err := verifySnapshotIdentity(f, path, expected); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
