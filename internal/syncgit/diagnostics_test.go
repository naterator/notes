package syncgit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/naterator/notes/pkg/notebook"
)

func TestGitDiagnosticsStayOutOfParsedOutput(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	client := clone(t, base, remote, "client")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	shim := filepath.Join(bin, "git")
	script := `#!/bin/sh
if [ "${NOTES_GIT_FORCE_FAIL:-0}" = "1" ]; then
    printf 'diagnostic: forced wrapper failure\n' >&2
    exit 7
fi
printf 'warning: injected Git stderr\n' >&2
"$NOTES_REAL_GIT" "$@"
status=$?
if [ "$status" -ne 0 ]; then
    printf 'diagnostic: injected Git failure\n' >&2
fi
exit "$status"
`
	if err := os.WriteFile(shim, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NOTES_REAL_GIT", realGit)
	t.Setenv("NOTES_GIT_FORCE_FAIL", "0")

	if err := client.CheckRepo(t.Context()); err != nil {
		t.Fatalf("success stderr warning polluted repository check: %v", err)
	}
	status, err := client.Status(t.Context())
	if err != nil || status.Branch != "main" {
		t.Fatalf("success stderr warning polluted status: %+v, %v", status, err)
	}
	t.Setenv("GIT_TRACE", "1")
	status, err = client.Status(t.Context())
	if err != nil || status.Branch != "main" {
		t.Fatalf("GIT_TRACE stderr polluted status: %+v, %v", status, err)
	}
	t.Setenv("GIT_TRACE", "0")
	if _, err := client.Store.Create(t.Context(), notebook.NewOptions{Title: "note", Path: "note.md"}); err != nil {
		t.Fatal(err)
	}
	if err := client.Sync(t.Context(), "", false); err != nil {
		t.Fatalf("success stderr warning polluted sync: %v", err)
	}
	status, err = client.Status(t.Context())
	if err != nil || status.Branch != "main" || !status.ReceiptKnown {
		t.Fatalf("status after sync was not parsed cleanly: %+v, %v", status, err)
	}

	_, runErr := client.run(t.Context(), false, "rev-parse", "--verify", "refs/heads/missing")
	if runErr == nil {
		t.Fatal("failed Git command unexpectedly succeeded")
	}
	if !strings.Contains(runErr.Error(), "diagnostic: injected Git failure") {
		t.Fatalf("failure error omitted stderr diagnostic: %v", runErr)
	}
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 128 {
		t.Fatalf("failure error omitted Git exit cause: %v", runErr)
	}

	t.Setenv("NOTES_GIT_FORCE_FAIL", "1")
	_, runErr = client.run(t.Context(), false, "status")
	if runErr == nil {
		t.Fatal("forced wrapper failure unexpectedly succeeded")
	}
	if !strings.Contains(runErr.Error(), "diagnostic: forced wrapper failure") {
		t.Fatalf("failure error omitted wrapper diagnostic: %v", runErr)
	}
	if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 7 {
		t.Fatalf("failure error omitted wrapper exit cause: %v", runErr)
	}
	_, err = client.Status(t.Context())
	if err == nil || !strings.Contains(err.Error(), "diagnostic: forced wrapper failure") {
		t.Fatalf("status failure omitted diagnostic: %v", err)
	}
}
