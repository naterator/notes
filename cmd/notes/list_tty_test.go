package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestListTTYHelperProcess runs list inside the real test binary so stdout is a
// PTY allocated by script rather than a buffer or pipe.
func TestListTTYHelperProcess(t *testing.T) {
	if os.Getenv("NOTES_LIST_TTY_HELPER") != "1" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("NOTES_LIST_TTY_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	app := New(strings.NewReader(""), os.Stdout, os.Stderr)
	if err := app.Execute(context.Background(), args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func shellSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func runListInPTY(t *testing.T, args ...string) string {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skipf("PTY helper using script is not implemented for %s", runtime.GOOS)
	}
	scriptPath, err := exec.LookPath("script")
	if err != nil {
		t.Skip("script utility is not available")
	}
	payload, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}

	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command(scriptPath, "-q", "/dev/null", os.Args[0], "-test.run=^TestListTTYHelperProcess$")
	case "linux":
		command = exec.Command(scriptPath, "-q", "-e", "-c", shellSingleQuote(os.Args[0])+" -test.run=^TestListTTYHelperProcess$", "/dev/null")
	}
	command.Env = append(os.Environ(),
		"NOTES_LIST_TTY_HELPER=1",
		"NOTES_LIST_TTY_ARGS="+string(payload),
	)
	stdinReader, stdinWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdinReader.Close()
	defer stdinWriter.Close()
	command.Stdin = stdinReader
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatalf("start PTY helper: %v", err)
	}
	waitErr := command.Wait()
	if waitErr != nil {
		t.Fatalf("PTY helper %v: %v, stdout %q, stderr %q", args, waitErr, stdout.String(), stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("PTY helper %v stderr = %q", args, stderr.String())
	}
	return stdout.String()
}

func TestListTTYDefaultMatchesExplicitModifiedReverse(t *testing.T) {
	args, repo := newListFixture(t, fiveProjectNotes())
	bare := runListInPTY(t, append(append([]string{}, args...), "list")...)
	explicit := runListInPTY(t, append(append([]string{}, args...), "list", "--sort", "modified", "--reverse")...)
	if bare != explicit {
		t.Fatalf("TTY bare list %q != explicit modified reverse %q", bare, explicit)
	}
	normalized := strings.ReplaceAll(bare, "\r\n", "\n")
	lines := listOutputLines(normalized)
	if len(lines) != len(fiveProjectsNewestFirst)+1 {
		t.Fatalf("TTY compact list lines = %q, want base header plus %d records", lines, len(fiveProjectsNewestFirst))
	}
	if wantHeader := "base: " + strings.TrimRight(repo, "/") + "/"; lines[0] != wantHeader {
		t.Fatalf("TTY compact list header = %q, want %q", lines[0], wantHeader)
	}
	if got := lines[1:]; !slices.Equal(got, fiveProjectsNewestFirst) {
		t.Fatalf("TTY compact list order = %q, want %q", got, fiveProjectsNewestFirst)
	}

	limitBare := runListInPTY(t, append(append([]string{}, args...), "list", "--limit", "2")...)
	limitExplicit := runListInPTY(t, append(append([]string{}, args...), "list", "--sort", "modified", "--reverse", "--limit", "2")...)
	if limitBare != limitExplicit {
		t.Fatalf("TTY limit two bare %q != explicit %q", limitBare, limitExplicit)
	}
	limitLines := listOutputLines(strings.ReplaceAll(limitBare, "\r\n", "\n"))
	if len(limitLines) != 3 || !slices.Equal(limitLines[1:], fiveProjectsNewestFirst[:2]) {
		t.Fatalf("TTY limit two lines = %q, want header plus %q", limitLines, fiveProjectsNewestFirst[:2])
	}
}
