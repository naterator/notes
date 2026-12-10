package notebook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/naterator/notes/internal/repolock"
)

const recoveryManifestVersion = 1

const (
	recoveryOperationDelete = "delete"
	recoveryOperationDraft  = "draft"
)

var (
	// ErrRecoveryDestinationOccupied means an exact restore refused to replace
	// an existing path. RestoreRecoveryEntry accepts a caller-selected free
	// alternate destination; the original ID is never overwritten by this API.
	ErrRecoveryDestinationOccupied = errors.New("recovery destination is occupied")
	// ErrRecoveryNotebook means that a recovery bundle belongs to a different
	// notebook than the Store receiving it.
	ErrRecoveryNotebook = errors.New("recovery bundle belongs to another notebook")
	// ErrRecoveryNotDeleted means that a recovery entry was prepared but its
	// corresponding delete did not complete.
	ErrRecoveryNotDeleted = errors.New("recovery entry was not deleted")
	// ErrRecoveryInvalid means that a manifest or recovery byte file failed its
	// integrity or containment checks.
	ErrRecoveryInvalid = errors.New("invalid recovery bundle")
)

// BatchStatus describes one item in a partial batch result.
type BatchStatus string

const (
	BatchCompleted   BatchStatus = "completed"
	BatchFailed      BatchStatus = "failed"
	BatchUnattempted BatchStatus = "unattempted"
	BatchSkipped     BatchStatus = "skipped"
)

// BatchItem is the result for one canonical notebook-relative note ID. Items
// remain in the caller's first-selected order.
type BatchItem struct {
	ID     string
	Status BatchStatus
	Err    error
}

// BatchResult records partial progress without collapsing a completed prefix
// and an unattempted suffix into one error. A failed item stops the operation;
// later items are marked BatchUnattempted.
type BatchResult struct {
	Items []BatchItem
}

// CompletedIDs returns IDs whose operation completed in this result. IDs that
// were already completed by an earlier retry are intentionally not included.
func (r BatchResult) CompletedIDs() []string {
	return r.ids(BatchCompleted)
}

// FailedIDs returns IDs whose operation was attempted and failed.
func (r BatchResult) FailedIDs() []string {
	return r.ids(BatchFailed)
}

// UnattemptedIDs returns IDs after the first failed or canceled item.
func (r BatchResult) UnattemptedIDs() []string {
	return r.ids(BatchUnattempted)
}

