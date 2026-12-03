package syncgit

import (
	"fmt"
	"os"
)

// verifySnapshotIdentity closes the race between the pre-open Lstat and the
// fallback open used on platforms without O_NOFOLLOW. A replacement symlink
// or a file swapped between these checks is rejected before it is read.
func verifySnapshotIdentity(file *os.File, path string, expected os.FileInfo) error {
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() {
		return fmt.Errorf("non-regular note %q blocks sync", path)
	}
	if expected != nil && !os.SameFile(expected, opened) {
		return fmt.Errorf("note %q changed while preparing sync", path)
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if current.Mode()&os.ModeSymlink != 0 || !current.Mode().IsRegular() {
		return fmt.Errorf("non-regular note %q blocks sync", path)
	}
	if !os.SameFile(opened, current) {
		return fmt.Errorf("note %q changed while preparing sync", path)
	}
	return nil
}
