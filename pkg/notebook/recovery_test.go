package notebook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoveryRejectsStateInNotebook(t *testing.T) {
	repo := t.TempDir()
	external := t.TempDir()
	if err := os.Symlink(repo, filepath.Join(external, "recovery")); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{filepath.Join(repo, "state"), external} {
		s := New(repo, state)
		if path, err := s.SaveRecovery(t.Context(), "draft.md", []byte("private copy")); err == nil || !strings.Contains(err.Error(), "outside the notebook") || path != "" {
			t.Fatalf("recovery with state at %q: %q, %v", state, path, err)
		}
	}
	if err := filepath.WalkDir(repo, func(path string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			t.Errorf("unexpected notebook file %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
