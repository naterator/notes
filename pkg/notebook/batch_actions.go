package notebook

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/naterator/notes/internal/repolock"
)

// MoveRequest is one revision-checked move in MoveBatch. Expected must be the
// revision captured in the TUI preview or by the caller's preceding Read.
// Destination is the exact note path returned by ResolveMoveDestination.
type MoveRequest struct {
	Source      string
	Destination string
	Expected    [32]byte
}

// DeleteTarget is the immutable preview state for one note in a DeletePlan.
// Recovery is the corresponding exact-byte copy and durable status record.
type DeleteTarget struct {
	ID       string
	Revision [32]byte
	Recovery RecoveryEntry
}

// DeleteRequest is a revision captured by a preview or after a save-first
// prerequisite. PrepareDeleteIfUnchanged refuses to prepare any recovery
// bytes when one of these revisions no longer matches the notebook.
type DeleteRequest struct {
	ID       string
	Revision [32]byte
}

// DeletePlan is produced before a destructive batch begins. Its recovery
// bundle is fully written and verified before the plan is returned.
type DeletePlan struct {
	Notebook string
	Recovery RecoveryBundle
	Targets  []DeleteTarget
}

// ResolveMoveDestination applies the notes move destination contract without
// changing the notebook: a trailing slash or existing directory keeps the
// source basename, and an extensionless file name gains .md.
func (s *Store) ResolveMoveDestination(src, dst string) (string, error) {
	_, srcRel, err := s.Resolve(src)
	if err != nil {
		return "", err
	}
	destination, err := s.resolveMoveDestination(srcRel, dst)
	if err != nil {
		return "", err
	}
	_, destinationRel, err := s.Resolve(destination)
	if err != nil {
		return "", err
	}
	return destinationRel, nil
}

func (s *Store) resolveMoveDestination(srcRel, dst string) (string, error) {
	if dst == "" || hasControl(dst) {
		return "", fmt.Errorf("%w: invalid move destination", ErrInvalidInput)
	}
	raw := filepath.FromSlash(dst)
	trailing := strings.HasSuffix(dst, "/") || strings.HasSuffix(dst, "\\")
	clean := filepath.Clean(raw)
	existingDir := false
	probe := clean
	if !filepath.IsAbs(probe) {
		probe = filepath.Join(s.Repo, probe)
	}
	if info, statErr := os.Stat(probe); statErr == nil {
		existingDir = info.IsDir()
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return "", statErr
	}
	if trailing || existingDir {
		clean = filepath.Join(clean, filepath.Base(filepath.FromSlash(srcRel)))
	} else if filepath.Ext(clean) == "" {
		clean += ".md"
	}
	return clean, nil
}

// MoveIfUnchanged moves one regular note while holding the repository lock and
// checking Expected before linking or removing either path. The destination is
// never clobbered. It returns the exact validated bytes under the new ID.
func (s *Store) MoveIfUnchanged(ctx context.Context, src, dst string, expected [32]byte) (Note, error) {
	return s.move(ctx, src, dst, &expected, true)
}

