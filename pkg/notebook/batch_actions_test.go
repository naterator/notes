package notebook

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestResolveMoveDestinationForms(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Source", Path: "work/source.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.Repo, "archive"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		dst  string
		want string
	}{
		{name: "trailing slash", dst: "new-dir/", want: "new-dir/source.md"},
		{name: "existing directory", dst: "archive", want: "archive/source.md"},
		{name: "missing extensionless file", dst: "new-archive", want: "new-archive.md"},
		{name: "extensionless file", dst: "archive/moved", want: "archive/moved.md"},
		{name: "explicit extension", dst: "archive/moved.md", want: "archive/moved.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ResolveMoveDestination(n.ID, tc.dst)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("destination = %q, want %q", got, tc.want)
			}
		})
	}
	if _, err := s.ResolveMoveDestination(n.ID, "archive/.hidden.md"); err == nil {
		t.Fatal("hidden destination was accepted")
	}
}

func TestMoveIfUnchangedChecksRevisionAndDoesNotClobber(t *testing.T) {
	s := fixture(t)
	source, err := s.Create(context.Background(), NewOptions{Title: "Source", Path: "source.md"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveIfUnchanged(context.Background(), source.ID, "archive/moved", source.Revision()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source remains after move: %v", err)
	}
	moved, err := s.Read(context.Background(), "archive/moved.md")
	if err != nil || !bytes.Equal(moved.Content, source.Content) {
		t.Fatalf("moved note = %q, %v", moved.Content, err)
	}

	stale, err := s.Create(context.Background(), NewOptions{Title: "Stale", Path: "stale.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(context.Background(), stale.ID, stale.Revision(), []byte("# External\n\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveIfUnchanged(context.Background(), stale.ID, "stale-moved.md", stale.Revision()); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale move = %v, want ErrChanged", err)
	}
	if _, err := os.Stat(stale.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Repo, "stale-moved.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale move created destination: %v", err)
	}

	destination, err := s.Create(context.Background(), NewOptions{Title: "Occupied", Path: "occupied.md"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveIfUnchanged(context.Background(), stale.ID, destination.ID, stale.Revision()); err == nil {
		t.Fatal("occupied destination was accepted")
	}
	got, err := os.ReadFile(destination.Path)
	if err != nil || !bytes.Equal(got, destination.Content) {
		t.Fatalf("occupied destination changed: %q, %v", got, err)
	}
}

func TestMoveBatchDeduplicatesAndStopsAfterFailure(t *testing.T) {
	s := fixture(t)
	first, err := s.Create(context.Background(), NewOptions{Title: "First", Path: "first.md"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Create(context.Background(), NewOptions{Title: "Second", Path: "second.md"})
	if err != nil {
		t.Fatal(err)
	}
	third, err := s.Create(context.Background(), NewOptions{Title: "Third", Path: "third.md"})
	if err != nil {
		t.Fatal(err)
	}
	result := s.MoveBatch(context.Background(), []MoveRequest{
		{Source: first.ID, Destination: "one.md", Expected: first.Revision()},
		{Source: first.ID, Destination: "ignored.md", Expected: first.Revision()},
		{Source: second.ID, Destination: "two.md", Expected: [32]byte{1}},
		{Source: third.ID, Destination: "three.md", Expected: third.Revision()},
	})
	if len(result.Items) != 4 || result.Items[0].Status != BatchCompleted || result.Items[1].Status != BatchSkipped || result.Items[2].Status != BatchFailed || result.Items[3].Status != BatchUnattempted {
		t.Fatalf("batch statuses = %#v", result.Items)
	}
	if got := result.CompletedIDs(); len(got) != 1 || got[0] != first.ID {
		t.Fatalf("completed IDs = %#v", got)
	}
	if _, err := os.Stat(filepath.Join(s.Repo, "three.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unattempted move ran: %v", err)
	}
}

func TestPrepareDeleteDeduplicatesAndWritesVerifiedRecovery(t *testing.T) {
	s := fixture(t)
	a, err := s.Create(context.Background(), NewOptions{Title: "A", Path: "a.md", Stdin: []byte("A bytes\n")})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(context.Background(), NewOptions{Title: "B", Path: "b.md", Stdin: []byte("B bytes\n")})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PrepareDelete(context.Background(), []string{"a.md", "a.md", "b.md"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Targets) != 2 || plan.Targets[0].ID != a.ID || plan.Targets[1].ID != b.ID {
		t.Fatalf("delete targets = %#v", plan.Targets)
	}
	if rel, err := filepath.Rel(s.Repo, plan.Recovery.Directory); err != nil || rel == "." || !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("recovery bundle is inside notebook: %q, %v", rel, err)
	}
	for _, target := range plan.Targets {
		entry := target.Recovery
		content, err := os.ReadFile(filepath.Join(plan.Recovery.Directory, entry.Bytes))
		if err != nil {
			t.Fatal(err)
		}
		var want []byte
		switch target.ID {
		case a.ID:
			want = a.Content
		case b.ID:
			want = b.Content
		}
		if !bytes.Equal(content, want) || entry.Deleted || entry.Restored {
			t.Fatalf("recovery entry %s = %#v content=%q", target.ID, entry, content)
		}
	}
	if _, err := os.Stat(a.Path); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareDeleteIfUnchangedChecksPreviewRevisionsBeforeRecovery(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Preview", Path: "preview.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(context.Background(), note.ID, note.Revision(), []byte("# Changed\n\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PrepareDeleteIfUnchanged(context.Background(), []DeleteRequest{{ID: note.ID, Revision: note.Revision()}}); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale preview = %v, want ErrChanged", err)
	}
	if _, err := os.Stat(note.Path); err != nil {
		t.Fatal(err)
	}

	current, err := s.Read(context.Background(), note.ID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PrepareDeleteIfUnchanged(context.Background(), []DeleteRequest{
		{ID: current.ID, Revision: current.Revision()},
		{ID: current.ID, Revision: current.Revision()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Targets) != 1 || plan.Targets[0].Revision != current.Revision() {
		t.Fatalf("revision-checked plan = %#v", plan.Targets)
	}
}

func TestDeletePreparedPartialProgressAndRetry(t *testing.T) {
	s := fixture(t)
	first, err := s.Create(context.Background(), NewOptions{Title: "First", Path: "first.md"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Create(context.Background(), NewOptions{Title: "Second", Path: "second.md"})
	if err != nil {
		t.Fatal(err)
	}
	third, err := s.Create(context.Background(), NewOptions{Title: "Third", Path: "third.md"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PrepareDelete(context.Background(), []string{first.ID, second.ID, third.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second.Path, []byte("# changed\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result := s.DeletePrepared(context.Background(), plan)
	if len(result.Items) != 3 || result.Items[0].Status != BatchCompleted || result.Items[1].Status != BatchFailed || result.Items[2].Status != BatchUnattempted {
		t.Fatalf("delete statuses = %#v", result.Items)
	}
	if _, err := os.Stat(first.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed delete left source: %v", err)
	}
	if _, err := os.Stat(third.Path); err != nil {
		t.Fatalf("unattempted delete removed source: %v", err)
	}
	// A retry uses a fresh preview, so the changed revision is deliberate and
	// the already-completed first item cannot be selected accidentally.
	retry, err := s.PrepareDelete(context.Background(), []string{second.ID, third.ID})
	if err != nil {
		t.Fatal(err)
	}
	retryResult := s.DeletePrepared(context.Background(), retry)
	if len(retryResult.CompletedIDs()) != 2 {
		t.Fatalf("retry completed IDs = %#v (%#v)", retryResult.CompletedIDs(), retryResult.Items)
	}
	if _, err := os.Stat(second.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retry left second note: %v", err)
	}
	if _, err := os.Stat(third.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retry left third note: %v", err)
	}
	secondCall := s.DeletePrepared(context.Background(), retry)
	for _, item := range secondCall.Items {
		if item.Status != BatchSkipped {
			t.Fatalf("retry protection status = %#v", secondCall.Items)
		}
	}
}

func TestDeletePreparedReconcilesWriteAheadAfterUnlink(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Interrupted", Path: "interrupted.md", Stdin: []byte("exact bytes\n")})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PrepareDelete(context.Background(), []string{note.ID})
	if err != nil {
		t.Fatal(err)
	}
	plan.Recovery.Entries[0].Deleting = true
	if err := saveRecoveryBundle(&plan.Recovery); err != nil {
		t.Fatal(err)
	}
	if result := s.RestoreRecovery(context.Background(), plan.Recovery); len(result.Items) != 1 || !errors.Is(result.Items[0].Err, ErrRecoveryNotDeleted) {
		t.Fatalf("restore during pending delete = %#v", result.Items)
	}
	if err := os.Remove(note.Path); err != nil {
		t.Fatal(err)
	}
	result := s.DeletePrepared(context.Background(), plan)
	if len(result.Items) != 1 || result.Items[0].Status != BatchCompleted || result.Items[0].Err != nil {
		t.Fatalf("reconciled delete = %#v", result.Items)
	}
	loaded, err := LoadRecoveryBundle(plan.Recovery.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Entries[0].Deleted || loaded.Entries[0].Deleting {
		t.Fatalf("reconciled status = %#v", loaded.Entries[0])
	}
	retry := s.DeletePrepared(context.Background(), plan)
	if len(retry.Items) != 1 || retry.Items[0].Status != BatchSkipped {
		t.Fatalf("reconciled retry = %#v", retry.Items)
	}
}

func TestDeletePreparedDoesNotDeleteReplacementAfterInterruptedUnlink(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Replacement", Path: "replacement.md", Stdin: []byte("original\n")})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PrepareDelete(context.Background(), []string{note.ID})
	if err != nil {
		t.Fatal(err)
	}
	plan.Recovery.Entries[0].Deleting = true
	if err := saveRecoveryBundle(&plan.Recovery); err != nil {
		t.Fatal(err)
	}
	replacement := []byte("replacement\n")
	if err := os.WriteFile(note.Path, replacement, 0600); err != nil {
		t.Fatal(err)
	}
	result := s.DeletePrepared(context.Background(), plan)
	if len(result.Items) != 1 || result.Items[0].Status != BatchFailed || !errors.Is(result.Items[0].Err, ErrChanged) {
		t.Fatalf("replacement delete = %#v", result.Items)
	}
	got, err := os.ReadFile(note.Path)
	if err != nil || !bytes.Equal(got, replacement) {
		t.Fatalf("replacement was changed or removed: %q, %v", got, err)
	}
	loaded, err := LoadRecoveryBundle(plan.Recovery.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Entries[0].Deleting {
		t.Fatalf("stale deleting marker remained after safe refusal: %#v", loaded.Entries[0])
	}
}

func TestDeletePreparationFailureLeavesOriginals(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Safe", Path: "safe.md"})
	if err != nil {
		t.Fatal(err)
	}
	s.StateDir = filepath.Join(s.Repo, "state-inside")
	if _, err := s.PrepareDelete(context.Background(), []string{note.ID}); err == nil || !strings.Contains(err.Error(), "outside the notebook") {
		t.Fatalf("inside recovery directory accepted: %v", err)
	}
	if got, err := os.ReadFile(note.Path); err != nil || !bytes.Equal(got, note.Content) {
		t.Fatalf("failed preparation changed original: %q, %v", got, err)
	}
}

func TestRestoreRecoveryIsExactAndRefusesOccupiedPath(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Restore", Path: "restore.md", Stdin: []byte("CRLF?\r\nlast")})
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte(nil), note.Content...)
	plan, err := s.PrepareDelete(context.Background(), []string{note.ID})
	if err != nil {
		t.Fatal(err)
	}
	if result := s.DeletePrepared(context.Background(), plan); len(result.CompletedIDs()) != 1 {
		t.Fatalf("delete result = %#v", result.Items)
	}
	if err := os.WriteFile(note.Path, []byte("# keep this occupant\n"), 0600); err != nil {
		t.Fatal(err)
	}
	occupied := s.RestoreRecovery(context.Background(), plan.Recovery)
	if len(occupied.Items) != 1 || occupied.Items[0].Status != BatchFailed || !errors.Is(occupied.Items[0].Err, ErrRecoveryDestinationOccupied) {
		t.Fatalf("occupied restore = %#v", occupied.Items)
	}
	if got, err := os.ReadFile(note.Path); err != nil || string(got) != "# keep this occupant\n" {
		t.Fatalf("occupied restore clobbered path: %q, %v", got, err)
	}
	if err := os.Remove(note.Path); err != nil {
		t.Fatal(err)
	}
	restored := s.RestoreRecovery(context.Background(), plan.Recovery)
	if len(restored.CompletedIDs()) != 1 || restored.Items[0].Err != nil {
		t.Fatalf("restore result = %#v", restored.Items)
	}
	got, err := os.ReadFile(note.Path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("restored bytes = %q, %v; want %q", got, err, want)
	}
	again := s.RestoreRecovery(context.Background(), plan.Recovery)
	if len(again.Items) != 1 || again.Items[0].Status != BatchSkipped {
		t.Fatalf("repeat restore was not skipped: %#v", again.Items)
	}
}

func TestRestoreRecoveryEntryUsesFreeAlternateDestination(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Alternate", Path: "alternate.md", Stdin: []byte("exact bytes\r\nlast")})
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte(nil), note.Content...)
	plan, err := s.PrepareDelete(context.Background(), []string{note.ID})
	if err != nil {
		t.Fatal(err)
	}
	if result := s.DeletePrepared(context.Background(), plan); len(result.CompletedIDs()) != 1 {
		t.Fatalf("delete result = %#v", result.Items)
	}
	if err := os.WriteFile(note.Path, []byte("occupied original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := s.RestoreRecoveryEntry(context.Background(), plan.Recovery, note.ID, "recovered-copy")
	if err != nil {
		t.Fatal(err)
	}
	if restored.ID != "recovered-copy.md" {
		t.Fatalf("alternate restore ID = %q", restored.ID)
	}
	got, err := os.ReadFile(filepath.Join(s.Repo, "recovered-copy.md"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("alternate bytes = %q, %v; want %q", got, err, want)
	}
	loaded, err := LoadRecoveryBundle(plan.Recovery.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Entries[0].Restored || loaded.Entries[0].RestoredTo != "recovered-copy.md" {
		t.Fatalf("alternate restore status = %#v", loaded.Entries[0])
	}
	original, err := os.ReadFile(note.Path)
	if err != nil || string(original) != "occupied original\n" {
		t.Fatalf("alternate restore changed original: %q, %v", original, err)
	}
	if _, err := s.RestoreRecoveryEntry(context.Background(), plan.Recovery, note.ID, "another-copy"); !errors.Is(err, ErrRecoveryInvalid) {
		t.Fatalf("repeat alternate restore = %v, want ErrRecoveryInvalid", err)
	}
}

func TestRestoreRecoveryEntrySerializesManifestUpdates(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Concurrent", Path: "concurrent.md", Stdin: []byte("exact bytes\n")})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PrepareDelete(context.Background(), []string{note.ID})
	if err != nil {
		t.Fatal(err)
	}
	if result := s.DeletePrepared(context.Background(), plan); len(result.CompletedIDs()) != 1 {
		t.Fatalf("delete result = %#v", result.Items)
	}
	type outcome struct {
		note Note
		err  error
	}
	results := make([]outcome, 2)
	var wg sync.WaitGroup
	for i, destination := range []string{"restore-a", "restore-b"} {
		wg.Add(1)
		go func(i int, destination string) {
			defer wg.Done()
			results[i].note, results[i].err = s.RestoreRecoveryEntry(context.Background(), plan.Recovery, note.ID, destination)
		}(i, destination)
	}
	wg.Wait()
	successes := 0
	winner := ""
	for _, result := range results {
		if result.err == nil || errors.Is(result.err, ErrCommitted) {
			successes++
			winner = result.note.ID
			continue
		}
		if !errors.Is(result.err, ErrRecoveryInvalid) {
			t.Fatalf("concurrent restore error = %v", result.err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent restore successes = %d, results = %#v", successes, results)
	}
	loaded, err := LoadRecoveryBundle(plan.Recovery.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Entries[0].RestoredTo != winner {
		t.Fatalf("manifest winner = %q, call winner = %q", loaded.Entries[0].RestoredTo, winner)
	}
	for _, destination := range []string{"restore-a.md", "restore-b.md"} {
		_, statErr := os.Stat(filepath.Join(s.Repo, destination))
		if destination == winner {
			if statErr != nil {
				t.Fatalf("winning restore %s missing: %v", destination, statErr)
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("losing restore %s unexpectedly exists: %v", destination, statErr)
		}
	}
}

func TestLoadRecoveryBundleRejectsTamperedBytes(t *testing.T) {
	s := fixture(t)
	note, err := s.Create(context.Background(), NewOptions{Title: "Tamper", Path: "tamper.md"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PrepareDelete(context.Background(), []string{note.ID})
	if err != nil {
		t.Fatal(err)
	}
	entry := plan.Recovery.Entries[0]
	if err := os.WriteFile(filepath.Join(plan.Recovery.Directory, entry.Bytes), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRecoveryBundle(plan.Recovery.ManifestPath); !errors.Is(err, ErrRecoveryInvalid) {
		t.Fatalf("tampered bundle = %v, want ErrRecoveryInvalid", err)
	}
	if _, err := os.Stat(note.Path); err != nil {
		t.Fatal(err)
	}
}
