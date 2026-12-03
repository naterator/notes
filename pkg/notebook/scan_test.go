package notebook

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestListReturnsHealthyNotesAndScanIssues(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(filepath.Join(s.Repo, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Repo, "good.md"), []byte("# Good\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Repo, "work", "bad.md"), []byte{0xff, 0xfe}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := makeFIFO(filepath.Join(s.Repo, "work", "pipe.md")); err != nil {
		if errors.Is(err, errFIFOUnsupported) {
			t.Skip("FIFO tests are unavailable on this platform")
		}
		t.Fatal(err)
	}

	items, err := s.List(context.Background())
	var scanErr *ScanError
	if !errors.As(err, &scanErr) {
		t.Fatalf("List error = %v, want ScanError", err)
	}
	if len(items) != 1 || items[0].ID != "good.md" {
		t.Fatalf("healthy items = %#v", items)
	}
	if len(scanErr.Issues) != 2 || scanErr.Issues[0].ID != "work/bad.md" || scanErr.Issues[1].ID != "work/pipe.md" {
		t.Fatalf("scan issues = %#v", scanErr.Issues)
	}
	if !strings.Contains(scanErr.Error(), "work/bad.md") || !strings.Contains(scanErr.Error(), "work/pipe.md") {
		t.Fatalf("scan diagnostics = %q", scanErr)
	}
}

func TestQueryReturnsFilteredHealthyNotesAndScanIssues(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(s.Repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Repo, "good.md"), []byte("# Good\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Repo, "bad.md"), []byte{0xff}, 0600); err != nil {
		t.Fatal(err)
	}
	items, err := s.Query(context.Background(), Query{Matcher: regexp.MustCompile("Good")})
	var scanErr *ScanError
	if !errors.As(err, &scanErr) {
		t.Fatalf("Query error = %v, want ScanError", err)
	}
	if len(items) != 1 || items[0].ID != "good.md" {
		t.Fatalf("query items = %#v", items)
	}
}

func TestListPropagatesCancellation(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(s.Repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Repo, "good.md"), []byte("# Good\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	items, err := s.List(ctx)
	if !errors.Is(err, context.Canceled) || items != nil {
		t.Fatalf("List cancellation = %#v, %v", items, err)
	}
}

func TestListRetainsSiblingsWhenSubdirectoryCannotBeRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permission checks are not reliable on this platform or as root")
	}
	s := fixture(t)
	if err := os.MkdirAll(s.Repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Repo, "good.md"), []byte("# Good\n"), 0600); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(s.Repo, "blocked")
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "hidden.md"), []byte("# Hidden\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(blocked, 0700)

	items, err := s.List(context.Background())
	var scanErr *ScanError
	if !errors.As(err, &scanErr) {
		t.Fatalf("List error = %v, want ScanError", err)
	}
	if len(items) != 1 || items[0].ID != "good.md" {
		t.Fatalf("healthy siblings = %#v", items)
	}
	if len(scanErr.Issues) != 1 || scanErr.Issues[0].ID != "blocked" {
		t.Fatalf("directory scan issues = %#v", scanErr.Issues)
	}
}

func TestListPropagatesRootFailure(t *testing.T) {
	s := fixture(t)
	if err := os.WriteFile(s.Repo, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	items, err := s.List(context.Background())
	if err == nil || items != nil || !strings.Contains(err.Error(), "not a notebook directory") {
		t.Fatalf("root failure = %#v, %v", items, err)
	}
}
