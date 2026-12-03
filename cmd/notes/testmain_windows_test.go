//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain turns a copied test binary into a deterministic fake Git process
// for TestGitSetupAndManualSyncUseConfiguredTimeout. The basename and
// environment guard keep normal test runs on the real test path.
func TestMain(m *testing.M) {
	if strings.EqualFold(filepath.Base(os.Args[0]), "git.exe") && os.Getenv("NOTES_TEST_FAKE_GIT") == "1" {
		time.Sleep(5 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}
