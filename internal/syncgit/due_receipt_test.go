package syncgit

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanPollUsesRepositoryReceipt(t *testing.T) {
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "origin.git")
	git(t, "init", "--bare", "-b", "main", remote)
	client := clone(t, base, remote, "local")
	start := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	now := start
	client.Now = func() time.Time { return now }
	const interval = 5 * time.Minute
	wait, err := client.DueIn(t.Context(), interval)
	if err != nil || wait > 0 {
		t.Fatalf("unknown receipt should be due at the first scheduled check: %s, %v", wait, err)
	}
	if err := os.WriteFile(filepath.Join(client.Store.Repo, "hello.md"), []byte("# Hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.Sync(t.Context(), "initial", false); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ age, want time.Duration }{
		{-time.Minute, interval}, {time.Minute, 4 * time.Minute}, {5 * time.Minute, 0},
	} {
		now = start.Add(tc.age)
		wait, err := client.DueIn(t.Context(), interval)
		if err != nil || wait != tc.want {
			t.Fatalf("clean at age %s: wait=%s want %s, err=%v", tc.age, wait, tc.want, err)
		}
	}
	path, err := client.statusReceiptPath()
	if err != nil {
		t.Fatal(err)
	}
	head := git(t, "-C", client.Store.Repo, "rev-parse", "HEAD")
	for _, malformed := range []string{"bad date\n" + head, now.Format(time.RFC3339) + "\ninvalid revision"} {
		if err := os.WriteFile(path, []byte(malformed), 0600); err != nil {
			t.Fatal(err)
		}
		status, err := client.Status(t.Context())
		if err != nil || status.ReceiptKnown || !hasBlocker(status, "receipt_unknown") {
			t.Fatalf("invalid receipt reported as known: %+v, %v", status, err)
		}
		if wait, err := client.DueIn(t.Context(), interval); err != nil || wait > 0 {
			t.Fatalf("cannot recover by polling after an invalid receipt: %v, %v", wait, err)
		}
	}

}
