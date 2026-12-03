package notebook

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCreateUsesDestinationCategoryTemplate(t *testing.T) {
	s := fixture(t)
	for _, dir := range []string{"misc", "work"} {
		if err := os.MkdirAll(filepath.Join(s.Repo, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.Repo, ".template.md"), []byte("root template\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Repo, "misc", ".template.md"), []byte("misc template\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Repo, "work", ".template.md"), []byte("work template\n"), 0600); err != nil {
		t.Fatal(err)
	}
	n, err := s.Create(context.Background(), NewOptions{Title: "Work", Category: "misc", Path: "work/item.md"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(n.Content, []byte("work template\n")) || bytes.Contains(n.Content, []byte("misc template\n")) {
		t.Fatalf("destination category template was not selected: %q", n.Content)
	}
	root, err := s.Create(context.Background(), NewOptions{Title: "Root", Category: "work", Path: "root.md"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(root.Content, []byte("root template\n")) {
		t.Fatalf("root fallback template was not selected: %q", root.Content)
	}
}

func TestParallelJournalAddsPreserveEveryEntry(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	if _, err := s.EnsureJournal(context.Background(), "2026-12-03", "UTC", now); err != nil {
		t.Fatal(err)
	}
	const count = 10
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.AddJournal(context.Background(), "2026-12-03", "UTC", "actions", "Entry "+string(rune('A'+i)), nil, now)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.Read(context.Background(), "journal/2026/12/2026-12-03.md")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		if !bytes.Contains(n.Content, []byte("Entry "+string(rune('A'+i)))) {
			t.Fatalf("journal entry %d was lost: %q", i, n.Content)
		}
	}
}

func TestParallelTagEditsPreserveEveryTag(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Tags", Path: "tags.md"})
	if err != nil {
		t.Fatal(err)
	}
	const count = 10
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.TagsEdit(context.Background(), n.ID, []string{"tag" + string(rune('a'+i))}, false)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Read(context.Background(), n.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		want := "tag" + string(rune('a'+i))
		found := false
		for _, tag := range got.Tags {
			if tag == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("tag %q was lost: %q", want, got.Tags)
		}
	}
}

func TestMoveValidatesBeforeChangingPaths(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Move", Path: "move.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(n.Path, []byte{0xff, 0xfe}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(context.Background(), n.ID, "moved.md"); err == nil {
		t.Fatal("invalid UTF-8 note moved")
	}
	if _, err := os.Stat(n.Path); err != nil {
		t.Fatalf("source disappeared after rejected move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Repo, "moved.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination changed after rejected move: %v", err)
	}
}

func TestMoveDoesNotClobberDestination(t *testing.T) {
	s := fixture(t)
	source, err := s.Create(context.Background(), NewOptions{Title: "Source", Path: "source.md"})
	if err != nil {
		t.Fatal(err)
	}
	destination, err := s.Create(context.Background(), NewOptions{Title: "Destination", Path: "destination.md"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(context.Background(), source.ID, destination.ID); err == nil {
		t.Fatal("move replaced occupied destination")
	}
	if _, err := os.Stat(source.Path); err != nil {
		t.Fatalf("source disappeared after rejected move: %v", err)
	}
	got, err := os.ReadFile(destination.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(got, []byte("# Destination")) {
		t.Fatalf("destination changed after rejected move: %q", got)
	}
}

func TestSymlinkedNotebookRootUsesCanonicalDiscovery(t *testing.T) {
	realRepo := filepath.Join(t.TempDir(), "repo")
	aliasRepo := filepath.Join(t.TempDir(), "alias")
	real := New(realRepo, filepath.Join(t.TempDir(), "real-state"))
	if _, err := real.Create(context.Background(), NewOptions{Title: "Canonical", Path: "work/note.md"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realRepo, aliasRepo); err != nil {
		t.Fatal(err)
	}
	alias := New(aliasRepo, filepath.Join(t.TempDir(), "alias-state"))
	items, err := alias.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "work/note.md" {
		t.Fatalf("symlink-root list = %#v", items)
	}
	canonicalPath := filepath.Join(realRepo, "work", "note.md")
	n, err := alias.Read(context.Background(), canonicalPath)
	if err != nil {
		t.Fatal(err)
	}
	if n.ID != "work/note.md" {
		t.Fatalf("canonical absolute read ID = %q", n.ID)
	}
	queried, err := alias.Query(context.Background(), Query{Category: "work/"})
	if err != nil || len(queried) != 1 || queried[0].ID != n.ID {
		t.Fatalf("symlink-root query = %#v, %v", queried, err)
	}
}

func TestAbsoluteInternalSymlinkPathsRemainRejected(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Inside", Path: "inside.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("inside.md", filepath.Join(s.Repo, "internal-link.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(context.Background(), filepath.Join(s.Repo, "internal-link.md")); err == nil {
		t.Fatal("absolute internal symlink path was accepted")
	}
	if err := os.MkdirAll(filepath.Join(s.Repo, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	work, err := s.Create(context.Background(), NewOptions{Title: "Work", Path: "work/a.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("work", filepath.Join(s.Repo, "alias-dir")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(context.Background(), filepath.Join(s.Repo, "alias-dir", "a.md")); err == nil {
		t.Fatal("absolute internal symlink directory was accepted")
	}
	if _, err := s.Read(context.Background(), work.Path); err != nil {
		t.Fatalf("control read unexpectedly failed: %v", err)
	}
	n, err = s.Read(context.Background(), n.Path)
	if err != nil || n.ID != "inside.md" {
		t.Fatalf("direct note read failed after symlink checks: %#v, %v", n, err)
	}
}

func TestDeleteWaitsForSerializedMutation(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Locked", Path: "locked.md"})
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	mutateDone := make(chan error, 1)
	go func() {
		mutateDone <- s.Mutate(context.Background(), n.ID, func(content []byte) ([]byte, error) {
			close(started)
			<-release
			return append(content, []byte("changed\n")...), nil
		})
	}()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	deleteErr := s.Delete(ctx, n.ID)
	cancel()
	if !errors.Is(deleteErr, context.DeadlineExceeded) {
		close(release)
		<-mutateDone
		t.Fatalf("delete did not wait for the transform lock: %v", deleteErr)
	}
	close(release)
	if err := <-mutateDone; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(context.Background(), n.ID); err != nil {
		t.Fatalf("serialized transform lost note: %v", err)
	}
}

func TestPinnedParentSurvivesPathReplacement(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Pinned", Path: "work/note.md"})
	if err != nil {
		t.Fatal(err)
	}
	parent, name, err := s.openParentFD(n.ID, "note")
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()

	work := filepath.Join(s.Repo, "work")
	oldWork := filepath.Join(s.Repo, "work-old")
	if err := os.Rename(work, oldWork); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	replacement := []byte("replacement\n")
	if err := os.WriteFile(filepath.Join(work, "note.md"), replacement, 0600); err != nil {
		t.Fatal(err)
	}

	f, err := openAt(parent, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := readOpenedRegular(f, "note")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, n.Content) {
		t.Fatalf("pinned parent followed replacement path: got %q, want %q", got, n.Content)
	}
	current, err := os.ReadFile(filepath.Join(work, "note.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(current, replacement) {
		t.Fatalf("replacement note changed: %q", current)
	}
}
