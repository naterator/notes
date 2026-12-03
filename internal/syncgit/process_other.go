//go:build plan9 || js || wasip1

package syncgit

import (
	"os"
	"os/exec"
)

func configureGitCommand(_ *exec.Cmd) {}

func cancelGitCommand(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func openSnapshotFile(path string, expected os.FileInfo) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := verifySnapshotIdentity(f, path, expected); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