func (s *Store) move(ctx context.Context, src, dst string, expected *[32]byte, resolveDestination bool) (Note, error) {
	if err := ctx.Err(); err != nil {
		return Note{}, err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer release()
	_, srcRel, err := s.Resolve(src)
	if err != nil {
		return Note{}, err
	}
	if resolveDestination {
		dst, err = s.resolveMoveDestination(srcRel, dst)
		if err != nil {
			return Note{}, err
		}
	}
	_, dstRel, err := s.Resolve(dst)
	if err != nil {
		return Note{}, err
	}
	return s.moveIfUnchangedLocked(srcRel, dstRel, expected)
}

func (s *Store) moveIfUnchangedLocked(srcRel, dstRel string, expected *[32]byte) (Note, error) {
	if srcRel == dstRel {
		return Note{}, fmt.Errorf("%w: source and destination are the same", ErrInvalidInput)
	}
	srcParent, srcName, err := s.openParentFD(srcRel, "source")
	if err != nil {
		return Note{}, notePathError(srcRel, err)
	}
	defer srcParent.Close()
	sourceStat, err := statAt(srcParent, srcName)
	if err != nil {
		return Note{}, notePathError(srcRel, err)
	}
	if !sourceStat.Mode().IsRegular() {
		return Note{}, fmt.Errorf("not a regular source: %s", srcRel)
	}
	sourceFile, openedSourceStat, _, err := openRegularAt(srcParent, srcName, "source")
	if err != nil {
		return Note{}, notePathError(srcRel, err)
	}
	defer sourceFile.Close()
	if !sameStat(sourceStat, openedSourceStat) {
		return Note{}, changedError("source note changed during move")
	}
	content, sourceInfo, err := readRegularFile(sourceFile, "source")
	if err != nil {
		return Note{}, notePathError(srcRel, err)
	}
	if !utf8.Valid(content) {
		return Note{}, fmt.Errorf("invalid UTF-8 note %s", srcRel)
	}
	if expected != nil && sha256.Sum256(content) != *expected {
		return Note{}, changedError("note changed on disk; review it before moving")
	}
	if err := os.MkdirAll(s.Repo, 0700); err != nil {
		return Note{}, err
	}
	dstParent, dstName, err := s.openParentFDCreate(dstRel, "destination")
	if err != nil {
		return Note{}, notePathError(dstRel, err)
	}
	defer dstParent.Close()
	currentSource, err := statAt(srcParent, srcName)
	if err != nil {
		return Note{}, notePathError(srcRel, err)
	}
	if !sameStat(sourceStat, currentSource) {
		return Note{}, changedError("source note changed during move")
	}
	if err := sourceReadChanged(sourceFile, sourceStat, sourceInfo, content); err != nil {
		return Note{}, notePathError(srcRel, err)
	}
	if err := os.Link(filepath.Join(srcParent.Name(), srcName), filepath.Join(dstParent.Name(), dstName)); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return Note{}, fmt.Errorf("destination note %s already exists: %w", dstRel, err)
		}
		return Note{}, fmt.Errorf("move %s to %s requires a hard link on the same filesystem: %w", srcRel, dstRel, err)
	}
	linkedStat, err := statAt(dstParent, dstName)
	if err != nil || !sameStat(sourceStat, linkedStat) {
		if err != nil {
			return Note{}, notePathError(dstRel, err)
		}
		return Note{}, changedError("destination note changed during move")
	}
	currentSource, err = statAt(srcParent, srcName)
	if err != nil || !sameStat(sourceStat, currentSource) {
		removeOwnedLink(dstParent, dstName, sourceStat)
		if err != nil {
			return Note{}, notePathError(srcRel, err)
		}
		return Note{}, changedError("source note changed during move")
	}
	if err := sourceReadChanged(sourceFile, sourceStat, sourceInfo, content); err != nil {
		removeOwnedLink(dstParent, dstName, sourceStat)
		return Note{}, notePathError(srcRel, err)
	}
	if err := srcParent.Remove(srcName); err != nil {
		removeOwnedLink(dstParent, dstName, sourceStat)
		return Note{}, notePathError(srcRel, err)
	}
	title, tags := readMetadata(content)
	if title == "" {
		title = filenameTitle(dstRel)
	}
	return Note{
		ID:         dstRel,
		Path:       filepath.Join(s.Repo, filepath.FromSlash(dstRel)),
		Title:      title,
		Category:   filepath.ToSlash(filepath.Dir(dstRel)),
		Tags:       tags,
		ModifiedAt: sourceInfo.ModTime(),
		Content:    content,
	}, nil
}

