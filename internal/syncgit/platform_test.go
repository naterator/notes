package syncgit

import (
	"runtime"
	"testing"
)

func skipPOSIXShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("test fixture requires a POSIX shell shim")
	}
}
