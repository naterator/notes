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

func TestMutateCopiesCallbackInput(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Original", Path: "original.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Mutate(context.Background(), n.ID, func(content []byte) ([]byte, error) {
		content[0] = '#'
		content[2] = 'C'
		return content, nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(n.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "# Criginal\n\n" {
		t.Fatalf("in-place mutation was not saved: %q", got)
	}
}

func TestMutateReportsExternalWriteAfterCallback(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Original", Path: "original.md"})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Mutate(context.Background(), n.ID, func(content []byte) ([]byte, error) {
		content[2] = 'C'
		if writeErr := os.WriteFile(n.Path, []byte("# External\n\n"), 0600); writeErr != nil {
			t.Fatal(writeErr)
		}
		return content, nil
	})
	if !errors.Is(err, ErrChanged) {
		t.Fatalf("external write was not reported: %v", err)
	}
	got, err := os.ReadFile(n.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte("# External\n\n")) {
		t.Fatalf("external write was overwritten: %q", got)
	}
}

func TestMutateUnchangedCallbackIsNoOp(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Original", Path: "original.md"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(n.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Mutate(context.Background(), n.ID, func(content []byte) ([]byte, error) {
		content[2] = 'C'
		content[2] = 'O'
		return content, nil
	}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(n.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Fatalf("unchanged callback rewrote note: before %q after %q", before, after)
	}
}

func TestMutationRejectsSymlinkedParentWithoutTouchingOutside(t *testing.T) {
	s := fixture(t)
	realParent := filepath.Join(s.Repo, "nested")
	outside := t.TempDir()
	if err := os.MkdirAll(realParent, 0700); err != nil {
		t.Fatal(err)
	}
	n, err := s.Create(context.Background(), NewOptions{Title: "Original", Path: "nested/original.md"})
	if err != nil {
		t.Fatal(err)
	}
	outsideNote := filepath.Join(outside, "original.md")
	if err := os.WriteFile(outsideNote, []byte("# Outside\n"), 0600); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(s.Repo, "nested-real")
	if err := os.Rename(realParent, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, realParent); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(context.Background(), n.ID, n.Revision(), []byte("# Replacement\n")); err == nil {
		t.Fatal("save followed symlinked parent")
	}
	if err := s.DeleteIfUnchanged(context.Background(), n.ID, n.Revision()); err == nil {
		t.Fatal("delete followed symlinked parent")
	}
	got, err := os.ReadFile(outsideNote)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte("# Outside\n")) {
		t.Fatalf("outside note was modified: %q", got)
	}
}

func TestImplicitTemplateSymlinkDoesNotReadOutside(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(filepath.Join(s.Repo, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "template.md")
	if err := os.WriteFile(outside, []byte("outside\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.Repo, "work", ".template.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(context.Background(), NewOptions{Title: "No escape", Category: "work", Path: "work/new.md"}); err == nil {
		t.Fatal("implicit template followed symlink outside notebook")
	}
	got, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte("outside\n")) {
		t.Fatalf("outside template was modified: %q", got)
	}
}

func TestMutationRejectsNonRegularTargets(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(s.Repo, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Repo, "pipe.md")
	if err := makeFIFO(path); err != nil {
		if errors.Is(err, errFIFOUnsupported) {
			t.Skip("FIFO tests are unavailable on this platform")
		}
		t.Fatal(err)
	}
	if err := s.Save(context.Background(), "pipe.md", [32]byte{}, []byte("replacement")); err == nil || !strings.Contains(err.Error(), "not a regular note") {
		t.Fatalf("Save accepted FIFO: %v", err)
	}
	if err := s.DeleteIfUnchanged(context.Background(), "pipe.md", [32]byte{}); err == nil || !strings.Contains(err.Error(), "not a regular note") {
		t.Fatalf("DeleteIfUnchanged accepted FIFO: %v", err)
	}
	root, err := os.OpenRoot(s.Repo)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := atomicReplace(root, "pipe.md", []byte("replacement"), 0600, [32]byte{}); err == nil || !strings.Contains(err.Error(), "not a regular note") {
		t.Fatalf("atomic save revision check accepted FIFO: %v", err)
	}
}

func TestImplicitTemplatesStayInsideNotebookAndAreRegular(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(s.Repo, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("outside\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.Repo, ".template.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(context.Background(), NewOptions{Title: "Escaped"}); err == nil || !strings.Contains(err.Error(), "symlink template path") {
		t.Fatalf("implicit symlink template accepted: %v", err)
	}
	if err := os.Remove(filepath.Join(s.Repo, ".template.md")); err != nil {
		t.Fatal(err)
	}
	if err := makeFIFO(filepath.Join(s.Repo, ".template.md")); err != nil {
		if errors.Is(err, errFIFOUnsupported) {
			t.Skip("FIFO tests are unavailable on this platform")
		}
		t.Fatal(err)
	}
	if _, err := s.Create(context.Background(), NewOptions{Title: "Pipe"}); err == nil || !strings.Contains(err.Error(), "not a regular template") {
		t.Fatalf("implicit FIFO template accepted: %v", err)
	}
}

func TestExplicitTemplateMayBeOutsideNotebook(t *testing.T) {
	s := fixture(t)
	template := filepath.Join(t.TempDir(), "template.md")
	if err := os.WriteFile(template, []byte("from external template\n"), 0600); err != nil {
		t.Fatal(err)
	}
	n, err := s.Create(context.Background(), NewOptions{Title: "External", Path: "external.md", Template: template})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(n.Content, []byte("from external template\n")) {
		t.Fatalf("explicit external template was not used: %q", n.Content)
	}
}