// MoveBatch applies revision-checked moves in request order. Duplicate source
// IDs are skipped after canonicalization, and a failure stops the batch while
// retaining explicit unattempted statuses for the remaining requests.
func (s *Store) MoveBatch(ctx context.Context, requests []MoveRequest) BatchResult {
	result := BatchResult{Items: make([]BatchItem, 0, len(requests))}
	seen := make(map[string]struct{}, len(requests))
	for i, request := range requests {
		_, id, resolveErr := s.Resolve(request.Source)
		if resolveErr != nil {
			result.Items = append(result.Items, BatchItem{ID: request.Source, Status: BatchFailed, Err: resolveErr})
			appendUnattempted(&result, requests[i+1:])
			break
		}
		if _, ok := seen[id]; ok {
			result.Items = append(result.Items, BatchItem{ID: id, Status: BatchSkipped, Err: fmt.Errorf("duplicate source ID")})
			continue
		}
		seen[id] = struct{}{}
		_, err := s.move(ctx, id, request.Destination, &request.Expected, false)
		if err != nil {
			result.Items = append(result.Items, BatchItem{ID: id, Status: BatchFailed, Err: err})
			appendUnattempted(&result, requests[i+1:])
			break
		}
		result.Items = append(result.Items, BatchItem{ID: id, Status: BatchCompleted})
	}
	return result
}

// PrepareDelete reads and verifies every unique ID, then writes and rereads
// every recovery copy and its manifest while the repository lock is held. If
// preparation fails, no notebook path has been removed.
func (s *Store) PrepareDelete(ctx context.Context, ids []string) (*DeletePlan, error) {
	return s.prepareDelete(ctx, ids, nil)
}

// PrepareDeleteIfUnchanged prepares a destructive plan from caller-captured
// revisions. It reads current bytes only to build the exact recovery copies;
// a revision mismatch returns ErrChanged before any recovery file is created.
func (s *Store) PrepareDeleteIfUnchanged(ctx context.Context, requests []DeleteRequest) (*DeletePlan, error) {
	if len(requests) == 0 {
		return nil, fmt.Errorf("%w: no notes selected", ErrInvalidInput)
	}
	ids := make([]string, 0, len(requests))
	expected := make(map[string][32]byte, len(requests))
	for _, request := range requests {
		ids = append(ids, request.ID)
		if _, ok := expected[request.ID]; !ok {
			expected[request.ID] = request.Revision
		}
	}
	return s.prepareDelete(ctx, ids, expected)
}

func (s *Store) prepareDelete(ctx context.Context, ids []string, expected map[string][32]byte) (*DeletePlan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: no notes selected", ErrInvalidInput)
	}
	release, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	notebookID, err := repolock.ID(s.Repo)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(ids))
	sources := make([]recoverySource, 0, len(ids))
	for _, rawID := range ids {
		_, id, err := s.Resolve(rawID)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		note, err := s.Read(ctx, id)
		if err != nil {
			return nil, err
		}
		if expected != nil {
			requested, ok := expected[rawID]
			if !ok {
				requested, ok = expected[id]
			}
			if !ok {
				return nil, fmt.Errorf("%w: no captured revision for %s", ErrInvalidInput, id)
			}
			if note.Revision() != requested {
				return nil, changedError("note changed on disk; review it before deleting")
			}
		}
		if !utf8.Valid(note.Content) {
			return nil, fmt.Errorf("invalid UTF-8 note %s", id)
		}
		sources = append(sources, recoverySource{ID: id, Content: append([]byte(nil), note.Content...), Digest: note.Revision()})
	}
	if len(sources) == 0 {
		return nil, fmt.Errorf("%w: no notes selected", ErrInvalidInput)
	}
	bundle, err := prepareRecoveryBundle(ctx, s, sources, notebookID)
	if err != nil {
		return nil, err
	}
	plan := &DeletePlan{Notebook: notebookID, Recovery: bundle, Targets: make([]DeleteTarget, len(bundle.Entries))}
	for i, entry := range bundle.Entries {
		revision, err := entry.revisionBytes()
		if err != nil {
			_ = os.RemoveAll(bundle.Directory)
			return nil, err
		}
		plan.Targets[i] = DeleteTarget{ID: entry.ID, Revision: revision, Recovery: entry}
	}
	return plan, nil
}

