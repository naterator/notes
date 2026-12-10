package notebook

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSlugRetainsUnicodeWordsAndValidUTF8(t *testing.T) {
	for _, test := range []struct {
		title string
		want  string
	}{
		{title: "Café résumé", want: "café-résumé"},
		{title: "研究ノート", want: "研究ノート"},
		{title: "  Café / résumé  ", want: "café-résumé"},
		{title: "!!!", want: "note"},
	} {
		t.Run(test.title, func(t *testing.T) {
			got := Slug(test.title)
			if got != test.want {
				t.Fatalf("Slug(%q) = %q, want %q", test.title, got, test.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("Slug(%q) returned invalid UTF-8 %q", test.title, got)
			}
		})
	}
}

func TestResolveReturnsOnDiskCaseSpelling(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(filepath.Join(s.Repo, "Work"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.Repo, "Work", "Upper.md")
	if err := os.WriteFile(path, []byte("# Upper\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const alternate = "work/upper.md"
	exact, err := s.Read(t.Context(), "Work/Upper.md")
	if err != nil || exact.ID != "Work/Upper.md" || exact.Path != path {
		t.Fatalf("exact note identity = (%q, %q), %v", exact.ID, exact.Path, err)
	}
	_, aliasErr := os.Stat(filepath.Join(s.Repo, filepath.FromSlash(alternate)))
	note, err := s.Read(t.Context(), alternate)
	if errors.Is(aliasErr, os.ErrNotExist) {
		if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), alternate) {
			t.Fatalf("case-sensitive alias error = %v, want %q and os.ErrNotExist", err, alternate)
		}
		return
	}
	if aliasErr != nil {
		t.Fatal(aliasErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if note.ID != exact.ID || note.Path != exact.Path {
		t.Fatalf("canonical note identity = (%q, %q), want (%q, %q)", note.ID, note.Path, exact.ID, exact.Path)
	}
	resolvedPath, resolvedID, err := s.Resolve("WORK/UPPER.MD")
	if err != nil {
		t.Fatal(err)
	}
	if resolvedID != note.ID || resolvedPath != path {
		t.Fatalf("Resolve case spelling = (%q, %q), want (%q, %q)", resolvedID, resolvedPath, note.ID, path)
	}
}

func TestResolveExactSpellingWinsOverFoldedHardlink(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(s.Repo, 0700); err != nil {
		t.Fatal(err)
	}
	exact := filepath.Join(s.Repo, "work.md")
	folded := filepath.Join(s.Repo, "Work.md")
	if err := os.WriteFile(exact, []byte("# Work\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(exact, folded); err != nil {
		if errors.Is(err, os.ErrExist) {
			t.Skip("filesystem folds the hardlink spelling")
		}
		t.Fatal(err)
	}
	_, got, err := s.Resolve("work.md")
	if err != nil {
		t.Fatal(err)
	}
	if got != "work.md" {
		t.Fatalf("Resolve exact spelling = %q, want work.md", got)
	}
}

func TestReadErrorIncludesNoteIDAndPreservesCause(t *testing.T) {
	s := fixture(t)
	_, err := s.Read(context.Background(), "work/missing.md")
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Read missing error = %v, want os.ErrNotExist", err)
	}
	if !strings.Contains(err.Error(), "work/missing.md") {
		t.Fatalf("Read missing error = %v, want note ID", err)
	}
}

func TestMutationErrorsNameMissingAndDuplicateIDs(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Existing", Path: "work/Existing.md"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(context.Background(), NewOptions{Title: "Duplicate", Path: note.ID}); !errors.Is(err, os.ErrExist) || !strings.Contains(err.Error(), note.ID) {
		t.Fatalf("duplicate create error = %v, want %q and os.ErrExist", err, note.ID)
	}
	if _, err := s.Move(context.Background(), "work/missing.md", "work/new.md"); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "work/missing.md") {
		t.Fatalf("missing move error = %v, want source ID and os.ErrNotExist", err)
	}
	if err := s.Delete(context.Background(), "work/missing.md"); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "work/missing.md") {
		t.Fatalf("missing delete error = %v, want note ID and os.ErrNotExist", err)
	}
	childID := note.ID + "/child.md"
	if _, err := s.Read(t.Context(), childID); err == nil || !strings.Contains(err.Error(), childID) {
		t.Fatalf("non-directory path error = %v, want note ID %q", err, childID)
	}
}
