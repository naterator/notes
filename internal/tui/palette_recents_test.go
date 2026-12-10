//go:build !plan9

package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"testing"
)

func TestPaletteRecentsPersistPerNotebook(t *testing.T) {
	t.Parallel()

	stateDir := t.TempDir()
	notebooks := t.TempDir()
	notebookA := filepath.Join(notebooks, "a")
	notebookB := filepath.Join(notebooks, "b")
	if err := os.MkdirAll(notebookA, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(notebookB, 0700); err != nil {
		t.Fatal(err)
	}

	a := newPaletteRecentsStore(stateDir, notebookA)
	for _, id := range []string{"first", "second", "first"} {
		if err := a.RecordNote(id); err != nil {
			t.Fatalf("RecordNote(%q): %v", id, err)
		}
	}
	if err := a.RecordPick("  Open  ", "first"); err != nil {
		t.Fatalf("RecordPick: %v", err)
	}

	restarted := newPaletteRecentsStore(stateDir, notebookA)
	if got, want := restarted.RecentNotes(), []string{"first", "second"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("restarted notes = %v, want %v", got, want)
	}
	if got, ok := restarted.RememberedPick("OPEN"); !ok || got != "first" {
		t.Fatalf("restarted pick = %q, %v; want first, true", got, ok)
	}

	b := newPaletteRecentsStore(stateDir, notebookB)
	if len(b.RecentNotes()) != 0 {
		t.Fatalf("notebook B inherited notebook A recents: %v", b.RecentNotes())
	}
	if a.Path() == b.Path() {
		t.Fatal("different notebooks share a recents path")
	}
}

func TestPaletteRecentsCanonicalizesSymlinkedNotebook(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	realNotebook := filepath.Join(root, "real")
	linkNotebook := filepath.Join(root, "link")
	if err := os.MkdirAll(realNotebook, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realNotebook, linkNotebook); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if got, want := paletteRecentsPath(filepath.Join(root, "state"), realNotebook), paletteRecentsPath(filepath.Join(root, "state"), linkNotebook); got != want {
		t.Fatalf("real path = %q, symlink path = %q; want same", got, want)
	}
}

func TestPaletteRecentsMissingAndCorruptAreEmpty(t *testing.T) {
	t.Parallel()

	stateDir := t.TempDir()
	notebook := filepath.Join(t.TempDir(), "notebook")
	if err := os.MkdirAll(notebook, 0700); err != nil {
		t.Fatal(err)
	}
	missing := newPaletteRecentsStore(stateDir, notebook)
	if got := missing.Snapshot(); len(got.Notes) != 0 || len(got.Picks) != 0 {
		t.Fatalf("missing state = %#v, want empty", got)
	}

	if err := os.MkdirAll(filepath.Dir(missing.Path()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(missing.Path(), []byte("{not valid json"), 0600); err != nil {
		t.Fatal(err)
	}
	corrupt := newPaletteRecentsStore(stateDir, notebook)
	if got := corrupt.Snapshot(); len(got.Notes) != 0 || len(got.Picks) != 0 {
		t.Fatalf("corrupt state = %#v, want empty", got)
	}
	if err := corrupt.Load(); err != nil {
		t.Fatalf("Load corrupt state: %v; want nil", err)
	}
}

func TestPaletteRecentsNormalizesHandWrittenState(t *testing.T) {
	t.Parallel()

	stateDir := t.TempDir()
	notebook := filepath.Join(t.TempDir(), "notebook")
	if err := os.MkdirAll(notebook, 0700); err != nil {
		t.Fatal(err)
	}
	store := newPaletteRecentsStore(stateDir, notebook)
	if err := os.MkdirAll(filepath.Dir(store.Path()), 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"version":1,"notes":["a","a",""],"picks":{" Open ":" first ","bad":""},"pick_order":[" OPEN ","bad"]}`)
	if err := os.WriteFile(store.Path(), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if got, want := store.RecentNotes(), []string{"a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("normalized notes = %v, want %v", got, want)
	}
	if got, ok := store.RememberedPick("open"); !ok || got != "first" {
		t.Fatalf("normalized pick = %q, %v; want first, true", got, ok)
	}
	if got, want := store.Snapshot().PickOrder, []string{"open"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("normalized pick order = %v, want %v", got, want)
	}
}

func TestPaletteRecentsCapsPrunesAndWritesAtomically(t *testing.T) {
	t.Parallel()

	stateDir := t.TempDir()
	notebook := filepath.Join(t.TempDir(), "notebook")
	if err := os.MkdirAll(notebook, 0700); err != nil {
		t.Fatal(err)
	}
	store := newPaletteRecentsStore(stateDir, notebook)
	for i := 0; i < paletteRecentLimit+5; i++ {
		if err := store.RecordNote(strconv.Itoa(i)); err != nil {
			t.Fatalf("RecordNote(%d): %v", i, err)
		}
	}
	if got := store.RecentNotes(); len(got) != paletteRecentLimit || got[0] != "54" || got[len(got)-1] != "5" {
		t.Fatalf("capped recents = len %d, first %q, last %q; want len 50, first 54, last 5", len(got), got[0], got[len(got)-1])
	}
	if err := store.RecordPick("open", "54"); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordPick("edit", "missing"); err != nil {
		t.Fatal(err)
	}
	if err := store.Prune(func(id string) bool { return id != "missing" && id != "7" }); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if got, ok := store.RememberedPick("edit"); ok || got != "" {
		t.Fatalf("pruned pick = %q, %v; want empty, false", got, ok)
	}
	for _, id := range store.RecentNotes() {
		if id == "7" {
			t.Fatalf("pruned note still present: %v", store.RecentNotes())
		}
	}

	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := info.Mode().Perm(), os.FileMode(0600); runtime.GOOS != "windows" && got != want {
		t.Fatalf("state mode = %o, want %o", got, want)
	}
	data, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	var decoded paletteRecentsState
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("state is not valid JSON: %v", err)
	}
	tmpFiles, err := filepath.Glob(filepath.Join(filepath.Dir(store.Path()), ".palette-recents-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(tmpFiles) != 0 {
		t.Fatalf("atomic write left temporary files: %v", tmpFiles)
	}
}

func TestPaletteRecentsRollsBackFailedWrite(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "target")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	store := &paletteRecentsStore{path: path}
	if err := store.RecordNote("not-saved"); err == nil {
		t.Fatal("RecordNote unexpectedly wrote over a directory")
	}
	if got := store.RecentNotes(); len(got) != 0 {
		t.Fatalf("failed write changed in-memory state: %v", got)
	}
}