// DeletePrepared deletes the outstanding targets of a prepared plan. It
// verifies all recovery bytes before the first removal, then stops after the
// first failed item. Successful deletion state is persisted in the manifest,
// so a repeated call skips completed IDs rather than deleting a replacement.
func (s *Store) DeletePrepared(ctx context.Context, plan *DeletePlan) BatchResult {
	if plan == nil {
		return BatchResult{Items: []BatchItem{{Status: BatchFailed, Err: fmt.Errorf("%w: nil delete plan", ErrInvalidInput)}}}
	}
	result := BatchResult{Items: make([]BatchItem, 0, len(plan.Targets))}
	manifestPath := plan.Recovery.ManifestPath
	if manifestPath == "" {
		manifestPath = plan.Recovery.Directory
	}
	if err := ctx.Err(); err != nil {
		return failedPlanResult(plan, err)
	}
	release, err := s.lock(ctx)
	if err != nil {
		return failedPlanResult(plan, err)
	}
	defer release()
	bundle, err := LoadRecoveryBundle(manifestPath)
	if err != nil {
		return failedPlanResult(plan, err)
	}
	notebookID, err := repolock.ID(s.Repo)
	if err != nil {
		return failedPlanResult(plan, err)
	}
	if bundle.Operation != recoveryOperationDelete {
		return failedPlanResult(plan, fmt.Errorf("%w: delete requires a delete recovery bundle", ErrRecoveryInvalid))
	}
	if bundle.Notebook != notebookID || plan.Notebook != "" && plan.Notebook != notebookID {
		return failedPlanResult(plan, ErrRecoveryNotebook)
	}
	if err := validateRecoveryEntries(bundle.Directory, bundle.Operation, bundle.Entries); err != nil {
		return failedPlanResult(plan, err)
	}
	if err := ctx.Err(); err != nil {
		return failedPlanResult(plan, err)
	}
	plan.Recovery = bundle
	persist := func(index, targetIndex int, entry RecoveryEntry) error {
		bundle.Entries[index] = entry
		plan.Targets[targetIndex].Recovery = entry
		plan.Recovery = bundle
		return saveRecoveryBundle(&bundle)
	}
	for i, target := range plan.Targets {
		entryIndex, entry, ok := findRecoveryEntry(bundle.Entries, target.ID)
		if !ok {
			result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchFailed, Err: fmt.Errorf("%w: missing recovery entry for %s", ErrRecoveryInvalid, target.ID)})
			appendUnattemptedTargets(&result, plan.Targets[i+1:])
			break
		}
		revision, err := entry.revisionBytes()
		if err != nil || revision != target.Revision {
			if err == nil {
				err = fmt.Errorf("%w: revision changed in recovery manifest for %s", ErrRecoveryInvalid, target.ID)
			}
			result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchFailed, Err: err})
			appendUnattemptedTargets(&result, plan.Targets[i+1:])
			break
		}
		if entry.Deleted {
			result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchSkipped, Err: errors.New("already deleted by this recovery plan")})
			continue
		}
		if entry.Deleting {
			// A prior process may have unlinked the file after the write-ahead
			// status was persisted. Reconcile absence as completion, but never
			// treat a replacement or changed file as the old note.
			current, readErr := s.Read(context.WithoutCancel(ctx), target.ID)
			if errors.Is(readErr, os.ErrNotExist) {
				entry.Deleting = false
				entry.Deleted = true
				if saveErr := persist(entryIndex, i, entry); saveErr != nil {
					result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchCompleted, Err: fmt.Errorf("delete was already committed but recovery status was not persisted: %w", saveErr)})
					appendUnattemptedTargets(&result, plan.Targets[i+1:])
					return result
				}
				result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchCompleted})
				continue
			}
			if readErr != nil {
				result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchFailed, Err: readErr})
				appendUnattemptedTargets(&result, plan.Targets[i+1:])
				return result
			}
			if current.Revision() != revision {
				var changedErr error = changedError("note changed on disk; review it before deleting")
				entry.Deleting = false
				if saveErr := persist(entryIndex, i, entry); saveErr != nil {
					changedErr = fmt.Errorf("%w; recovery status was not persisted: %w", changedErr, saveErr)
				}
				result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchFailed, Err: changedErr})
				appendUnattemptedTargets(&result, plan.Targets[i+1:])
				return result
			}
			// The original file is still present and unchanged. Clear the
			// interrupted marker before retrying the write-ahead transition.
			entry.Deleting = false
			if saveErr := persist(entryIndex, i, entry); saveErr != nil {
				result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchFailed, Err: saveErr})
				appendUnattemptedTargets(&result, plan.Targets[i+1:])
				return result
			}
		}
		if err := ctx.Err(); err != nil {
			result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchFailed, Err: err})
			appendUnattemptedTargets(&result, plan.Targets[i+1:])
			break
		}
		entry.Deleting = true
		if err := persist(entryIndex, i, entry); err != nil {
			result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchFailed, Err: err})
			appendUnattemptedTargets(&result, plan.Targets[i+1:])
			break
		}
		if err := ctx.Err(); err != nil {
			entry.Deleting = false
			_ = persist(entryIndex, i, entry)
			result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchFailed, Err: err})
			appendUnattemptedTargets(&result, plan.Targets[i+1:])
			break
		}
		if err := s.deleteLocked(ctx, target.ID, &revision, false); err != nil {
			current, readErr := s.Read(context.WithoutCancel(ctx), target.ID)
			if errors.Is(readErr, os.ErrNotExist) {
				entry.Deleting = false
				entry.Deleted = true
				if saveErr := persist(entryIndex, i, entry); saveErr != nil {
					err = fmt.Errorf("delete may have committed but recovery status was not persisted: %w", saveErr)
					result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchCompleted, Err: err})
					appendUnattemptedTargets(&result, plan.Targets[i+1:])
					return result
				}
				result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchCompleted})
				continue
			}
			if readErr == nil && current.Revision() != revision {
				err = changedError("note changed on disk; review it before deleting")
			}
			if readErr == nil {
				entry.Deleting = false
				if saveErr := persist(entryIndex, i, entry); saveErr != nil {
					err = fmt.Errorf("%w; recovery status was not persisted: %v", err, saveErr)
				}
			}
			result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchFailed, Err: err})
			appendUnattemptedTargets(&result, plan.Targets[i+1:])
			break
		}
		entry.Deleted = true
		entry.Deleting = false
		if err := persist(entryIndex, i, entry); err != nil {
			result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchCompleted, Err: fmt.Errorf("delete committed but recovery status was not persisted: %w", err)})
			appendUnattemptedTargets(&result, plan.Targets[i+1:])
			break
		}
		result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchCompleted})
	}
	return result
}