func (r BatchResult) ids(status BatchStatus) []string {
	ids := make([]string, 0)
	for _, item := range r.Items {
		if item.Status == status {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

// RecoveryBundle identifies an external, integrity-checked recovery bundle.
// Directory and ManifestPath are absolute paths returned by
// PrepareDelete/LoadRecoveryBundle. The bundle is outside Store.Repo.
type RecoveryBundle struct {
	Operation    string
	Directory    string
	ManifestPath string
	Notebook     string
	Entries      []RecoveryEntry
}

// RecoveryEntry is the durable record for one exact byte copy. Revision and
// Digest are lowercase SHA-256 hex strings. For a delete snapshot they are
// equal for this delete-bundle implementation. Both fields are recorded so
// the shared recovery format can distinguish original revisions from exact
// recovery-byte digests when editor drafts are added later.
type RecoveryEntry struct {
	ID         string `json:"id"`
	Revision   string `json:"revision,omitempty"`
	Digest     string `json:"digest"`
	Bytes      string `json:"bytes"`
	Deleting   bool   `json:"deleting,omitempty"`
	Deleted    bool   `json:"deleted"`
	Restored   bool   `json:"restored"`
	RestoredTo string `json:"restored_to,omitempty"`
}

type recoveryManifest struct {
	Version   int             `json:"version"`
	Operation string          `json:"operation"`
	Notebook  string          `json:"notebook"`
	CreatedAt time.Time       `json:"created_at"`
	Entries   []RecoveryEntry `json:"entries"`
}

type recoverySource struct {
	ID       string
	Content  []byte
	Revision [32]byte
	Digest   [32]byte
}

func (e RecoveryEntry) revisionBytes() ([32]byte, error) {
	return decodeRecoveryDigest(e.Revision)
}

func (e RecoveryEntry) digestBytes() ([32]byte, error) {
	return decodeRecoveryDigest(e.Digest)
}

func decodeRecoveryDigest(value string) ([32]byte, error) {
	var digest [32]byte
	b, err := hex.DecodeString(value)
	if err != nil || len(b) != len(digest) {
		return digest, fmt.Errorf("%w: invalid SHA-256 digest", ErrRecoveryInvalid)
	}
	copy(digest[:], b)
	return digest, nil
}

// RecoveryDirectory returns the configured parent directory for recovery
// bundles. It does not create the directory or resolve symbolic links.
func (s *Store) RecoveryDirectory() string { return filepath.Join(s.StateDir, "recovery") }

// EntryPath returns the exact-byte path for one entry in a recovery bundle.
// It is suitable for displaying a draft path to a user; the containing bundle
// directory or this path can later be passed to LoadRecoveryBundle.
func (b RecoveryBundle) EntryPath(id string) string {
	for _, entry := range b.Entries {
		if entry.ID == id {
			return filepath.Join(b.Directory, entry.Bytes)
		}
	}
	return ""
}

func (s *Store) recoveryRoot() (string, error) {
	root := s.RecoveryDirectory()
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	repo, err := filepath.Abs(s.Repo)
	if err != nil {
		return "", err
	}
	if resolved, resolveErr := filepath.EvalSymlinks(repo); resolveErr == nil {
		repo = resolved
	} else if !errors.Is(resolveErr, os.ErrNotExist) {
		return "", resolveErr
	}
	if inside, relErr := filepath.Rel(repo, root); relErr == nil && (inside == "." || (inside != ".." && !strings.HasPrefix(inside, ".."+string(filepath.Separator)))) {
		return "", fmt.Errorf("recovery directory must be outside the notebook: %s", root)
	}
	return root, nil
}

func writeRecoveryFile(dir, name string, content []byte) (string, error) {
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(path)
		}
	}()
	if n, err := f.Write(content); err != nil {
		_ = f.Close()
		return "", err
	} else if n != len(content) {
		_ = f.Close()
		return "", io.ErrShortWrite
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	remove = false
	return path, nil
}

func writeRecoveryManifest(bundleDir string, manifest recoveryManifest) (string, error) {
	b, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", err
	}
	b = append(b, '\n')
	tmp, err := os.CreateTemp(bundleDir, ".manifest-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	remove := true
	defer func() {
		if remove {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if n, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return "", err
	} else if n != len(b) {
		_ = tmp.Close()
		return "", io.ErrShortWrite
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	path := filepath.Join(bundleDir, "manifest.json")
	if err := os.Rename(tmpPath, path); err != nil {
		return "", err
	}
	remove = false
	if err := syncRecoveryDir(bundleDir); err != nil {
		return "", err
	}
	return path, nil
}

func prepareRecoveryBundle(ctx context.Context, s *Store, sources []recoverySource, notebookID string) (RecoveryBundle, error) {
	return prepareRecoveryBundleOperation(ctx, s, sources, notebookID, recoveryOperationDelete)
}

func prepareRecoveryBundleOperation(ctx context.Context, s *Store, sources []recoverySource, notebookID, operation string) (RecoveryBundle, error) {
	if operation != recoveryOperationDelete && operation != recoveryOperationDraft {
		return RecoveryBundle{}, fmt.Errorf("%w: unsupported recovery operation %q", ErrRecoveryInvalid, operation)
	}
	if err := ctx.Err(); err != nil {
		return RecoveryBundle{}, err
	}
	root, err := s.recoveryRoot()
	if err != nil {
		return RecoveryBundle{}, err
	}
	prefix := "delete-"
	if operation == recoveryOperationDraft {
		prefix = "draft-"
	}
	dir, err := os.MkdirTemp(root, prefix)
	if err != nil {
		return RecoveryBundle{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(dir)
		}
	}()
	entries := make([]RecoveryEntry, 0, len(sources))
	for i, source := range sources {
		if err := ctx.Err(); err != nil {
			return RecoveryBundle{}, err
		}
		if !utf8.Valid(source.Content) {
			return RecoveryBundle{}, fmt.Errorf("%w: recovery content for %s is not UTF-8", ErrRecoveryInvalid, source.ID)
		}
		digest := source.Digest
		if digest == [32]byte{} {
			digest = sha256.Sum256(source.Content)
		}
		name := fmt.Sprintf("%03d-%s.md", i, Slug(filenameTitle(source.ID)))
		path, err := writeRecoveryFile(dir, name, source.Content)
		if err != nil {
			return RecoveryBundle{}, fmt.Errorf("write recovery copy %s: %w", source.ID, err)
		}
		copyBytes, err := os.ReadFile(path)
		if err != nil {
			return RecoveryBundle{}, fmt.Errorf("verify recovery copy %s: %w", source.ID, err)
		}
		if !bytes.Equal(copyBytes, source.Content) || sha256.Sum256(copyBytes) != digest {
			return RecoveryBundle{}, fmt.Errorf("%w: recovery copy changed for %s", ErrRecoveryInvalid, source.ID)
		}
		revision := source.Revision
		if operation == recoveryOperationDelete && revision == [32]byte{} {
			revision = digest
		}
		revisionText := ""
		if revision != [32]byte{} {
			revisionText = hex.EncodeToString(revision[:])
		}
		entries = append(entries, RecoveryEntry{
			ID:       source.ID,
			Revision: revisionText,
			Digest:   hex.EncodeToString(digest[:]),
			Bytes:    filepath.Base(path),
		})
	}
	if err := ctx.Err(); err != nil {
		return RecoveryBundle{}, err
	}
	manifest := recoveryManifest{
		Version:   recoveryManifestVersion,
		Operation: operation,
		Notebook:  notebookID,
		CreatedAt: time.Now().UTC(),
		Entries:   entries,
	}
	manifestPath, err := writeRecoveryManifest(dir, manifest)
	if err != nil {
		return RecoveryBundle{}, fmt.Errorf("write recovery manifest: %w", err)
	}
	cleanup = false
	return RecoveryBundle{Operation: operation, Directory: dir, ManifestPath: manifestPath, Notebook: notebookID, Entries: entries}, nil
}

// SaveRecoveryDraft publishes an exact-byte editor draft together with its
// notebook identity, note ID, original revision (when known), and digest of
// the saved bytes. A zero originalRevision records that the source revision
// was unknown; it is distinct from the digest of the draft itself.
func (s *Store) SaveRecoveryDraft(ctx context.Context, id string, originalRevision [32]byte, content []byte) (RecoveryBundle, error) {
	if err := ctx.Err(); err != nil {
		return RecoveryBundle{}, err
	}
	// The editor already captured a canonical, repository-relative ID when it
	// opened the note. Do not resolve it again here: recovery is specifically
	// needed when the original path was removed, replaced, or became a
	// symlink. Validate the lexical ID only and leave the target untouched.
	if !validRecoveryID(id) {
		return RecoveryBundle{}, fmt.Errorf("%w: invalid recovery note ID %q", ErrRecoveryInvalid, id)
	}
	if !utf8.Valid(content) {
		return RecoveryBundle{}, fmt.Errorf("%w: recovery content is not UTF-8", ErrRecoveryInvalid)
	}
	notebookID, err := repolock.ID(s.Repo)
	if err != nil {
		return RecoveryBundle{}, err
	}
	source := recoverySource{ID: id, Content: append([]byte(nil), content...), Revision: originalRevision}
	source.Digest = sha256.Sum256(source.Content)
	return prepareRecoveryBundleOperation(ctx, s, []recoverySource{source}, notebookID, recoveryOperationDraft)
}

// LoadRecoveryBundle loads and validates a recovery manifest. It does not
// modify the notebook or the bundle, and it accepts either the manifest path
// or its containing directory.
func LoadRecoveryBundle(path string) (RecoveryBundle, error) {
	if path == "" {
		return RecoveryBundle{}, fmt.Errorf("%w: empty path", ErrRecoveryInvalid)
	}
	info, err := os.Stat(path)
	if err != nil {
		return RecoveryBundle{}, err
	}
	dir := path
	requestedBytes := ""
	if !info.IsDir() {
		if filepath.Base(path) != "manifest.json" {
			requestedBytes = path
		}
		candidateDir := filepath.Dir(path)
		candidateManifest := filepath.Join(candidateDir, "manifest.json")
		if manifestInfo, statErr := os.Stat(candidateManifest); statErr == nil && !manifestInfo.IsDir() {
			path = candidateManifest
			dir = candidateDir
		} else {
			return RecoveryBundle{}, fmt.Errorf("%w: recovery manifest not found beside %s", ErrRecoveryInvalid, path)
		}
	} else {
		path = filepath.Join(path, "manifest.json")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return RecoveryBundle{}, err
	}
	var manifest recoveryManifest
	if err := json.Unmarshal(b, &manifest); err != nil {
		return RecoveryBundle{}, fmt.Errorf("%w: manifest: %v", ErrRecoveryInvalid, err)
	}
	if manifest.Version != recoveryManifestVersion || (manifest.Operation != recoveryOperationDelete && manifest.Operation != recoveryOperationDraft) || manifest.Notebook == "" || len(manifest.Entries) == 0 {
		return RecoveryBundle{}, fmt.Errorf("%w: unsupported or empty manifest", ErrRecoveryInvalid)
	}
	if err := validateRecoveryEntries(dir, manifest.Operation, manifest.Entries); err != nil {
		return RecoveryBundle{}, err
	}
	if requestedBytes != "" {
		if manifest.Operation != recoveryOperationDraft || len(manifest.Entries) != 1 {
			return RecoveryBundle{}, fmt.Errorf("%w: a draft path must name a single draft bundle", ErrRecoveryInvalid)
		}
		requestedAbs, err := filepath.Abs(requestedBytes)
		if err != nil {
			return RecoveryBundle{}, err
		}
		expectedAbs, err := filepath.Abs(filepath.Join(dir, manifest.Entries[0].Bytes))
		if err != nil || filepath.Clean(requestedAbs) != filepath.Clean(expectedAbs) {
			return RecoveryBundle{}, fmt.Errorf("%w: path is not the bundle's exact-byte file", ErrRecoveryInvalid)
		}
	}
	return RecoveryBundle{Operation: manifest.Operation, Directory: dir, ManifestPath: path, Notebook: manifest.Notebook, Entries: manifest.Entries}, nil
}

func validateRecoveryEntries(dir, operation string, entries []RecoveryEntry) error {
	if operation != recoveryOperationDelete && operation != recoveryOperationDraft {
		return fmt.Errorf("%w: unsupported recovery operation %q", ErrRecoveryInvalid, operation)
	}
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if !validRecoveryID(entry.ID) || entry.Bytes == "" || strings.ContainsAny(entry.Bytes, `/\\`) || filepath.IsAbs(entry.Bytes) || entry.Bytes == "." || entry.Bytes == ".." {
			return fmt.Errorf("%w: invalid recovery entry path", ErrRecoveryInvalid)
		}
		if _, ok := seen[entry.ID]; ok {
			return fmt.Errorf("%w: duplicate recovery ID %s", ErrRecoveryInvalid, entry.ID)
		}
		seen[entry.ID] = struct{}{}
		digest, err := entry.digestBytes()
		if err != nil {
			return err
		}
		path := filepath.Join(dir, entry.Bytes)
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel != entry.Bytes || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
			return fmt.Errorf("%w: recovery bytes escape bundle", ErrRecoveryInvalid)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("%w: recovery bytes for %s: %v", ErrRecoveryInvalid, entry.ID, err)
		}
		if sha256.Sum256(b) != digest {
			return fmt.Errorf("%w: digest mismatch for %s", ErrRecoveryInvalid, entry.ID)
		}
		if digest == [32]byte{} {
			return fmt.Errorf("%w: empty digest for %s", ErrRecoveryInvalid, entry.ID)
		}
		if operation == recoveryOperationDelete {
			revision, err := entry.revisionBytes()
			if err != nil {
				return err
			}
			if revision == [32]byte{} || revision != digest {
				return fmt.Errorf("%w: revision/digest mismatch for %s", ErrRecoveryInvalid, entry.ID)
			}
		} else if entry.Revision != "" {
			if _, err := entry.revisionBytes(); err != nil {
				return err
			}
		}
	}
	return nil
}

func saveRecoveryBundle(bundle *RecoveryBundle) error {
	if bundle == nil {
		return fmt.Errorf("%w: nil recovery bundle", ErrRecoveryInvalid)
	}
	if bundle.Operation != recoveryOperationDelete && bundle.Operation != recoveryOperationDraft {
		return fmt.Errorf("%w: recovery bundle is not writable", ErrRecoveryInvalid)
	}
	manifest := recoveryManifest{
		Version:   recoveryManifestVersion,
		Operation: bundle.Operation,
		Notebook:  bundle.Notebook,
		CreatedAt: time.Now().UTC(),
		Entries:   bundle.Entries,
	}
	path, err := writeRecoveryManifest(bundle.Directory, manifest)
	if err != nil {
		return err
	}
	bundle.ManifestPath = path
	return nil
}

func readRecoveryBytes(bundle RecoveryBundle, entry RecoveryEntry) ([]byte, error) {
	path := filepath.Join(bundle.Directory, entry.Bytes)
	rel, err := filepath.Rel(bundle.Directory, path)
	if err != nil || rel != entry.Bytes {
		return nil, fmt.Errorf("%w: recovery bytes escape bundle", ErrRecoveryInvalid)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	digest, err := entry.digestBytes()
	if err != nil {
		return nil, err
	}
	if sha256.Sum256(b) != digest {
		return nil, fmt.Errorf("%w: digest mismatch for %s", ErrRecoveryInvalid, entry.ID)
	}
	return b, nil
}

func findRecoveryEntry(entries []RecoveryEntry, id string) (int, RecoveryEntry, bool) {
	for i, entry := range entries {
		if entry.ID == id {
			return i, entry, true
		}
	}
	return -1, RecoveryEntry{}, false
}

func syncRecoveryDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	_ = f.Sync()
	return nil
}

func validRecoveryID(id string) bool {
	if id == "" || !utf8.ValidString(id) || strings.ContainsRune(id, '\x00') || filepath.IsAbs(id) {
		return false
	}
	rel := filepath.FromSlash(id)
	if strings.ToLower(filepath.Ext(rel)) != ".md" {
		return false
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func writeRestoredFile(ctx context.Context, s *Store, entry RecoveryEntry, destination string, content []byte) (bool, Note, error) {
	_, rel, err := s.Resolve(destination)
	if errors.Is(err, errSymlinkNotePath) {
		return false, Note{}, fmt.Errorf("%w: %s", ErrRecoveryDestinationOccupied, destination)
	}
	if err != nil {
		return false, Note{}, err
	}
	parent, name, err := s.openParentFDCreate(rel, "restore")
	if err != nil {
		return false, Note{}, err
	}
	defer parent.Close()
	f, err := openAt(parent, name, notebookCreateFlags(), 0600)
	if errors.Is(err, os.ErrExist) {
		return false, Note{}, fmt.Errorf("%w: %s", ErrRecoveryDestinationOccupied, rel)
	}
	if err != nil {
		return false, Note{}, err
	}
	remove := true
	defer func() {
		if remove {
			_ = parent.Remove(name)
		}
	}()
	if n, err := f.Write(content); err != nil {
		_ = f.Close()
		return false, Note{}, err
	} else if n != len(content) {
		_ = f.Close()
		return false, Note{}, io.ErrShortWrite
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return false, Note{}, err
	}
	if err := f.Close(); err != nil {
		return false, Note{}, err
	}
	remove = false
	note, err := s.Read(context.WithoutCancel(ctx), rel)
	if err != nil {
		return true, Note{ID: rel, Path: filepath.Join(s.Repo, filepath.FromSlash(rel))}, fmt.Errorf("%w: %w", ErrCommitted, err)
	}
	if !bytes.Equal(note.Content, content) {
		return true, note, fmt.Errorf("%w: restored bytes changed for %s", ErrChanged, rel)
	}
	return true, note, nil
}
