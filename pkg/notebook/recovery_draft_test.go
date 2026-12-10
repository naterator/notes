package notebook

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveRecoveryDraftRecordsSourceRevisionAndExactDigest(t *testing.T) {
	s := fixture(t)
	original, err := s.Create(context.Background(), NewOptions{
		Title: "Draft source",
		Path:  "work/meeting.md",
		Stdin: []byte("# Original\r\nold body"),
	})
	if err != nil {
		t.Fatal(err)
	}
	draft := []byte("# Local draft\r\nnew body")
	bundle, err := s.SaveRecoveryDraft(context.Background(), original.ID, original.Revision(), draft)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Operation != recoveryOperationDraft || bundle.Notebook == "" || len(bundle.Entries) != 1 {
		t.Fatalf("draft bundle metadata = %#v", bundle)
	}
	entry := bundle.Entries[0]
	if entry.ID != original.ID || entry.Revision == "" || entry.Digest == "" || entry.Revision == entry.Digest {
		t.Fatalf("draft source/digest metadata = %#v", entry)
	}
	if got, err := os.ReadFile(bundle.EntryPath(original.ID)); err != nil || !bytes.Equal(got, draft) {
		t.Fatalf("draft bytes = %q, %v; want %q", got, err, draft)
	}
	loadedByPath, err := LoadRecoveryBundle(bundle.EntryPath(original.ID))
	if err != nil {
		t.Fatal(err)
	}
	if loadedByPath.Operation != recoveryOperationDraft || loadedByPath.ManifestPath != bundle.ManifestPath {
		t.Fatalf("load by draft path = %#v", loadedByPath)
	}
	loadedByDir, err := LoadRecoveryBundle(bundle.Directory)
	if err != nil {
		t.Fatal(err)
	}
	if loadedByDir.Entries[0].Digest != entry.Digest || loadedByDir.Entries[0].Revision != entry.Revision {
		t.Fatalf("load by bundle directory lost metadata: %#v", loadedByDir.Entries[0])
	}
	unrelated := filepath.Join(bundle.Directory, "unrelated.md")
	if err := os.WriteFile(unrelated, []byte("not the bundle bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRecoveryBundle(unrelated); !errors.Is(err, ErrRecoveryInvalid) {
		t.Fatalf("unrelated markdown accepted as draft bundle: %v", err)
	}
	if got, err := os.ReadFile(original.Path); err != nil || !bytes.Equal(got, original.Content) {
		t.Fatalf("draft preparation changed source: %q, %v", got, err)
	}

	if err := os.Remove(original.Path); err != nil {
		t.Fatal(err)
	}
	result := s.RestoreRecovery(context.Background(), loadedByDir)
	if len(result.Items) != 1 || result.Items[0].Status != BatchCompleted || result.Items[0].Err != nil {
		t.Fatalf("draft restore = %#v", result.Items)
	}
	got, err := os.ReadFile(original.Path)
	if err != nil || !bytes.Equal(got, draft) {
		t.Fatalf("restored draft bytes = %q, %v; want %q", got, err, draft)
	}
}

func TestSaveRecoveryDraftRestoresToFreeAlternateAndRefusesOccupied(t *testing.T) {
	s := fixture(t)
	original, err := s.Create(context.Background(), NewOptions{Title: "Alternate", Path: "same.md", Stdin: []byte("original\n")})
	if err != nil {
		t.Fatal(err)
	}
	draft := []byte("draft without final newline\r\nbody")
	bundle, err := s.SaveRecoveryDraft(context.Background(), original.ID, original.Revision(), draft)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreRecoveryEntry(context.Background(), bundle, original.ID, "same"); !errors.Is(err, ErrRecoveryDestinationOccupied) {
		t.Fatalf("occupied draft restore = %v, want ErrRecoveryDestinationOccupied", err)
	}
	restored, err := s.RestoreRecoveryEntry(context.Background(), bundle, original.ID, "recovered-copy")
	if err != nil {
		t.Fatal(err)
	}
	if restored.ID != "recovered-copy.md" {
		t.Fatalf("alternate draft ID = %q", restored.ID)
	}
	got, err := os.ReadFile(filepath.Join(s.Repo, "recovered-copy.md"))
	if err != nil || !bytes.Equal(got, draft) {
		t.Fatalf("alternate draft bytes = %q, %v; want %q", got, err, draft)
	}
	originalBytes, err := os.ReadFile(original.Path)
	if err != nil || !bytes.Equal(originalBytes, original.Content) {
		t.Fatalf("occupied original changed: %q, %v", originalBytes, err)
	}
	loaded, err := LoadRecoveryBundle(bundle.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Entries[0].Restored || loaded.Entries[0].RestoredTo != "recovered-copy.md" {
		t.Fatalf("alternate draft status = %#v", loaded.Entries[0])
	}
}

func TestSaveRecoveryDraftSeparatesSameIDsByNotebook(t *testing.T) {
	base := t.TempDir()
	state := filepath.Join(base, "state")
	first := New(filepath.Join(base, "first"), state)
	second := New(filepath.Join(base, "second"), state)
	firstNote, err := first.Create(context.Background(), NewOptions{Title: "Same", Path: "same.md", Stdin: []byte("first\n")})
	if err != nil {
		t.Fatal(err)
	}
	secondNote, err := second.Create(context.Background(), NewOptions{Title: "Same", Path: "same.md", Stdin: []byte("second\n")})
	if err != nil {
		t.Fatal(err)
	}
	firstBundle, err := first.SaveRecoveryDraft(context.Background(), firstNote.ID, firstNote.Revision(), []byte("first draft\n"))
	if err != nil {
		t.Fatal(err)
	}
	secondBundle, err := second.SaveRecoveryDraft(context.Background(), secondNote.ID, secondNote.Revision(), []byte("second draft\n"))
	if err != nil {
		t.Fatal(err)
	}
	if firstBundle.Notebook == secondBundle.Notebook || firstBundle.Directory == secondBundle.Directory {
		t.Fatalf("same-ID drafts collided: first=%#v second=%#v", firstBundle, secondBundle)
	}
	if firstBundle.Entries[0].ID != secondBundle.Entries[0].ID {
		t.Fatalf("same-ID drafts changed IDs: %q vs %q", firstBundle.Entries[0].ID, secondBundle.Entries[0].ID)
	}
	if firstBundle.Entries[0].Digest == secondBundle.Entries[0].Digest {
		t.Fatal("same-ID drafts unexpectedly share content digest")
	}
}

func TestSaveRecoveryDraftFailureLeavesNoBundle(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Failure", Path: "failure.md"})
	if err != nil {
		t.Fatal(err)
	}
	s.StateDir = filepath.Join(s.Repo, "state-inside")
	if _, err := s.SaveRecoveryDraft(context.Background(), note.ID, note.Revision(), []byte("draft")); err == nil || !strings.Contains(err.Error(), "outside the notebook") {
		t.Fatalf("invalid draft state accepted: %v", err)
	}
	if matches, err := filepath.Glob(filepath.Join(s.RecoveryDirectory(), "draft-*")); err != nil || len(matches) != 0 {
		t.Fatalf("failed draft left bundle directories: %v, %v", matches, err)
	}
	if _, err := s.SaveRecoveryDraft(context.Background(), note.ID, note.Revision(), []byte{0xff}); err == nil || !errors.Is(err, ErrRecoveryInvalid) {
		t.Fatalf("invalid UTF-8 draft = %v", err)
	}
}

func TestSaveRecoveryDraftDoesNotResolveReplacedTarget(t *testing.T) {
	s := fixture(t)
	original, err := s.Create(context.Background(), NewOptions{
		Title: "Replaced target",
		Path:  "work/replaced.md",
		Stdin: []byte("original\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("outside\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(original.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, original.Path); err != nil {
		t.Skipf("symlink setup unavailable: %v", err)
	}
	draft := []byte("draft after replacement\r\nwithout final newline")
	bundle, err := s.SaveRecoveryDraft(context.Background(), original.ID, original.Revision(), draft)
	if err != nil {
		t.Fatalf("save draft through replaced target: %v", err)
	}
	if bundle.Operation != recoveryOperationDraft || len(bundle.Entries) != 1 {
		t.Fatalf("replaced-target bundle = %#v", bundle)
	}
	occupied := s.RestoreRecovery(context.Background(), bundle)
	if len(occupied.Items) != 1 || occupied.Items[0].Status != BatchFailed || !errors.Is(occupied.Items[0].Err, ErrRecoveryDestinationOccupied) {
		t.Fatalf("symlink-occupied restore = %#v, want ErrRecoveryDestinationOccupied", occupied.Items)
	}
	restored, err := s.RestoreRecoveryEntry(context.Background(), bundle, original.ID, "recovered-after-symlink")
	if err != nil {
		t.Fatalf("alternate restore after symlink refusal: %v", err)
	}
	if restored.ID != "recovered-after-symlink.md" {
		t.Fatalf("alternate restore ID = %q", restored.ID)
	}
	linkInfo, err := os.Lstat(original.Path)
	if err != nil {
		t.Fatal(err)
	}
	if linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("draft save replaced symlink with %s", linkInfo.Mode())
	}
	got, err := os.ReadFile(bundle.EntryPath(original.ID))
	if err != nil || !bytes.Equal(got, draft) {
		t.Fatalf("replaced-target draft bytes = %q, %v; want %q", got, err, draft)
	}
	alternate, err := os.ReadFile(restored.Path)
	if err != nil || !bytes.Equal(alternate, draft) {
		t.Fatalf("alternate restored bytes = %q, %v; want %q", alternate, err, draft)
	}
}