// RestoreRecovery restores deleted entries to their original IDs using
// exclusive creation. Existing files, symlinks and non-regular destinations
// are never replaced. Partial progress is persisted in the manifest.
func (s *Store) RestoreRecovery(ctx context.Context, bundle RecoveryBundle) BatchResult {
	result := BatchResult{Items: make([]BatchItem, 0, len(bundle.Entries))}
	manifestPath := bundle.ManifestPath
	if manifestPath == "" {
		manifestPath = bundle.Directory
	}
	if err := ctx.Err(); err != nil {
		return failedBundleResult(bundle, err)
	}
	release, err := s.lock(ctx)
	if err != nil {
		return failedBundleResult(bundle, err)
	}
	defer release()
	loaded, err := LoadRecoveryBundle(manifestPath)
	if err != nil {
		return failedBundleResult(bundle, err)
	}
	notebookID, err := repolock.ID(s.Repo)
	if err != nil {
		return failedBundleResult(loaded, err)
	}
	if loaded.Operation != recoveryOperationDelete && loaded.Operation != recoveryOperationDraft {
		return failedBundleResult(loaded, fmt.Errorf("%w: unsupported recovery operation %q", ErrRecoveryInvalid, loaded.Operation))
	}
	if loaded.Notebook != notebookID {
		return failedBundleResult(loaded, ErrRecoveryNotebook)
	}
	if err := validateRecoveryEntries(loaded.Directory, loaded.Operation, loaded.Entries); err != nil {
		return failedBundleResult(loaded, err)
	}
	if err := ctx.Err(); err != nil {
		return failedBundleResult(loaded, err)
	}
	for i, entry := range loaded.Entries {
		if loaded.Operation == recoveryOperationDelete && entry.Deleting {
			result.Items = append(result.Items, BatchItem{ID: entry.ID, Status: BatchFailed, Err: fmt.Errorf("%w: %s", ErrRecoveryNotDeleted, entry.ID)})
			appendUnattempted(&result, recoveryEntriesToIDs(loaded.Entries[i+1:]))
			break
		}
		if loaded.Operation == recoveryOperationDelete && !entry.Deleted {
			result.Items = append(result.Items, BatchItem{ID: entry.ID, Status: BatchFailed, Err: fmt.Errorf("%w: %s", ErrRecoveryNotDeleted, entry.ID)})
			appendUnattempted(&result, recoveryEntriesToIDs(loaded.Entries[i+1:]))
			break
		}
		if entry.Restored {
			result.Items = append(result.Items, BatchItem{ID: entry.ID, Status: BatchSkipped, Err: errors.New("already restored by this recovery bundle")})
			continue
		}
		content, err := readRecoveryBytes(loaded, entry)
		if err != nil {
			result.Items = append(result.Items, BatchItem{ID: entry.ID, Status: BatchFailed, Err: err})
			appendUnattempted(&result, recoveryEntriesToIDs(loaded.Entries[i+1:]))
			break
		}
		committed, _, err := writeRestoredFile(ctx, s, entry, entry.ID, content)
		if err != nil && !committed {
			result.Items = append(result.Items, BatchItem{ID: entry.ID, Status: BatchFailed, Err: err})
			appendUnattempted(&result, recoveryEntriesToIDs(loaded.Entries[i+1:]))
			break
		}
		if err != nil && !errors.Is(err, ErrCommitted) {
			// A path was created, but its post-write bytes no longer match the
			// recovery copy. Do not mark it restored or hide the integrity
			// failure behind a retry-protection status.
			result.Items = append(result.Items, BatchItem{ID: entry.ID, Status: BatchFailed, Err: err})
			appendUnattempted(&result, recoveryEntriesToIDs(loaded.Entries[i+1:]))
			break
		}
		entry.Restored = true
		entry.RestoredTo = entry.ID
		loaded.Entries[i] = entry
		if saveErr := saveRecoveryBundle(&loaded); saveErr != nil {
			if err == nil {
				err = fmt.Errorf("restore committed but recovery status was not persisted: %w", saveErr)
			} else {
				err = fmt.Errorf("%w; recovery status was not persisted: %v", err, saveErr)
			}
			result.Items = append(result.Items, BatchItem{ID: entry.ID, Status: BatchCompleted, Err: err})
			appendUnattempted(&result, recoveryEntriesToIDs(loaded.Entries[i+1:]))
			break
		}
		result.Items = append(result.Items, BatchItem{ID: entry.ID, Status: BatchCompleted, Err: err})
	}
	return result
}

// RestoreRecoveryEntry restores one deleted recovery entry either to its
// original ID (when destination is empty) or to an explicitly chosen
// alternate destination. Both destinations use exclusive creation, and the
// manifest records the canonical path so a retry cannot duplicate the copy.
func (s *Store) RestoreRecoveryEntry(ctx context.Context, bundle RecoveryBundle, id, destination string) (Note, error) {
	manifestPath := bundle.ManifestPath
	if manifestPath == "" {
		manifestPath = bundle.Directory
	}
	if err := ctx.Err(); err != nil {
		return Note{}, err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer release()
	loaded, err := LoadRecoveryBundle(manifestPath)
	if err != nil {
		return Note{}, err
	}
	notebookID, err := repolock.ID(s.Repo)
	if err != nil {
		return Note{}, err
	}
	if loaded.Operation != recoveryOperationDelete && loaded.Operation != recoveryOperationDraft {
		return Note{}, fmt.Errorf("%w: unsupported recovery operation %q", ErrRecoveryInvalid, loaded.Operation)
	}
	if loaded.Notebook != notebookID {
		return Note{}, ErrRecoveryNotebook
	}
	if err := validateRecoveryEntries(loaded.Directory, loaded.Operation, loaded.Entries); err != nil {
		return Note{}, err
	}
	index, entry, ok := findRecoveryEntry(loaded.Entries, id)
	if !ok {
		return Note{}, fmt.Errorf("%w: missing recovery entry for %s", ErrRecoveryInvalid, id)
	}
	if loaded.Operation == recoveryOperationDelete && entry.Deleting {
		return Note{}, fmt.Errorf("%w: %s", ErrRecoveryNotDeleted, id)
	}
	if loaded.Operation == recoveryOperationDelete && !entry.Deleted {
		return Note{}, fmt.Errorf("%w: %s", ErrRecoveryNotDeleted, id)
	}
	if entry.Restored {
		return Note{}, fmt.Errorf("%w: %s", ErrRecoveryInvalid, id)
	}
	content, err := readRecoveryBytes(loaded, entry)
	if err != nil {
		return Note{}, err
	}
	if err := ctx.Err(); err != nil {
		return Note{}, err
	}
	if destination == "" {
		destination = entry.ID
	} else {
		destination, err = s.resolveMoveDestination(entry.ID, destination)
		if err != nil {
			return Note{}, err
		}
	}
	_, destination, err = s.Resolve(destination)
	if err != nil {
		if errors.Is(err, errSymlinkNotePath) {
			return Note{}, fmt.Errorf("%w: %s", ErrRecoveryDestinationOccupied, destination)
		}
		return Note{}, err
	}
	committed, note, err := writeRestoredFile(ctx, s, entry, destination, content)
	if err != nil && !committed {
		return note, err
	}
	entry.Restored = true
	entry.RestoredTo = destination
	loaded.Entries[index] = entry
	if saveErr := saveRecoveryBundle(&loaded); saveErr != nil {
		if err == nil {
			err = fmt.Errorf("restore committed but recovery status was not persisted: %w", saveErr)
		} else {
			err = fmt.Errorf("%w; recovery status was not persisted: %v", err, saveErr)
		}
	}
	return note, err
}

func appendUnattempted(result *BatchResult, requests []MoveRequest) {
	for _, request := range requests {
		result.Items = append(result.Items, BatchItem{ID: request.Source, Status: BatchUnattempted})
	}
}

func appendUnattemptedTargets(result *BatchResult, targets []DeleteTarget) {
	for _, target := range targets {
		result.Items = append(result.Items, BatchItem{ID: target.ID, Status: BatchUnattempted})
	}
}

func recoveryEntriesToIDs(entries []RecoveryEntry) []MoveRequest {
	requests := make([]MoveRequest, len(entries))
	for i, entry := range entries {
		requests[i] = MoveRequest{Source: entry.ID}
	}
	return requests
}

func failedPlanResult(plan *DeletePlan, err error) BatchResult {
	result := BatchResult{Items: make([]BatchItem, 0, len(plan.Targets))}
	if len(plan.Targets) == 0 {
		return BatchResult{Items: []BatchItem{{Status: BatchFailed, Err: err}}}
	}
	result.Items = append(result.Items, BatchItem{ID: plan.Targets[0].ID, Status: BatchFailed, Err: err})
	appendUnattemptedTargets(&result, plan.Targets[1:])
	return result
}

func failedBundleResult(bundle RecoveryBundle, err error) BatchResult {
	result := BatchResult{Items: make([]BatchItem, 0, len(bundle.Entries))}
	if len(bundle.Entries) == 0 {
		return BatchResult{Items: []BatchItem{{Status: BatchFailed, Err: err}}}
	}
	result.Items = append(result.Items, BatchItem{ID: bundle.Entries[0].ID, Status: BatchFailed, Err: err})
	appendUnattempted(&result, recoveryEntriesToIDs(bundle.Entries[1:]))
	return result
}
