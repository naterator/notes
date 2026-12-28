// Package notebook manages the Markdown files used by the Notes CLI and terminal editor.
package notebook

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/naterator/notes/internal/category"
	"github.com/naterator/notes/internal/repolock"
)

// Store accesses a local notebook. Use the same StateDir in cooperating
// processes to serialize writes to the same repository. Store operations do
// not read user preferences, initialize Git, or contact remotes.
type Store struct{ Repo, StateDir string }
type Note struct {
	ID         string    `json:"id"`
	Path       string    `json:"path"`
	Title      string    `json:"title"`
	Category   string    `json:"category"`
	Tags       []string  `json:"tags"`
	ModifiedAt time.Time `json:"modified_at"`
	Content    []byte    `json:"-"`
}

// New uses explicit repository and state directories. Pass absolute paths.
func New(repo, state string) *Store {
	return &Store{Repo: repo, StateDir: state}
}

// Revision identifies the exact Markdown read from disk. Pass it to Save
// or DeleteIfUnchanged to detect changes made since the read.
func (n Note) Revision() [32]byte { return sha256.Sum256(n.Content) }

// ErrChanged indicates that a note no longer matches the expected revision.
var ErrChanged = errors.New("note changed on disk")

// errSymlinkNotePath retains Resolve's established error text while allowing
// recovery code to classify a symlink destination as occupied without
// following it or matching an error string.
var errSymlinkNotePath = errors.New("symlink note path")

type symlinkNotePathError struct{ id string }

func (e symlinkNotePathError) Error() string { return fmt.Sprintf("symlink note path: %s", e.id) }
func (e symlinkNotePathError) Unwrap() error { return errSymlinkNotePath }

// ErrBusy indicates that a repository lock remained held until an operation's
// context ended. Store operations return an error that matches both ErrBusy
// and the context's cancellation or deadline error, allowing callers to
// retry contention without losing normal context semantics.
var ErrBusy = repolock.ErrBusy

// ErrCommitted indicates that a mutating operation reached its durable write
// but could not reload the resulting note for the caller. Callers must not
// repeat the mutation without first using the returned note ID to reconcile
// the result. The returned error also unwraps the reload failure.
var ErrCommitted = errors.New("notebook mutation committed")

// ScanIssue identifies a Markdown file or directory skipped during a
// notebook scan. The remaining healthy notes are still returned by List and
// Query alongside a ScanError containing these issues.
type ScanIssue struct {
	ID  string
	Err error
}

func (i ScanIssue) Error() string {
	if i.ID == "" {
		return i.Err.Error()
	}
	return fmt.Sprintf("%s: %v", i.ID, i.Err)
}

func (i ScanIssue) Unwrap() error { return i.Err }

// ScanError reports files skipped during List or Query. It is a warning-like
// error: callers can use the returned notes and inspect Issues, then decide
// how to present the diagnostics. Failures to traverse the root and context cancellation are
// returned directly and are never wrapped in ScanError.
type ScanError struct {
	Issues []ScanIssue
}

func (e *ScanError) Error() string {
	if e == nil || len(e.Issues) == 0 {
		return ""
	}
	if len(e.Issues) == 1 {
		return "could not scan note: " + e.Issues[0].Error()
	}
	parts := make([]string, 0, len(e.Issues))
	for _, issue := range e.Issues {
		parts = append(parts, issue.Error())
	}
	return fmt.Sprintf("could not scan %d notes: %s", len(e.Issues), strings.Join(parts, "; "))
}

type changedError string

func (e changedError) Error() string { return string(e) }
func (e changedError) Unwrap() error { return ErrChanged }

func notePathError(id string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("note %s: %w", id, err)
}

// SaveRecovery keeps a conflicted editor buffer outside the Git working tree.
func (s *Store) SaveRecovery(ctx context.Context, id string, content []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !utf8.Valid(content) {
		return "", fmt.Errorf("recovery content is not UTF-8")
	}
	dir := filepath.Join(s.StateDir, "recovery")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	// StateDir is caller-configurable. A symlink or a nested state directory
	// must not turn a private recovery draft into a syncable Markdown file.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	repo, err := os.Stat(s.Repo)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if repo != nil {
		for parent := dir; ; parent = filepath.Dir(parent) {
			info, err := os.Stat(parent)
			if err != nil {
				return "", err
			}
			if os.SameFile(info, repo) {
				return "", fmt.Errorf("recovery directory must be outside the notebook: %s", dir)
			}
			if parent == filepath.Dir(parent) {
				break
			}
		}
	}
	name := time.Now().Format("20060102-150405") + "-" + Slug(strings.TrimSuffix(filepath.Base(id), filepath.Ext(id))) + "-*.md"
	f, err := os.CreateTemp(dir, name)
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err := f.Chmod(0600); err != nil {
		f.Close()
		os.Remove(path)
		return "", err
	}
	if _, err := f.Write(content); err != nil {
		f.Close()
		os.Remove(path)
		return "", err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(path)
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}
func (s *Store) lockPath() (string, error) {
	return repolock.Path(s.StateDir, s.Repo, "repo-")
}
func (s *Store) lock(ctx context.Context) (func(), error) {
	name, err := s.lockPath()
	if err != nil {
		return nil, err
	}
	return repolock.Acquire(ctx, name)
}

// Lock serializes app-managed writes and local Git worktree transactions for
// this repository. Remote Git operations use their own sync lock so note
// saves remain available while a fetch or push waits.
func (s *Store) Lock(ctx context.Context) (func(), error) { return s.lock(ctx) }

func pathWithin(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

func absoluteNoteRelative(repo, canonicalRepo, abs string) (string, error) {
	if rel, ok := pathWithin(repo, abs); ok {
		return rel, nil
	}
	if rel, ok := pathWithin(canonicalRepo, abs); ok {
		return rel, nil
	}
	repoInfo, repoErr := os.Stat(repo)
	if repoErr != nil && !errors.Is(repoErr, os.ErrNotExist) {
		return "", repoErr
	}
	current := filepath.Clean(abs)
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(current); err == nil {
			sameRoot := filepath.Clean(resolved) == filepath.Clean(canonicalRepo)
			if !sameRoot && repoInfo != nil {
				if info, statErr := os.Stat(current); statErr == nil {
					sameRoot = os.SameFile(repoInfo, info)
				}
			}
			if sameRoot {
				rel := "."
				for i := len(suffix) - 1; i >= 0; i-- {
					rel = filepath.Join(rel, suffix[i])
				}
				if rel != "." {
					return rel, nil
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
	return "", fmt.Errorf("%w: note path escapes repository: %s", ErrInvalidInput, abs)
}

func (s *Store) Resolve(id string) (string, string, error) {
	if id == "" {
		return "", "", fmt.Errorf("%w: empty note path", ErrInvalidInput)
	}
	repo, err := filepath.Abs(s.Repo)
	if err != nil {
		return "", "", err
	}
	canonicalRepo := repo
	if resolved, resolveErr := filepath.EvalSymlinks(repo); resolveErr == nil {
		canonicalRepo = resolved
	} else if !errors.Is(resolveErr, os.ErrNotExist) {
		return "", "", resolveErr
	}
	var abs string
	if filepath.IsAbs(id) {
		abs = filepath.Clean(id)
	} else {
		abs = filepath.Join(repo, filepath.FromSlash(id))
	}
	var rel string
	if filepath.IsAbs(id) {
		rel, err = absoluteNoteRelative(repo, canonicalRepo, abs)
	} else {
		rel, err = filepath.Rel(repo, abs)
	}
	if err != nil {
		return "", "", err
	}
	for _, p := range strings.Split(rel, string(filepath.Separator)) {
		if p == "" || p == "." || p == ".." || strings.HasPrefix(p, ".") {
			return "", "", fmt.Errorf("%w: hidden/control note path: %s", ErrInvalidInput, id)
		}
	}
	if strings.ToLower(filepath.Ext(rel)) != ".md" {
		return "", "", fmt.Errorf("%w: note must be a .md file: %s", ErrInvalidInput, id)
	}
	if canonical, canonicalErr := canonicalNoteRelative(repo, rel); canonicalErr != nil {
		return "", "", notePathError(filepath.ToSlash(rel), canonicalErr)
	} else {
		rel = canonical
	}
	cur := repo
	parts := strings.Split(rel, string(filepath.Separator))
	for _, p := range parts {
		cur = filepath.Join(cur, p)
		fi, e := os.Lstat(cur)
		if e == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", "", symlinkNotePathError{id: id}
		}
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return "", "", notePathError(filepath.ToSlash(rel), e)
		}
	}
	return filepath.Join(repo, filepath.FromSlash(rel)), filepath.ToSlash(rel), nil
}

// canonicalNoteRelative returns the spelling stored on disk for each existing
// path component. This keeps IDs stable when a case-insensitive filesystem
// accepts a differently-cased request. It only scans directory entries after
// the operating system has accepted the requested spelling, so a case-
// sensitive filesystem still reports a missing differently-cased path.
func canonicalNoteRelative(repo, rel string) (string, error) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	current := repo
	canonical := make([]string, 0, len(parts))
	for i, part := range parts {
		requested := filepath.Join(current, part)
		requestedInfo, err := os.Lstat(requested)
		if errors.Is(err, os.ErrNotExist) {
			canonical = append(canonical, parts[i:]...)
			break
		}
		if err != nil {
			return "", err
		}
		if requestedInfo.Mode()&os.ModeSymlink != 0 {
			canonical = append(canonical, parts[i:]...)
			break
		}
		entries, err := os.ReadDir(current)
		if err != nil {
			return "", err
		}
		chosen := part
		foundExact := false
		var folded []string
		for _, entry := range entries {
			if entry.Name() == part {
				chosen = entry.Name()
				foundExact = true
				break
			}
			if !strings.EqualFold(entry.Name(), part) {
				continue
			}
			candidateInfo, candidateErr := os.Lstat(filepath.Join(current, entry.Name()))
			if candidateErr != nil {
				continue
			}
			if os.SameFile(requestedInfo, candidateInfo) {
				folded = append(folded, entry.Name())
			}
		}
		if foundExact {
			// The filesystem accepted the requested spelling. It remains the
			// canonical identity even when other case-folded hard links happen
			// to refer to the same inode.
			chosen = part
		} else if len(folded) == 1 {
			chosen = folded[0]
		} else if len(folded) > 1 {
			return "", fmt.Errorf("%w: ambiguous note path: %s", ErrInvalidInput, rel)
		}
		canonical = append(canonical, chosen)
		current = filepath.Join(current, chosen)
	}
	return filepath.Join(canonical...), nil
}

func (s *Store) Read(ctx context.Context, id string) (Note, error) {
	if err := ctx.Err(); err != nil {
		return Note{}, err
	}
	path, rel, err := s.Resolve(id)
	if err != nil {
		return Note{}, err
	}
	return s.readResolved(ctx, path, rel)
}

// readResolved reads a note whose path and on-disk spelling have already been
// established by the caller. List uses this to consume WalkDir results
// without resolving and rescanning every parent directory once per note.
func (s *Store) readResolved(ctx context.Context, path, rel string) (Note, error) {
	if err := ctx.Err(); err != nil {
		return Note{}, err
	}
	b, fi, err := s.readFile(rel, "note")
	if err != nil {
		return Note{}, fmt.Errorf("note %s: %w", rel, err)
	}
	if !utf8.Valid(b) {
		return Note{}, fmt.Errorf("invalid UTF-8 note %s", rel)
	}
	title, tags := readMetadata(b)
	if title == "" {
		title = filenameTitle(rel)
	}
	return Note{ID: rel, Path: path, Title: title, Category: filepath.ToSlash(filepath.Dir(rel)), Tags: tags, ModifiedAt: fi.ModTime(), Content: b}, nil
}

// Open each existing directory relative to its parent. Keep the final parent
// pinned for operations that read, recheck, and replace the same note.
func (s *Store) openParent(rel, kind string) (*os.Root, string, error) {
	parent, err := os.OpenRoot(s.Repo)
	if err != nil {
		return nil, "", err
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, part := range parts[:len(parts)-1] {
		fi, err := parent.Lstat(part)
		if err != nil {
			parent.Close()
			return nil, "", err
		}
		if !fi.IsDir() {
			parent.Close()
			return nil, "", fmt.Errorf("invalid or symlink %s path: %s", kind, rel)
		}
		next, err := parent.OpenRoot(part)
		parent.Close()
		if err != nil {
			return nil, "", err
		}
		opened, err := next.Stat(".")
		if err != nil || !os.SameFile(fi, opened) {
			next.Close()
			return nil, "", fmt.Errorf("%s directory changed: %s", kind, rel)
		}
		parent = next
	}
	return parent, parts[len(parts)-1], nil
}

func (s *Store) openParentFD(rel, kind string) (*os.Root, string, error) {
	return s.openParentFDWithCreate(rel, kind, false)
}

func (s *Store) openParentFDCreate(rel, kind string) (*os.Root, string, error) {
	return s.openParentFDWithCreate(rel, kind, true)
}

func (s *Store) openParentFDWithCreate(rel, kind string, create bool) (*os.Root, string, error) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return nil, "", fmt.Errorf("invalid %s path: %s", kind, rel)
	}
	if create {
		if err := os.MkdirAll(filepath.Join(s.Repo, filepath.FromSlash(filepath.Dir(rel))), 0700); err != nil {
			return nil, "", err
		}
	}
	parent, _, err := s.openParent(rel, kind)
	if err != nil {
		return nil, "", err
	}
	return parent, parts[len(parts)-1], nil
}

func openAt(parent *os.Root, name string, flags int, perm fs.FileMode) (*os.File, error) {
	return parent.OpenFile(name, flags, perm.Perm())
}

func statAt(parent *os.Root, name string) (fs.FileInfo, error) {
	return parent.Lstat(name)
}

func sameStat(a, b fs.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode().Type() == b.Mode().Type()
}

func readOpenedRegular(f *os.File, kind string) ([]byte, fs.FileInfo, error) {
	defer f.Close()
	return readRegularFile(f, kind)
}

func readRegularFile(f *os.File, kind string) ([]byte, fs.FileInfo, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("not a regular %s: %s", kind, f.Name())
	}
	body, err := io.ReadAll(f)
	return body, fi, err
}

func openRegularAt(parent *os.Root, name, kind string) (*os.File, fs.FileInfo, fs.FileInfo, error) {
	f, err := openAt(parent, name, notebookReadFlags(), 0)
	if err != nil {
		return nil, nil, nil, err
	}
	stat, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, nil, err
	}
	if !stat.Mode().IsRegular() {
		f.Close()
		return nil, nil, nil, fmt.Errorf("not a regular %s: %s", kind, name)
	}
	return f, stat, stat, nil
}

func sourceReadChanged(f *os.File, expectedStat, expectedInfo fs.FileInfo, expected []byte) error {
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	if !sameStat(expectedStat, stat) {
		return changedError("source note changed during move")
	}
	content, info, err := readRegularFile(f, "source")
	if err != nil {
		return err
	}
	if info.Size() != expectedInfo.Size() || !info.ModTime().Equal(expectedInfo.ModTime()) || !bytes.Equal(content, expected) {
		return changedError("source note changed during move")
	}
	return nil
}

func removeOwnedLink(parent *os.Root, name string, expected fs.FileInfo) {
	stat, err := statAt(parent, name)
	if err == nil && sameStat(expected, stat) {
		_ = parent.Remove(name)
	}
}

func readNotebookLeaf(parent *os.Root, name, kind string) ([]byte, fs.FileInfo, error) {
	fi, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("symlink %s path: %s", kind, name)
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("not a regular %s: %s", kind, name)
	}
	f, err := parent.OpenFile(name, notebookReadFlags(), 0)
	if err != nil {
		return nil, nil, err
	}
	return readOpenedRegular(f, kind)
}

func (s *Store) readFile(rel, kind string) ([]byte, fs.FileInfo, error) {
	parent, name, err := s.openParent(rel, kind)
	if err != nil {
		return nil, nil, err
	}
	defer parent.Close()
	return readNotebookLeaf(parent, name, kind)
}

func (s *Store) List(ctx context.Context) ([]Note, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := []Note{}
	info, err := os.Stat(s.Repo)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("not a notebook directory: %s", s.Repo)
	}
	var issues []ScanIssue
	walkRoot := s.Repo
	if resolved, resolveErr := filepath.EvalSymlinks(s.Repo); resolveErr == nil {
		walkRoot = resolved
	}
	err = filepath.WalkDir(walkRoot, func(path string, d fs.DirEntry, entryErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == walkRoot {
			return entryErr
		}
		if entryErr == nil {
			if strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() || d.Type()&os.ModeSymlink != 0 || !strings.EqualFold(filepath.Ext(d.Name()), ".md") {
				return nil
			}
			var n Note
			rel, relErr := filepath.Rel(walkRoot, path)
			if relErr != nil {
				return relErr
			}
			rel = filepath.ToSlash(rel)
			n, entryErr = s.readResolved(ctx, filepath.Join(s.Repo, filepath.FromSlash(rel)), rel)
			if entryErr == nil {
				items = append(items, n)
				return nil
			}
		}
		rel, err := filepath.Rel(walkRoot, path)
		if err != nil {
			return err
		}
		issues = append(issues, ScanIssue{ID: filepath.ToSlash(rel), Err: entryErr})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	if len(issues) != 0 {
		sort.Slice(issues, func(i, j int) bool { return issues[i].ID < issues[j].ID })
		return items, &ScanError{Issues: issues}
	}
	return items, nil
}

func Slug(title string) string {
	var b strings.Builder
	separator := false
	for _, r := range strings.ToLower(title) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) {
			if separator && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			separator = false
			continue
		}
		separator = b.Len() > 0
	}
	v := b.String()
	if v == "" {
		return "note"
	}
	if len(v) > 60 {
		cut := 60
		for cut > 0 && cut < len(v) && v[cut]&0xc0 == 0x80 {
			cut--
		}
		v = strings.Trim(v[:cut], "-")
	}
	return v
}
func Title(b []byte, id string) string {
	if title, _, found := firstHeading(b); found {
		return title
	}
	return filenameTitle(id)
}
func filenameTitle(id string) string {
	return strings.TrimSuffix(filepath.Base(id), filepath.Ext(id))
}
func cleanTags(tags []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range tags {
		t := strings.ToLower(strings.TrimPrefix(v, "#"))
		if !validTag(t) {
			return nil, fmt.Errorf("invalid tag %q", v)
		}
		if !seen[t] {
			out = append(out, t)
			seen[t] = true
		}
	}
	return out, nil
}
func validTag(t string) bool {
	parts := strings.Split(t, "/")
	for _, p := range parts {
		if p == "" {
			return false
		}
		for i, r := range p {
			if i == 0 && !unicode.IsLetter(r) && !unicode.IsNumber(r) {
				return false
			}
			if !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '_' && r != '-' {
				return false
			}
		}
	}
	return true
}
func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

type NewOptions struct {
	Title, Category, Path, Template string
	Tags                            []string
	Stdin                           []byte
	Now                             time.Time
}

func generatedNoteStem(title string, now time.Time) string {
	return now.Format("20060102-150405") + "-" + Slug(title)
}

// createGeneratedNote exclusively creates a note in dir under parent using a
// generated timestamped title name. When that name is occupied it retries
// with a random hex suffix so no existing file is overwritten. Errors name
// the affected path.
func createGeneratedNote(parent *os.Root, dir, stem, content string) (string, error) {
	lastRel := ""
	for attempt := 0; attempt < 16; attempt++ {
		name := stem + ".md"
		if attempt > 0 {
			var suffix [3]byte
			if _, err := rand.Read(suffix[:]); err != nil {
				return "", err
			}
			name = stem + "-" + hex.EncodeToString(suffix[:]) + ".md"
		}
		rel := name
		if dir != "." && dir != "" {
			rel = filepath.ToSlash(filepath.Join(dir, name))
		}
		lastRel = rel
		f, err := openAt(parent, name, notebookCreateFlags(), 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", notePathError(rel, err)
		}
		if err := writeNewNote(parent, name, f, content); err != nil {
			return "", notePathError(rel, err)
		}
		return rel, nil
	}
	return "", fmt.Errorf("note %s already exists: %w", lastRel, os.ErrExist)
}

func (s *Store) Create(ctx context.Context, o NewOptions) (Note, error) {
	if err := ctx.Err(); err != nil {
		return Note{}, err
	}
	if err := s.ValidateNewOptions(o); err != nil {
		return Note{}, err
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.Category == "" {
		o.Category = "misc"
	}
	canonicalCategory, err := category.Normalize(o.Category)
	if err != nil {
		return Note{}, err
	}
	o.Category = canonicalCategory
	tags, err := cleanTags(o.Tags)
	if err != nil {
		return Note{}, err
	}
	templateCategory := o.Category
	if o.Path != "" {
		_, destinationRel, resolveErr := s.Resolve(o.Path)
		if resolveErr != nil {
			return Note{}, resolveErr
		}
		templateCategory = filepath.ToSlash(filepath.Dir(destinationRel))
	}
	if templateCategory == "" {
		templateCategory = "."
	}
	var body []byte
	if o.Template != "" {
		f, openErr := openExternalRead(o.Template)
		if openErr != nil {
			return Note{}, openErr
		}
		body, _, err = readOpenedRegular(f, "template")
		if err != nil {
			return Note{}, err
		}
	} else {
		candidate := filepath.ToSlash(filepath.Join(templateCategory, ".template.md"))
		if templateCategory == "." {
			candidate = ".template.md"
		}
		candidates := []string{candidate}
		if candidate != ".template.md" {
			candidates = append(candidates, ".template.md")
		}
		for _, candidate := range candidates {
			body, _, err = s.readFile(candidate, "template")
			if err == nil {
				break
			}
			if !errors.Is(err, os.ErrNotExist) {
				return Note{}, err
			}
			body = nil
		}
	}
	if len(o.Stdin) > 0 {
		body = append(append([]byte{}, body...), o.Stdin...)
	}
	if !utf8.Valid(body) {
		return Note{}, fmt.Errorf("note body is not UTF-8")
	}
	content := "# " + strings.TrimSpace(o.Title) + "\n\n"
	if len(tags) > 0 {
		content += "Tags: #" + strings.Join(tags, " #") + "\n\n"
	}
	content += string(body)
	path := o.Path
	if path != "" && hasControl(path) {
		return Note{}, fmt.Errorf("new note path contains control characters")
	}
	stem := ""
	if path == "" {
		stem = generatedNoteStem(o.Title, o.Now)
		path = filepath.ToSlash(filepath.Join(o.Category, stem+".md"))
	}
	release, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer release()
	_, rel, err := s.Resolve(path)
	if err != nil {
		return Note{}, err
	}
	if err = os.MkdirAll(s.Repo, 0700); err != nil {
		return Note{}, err
	}
	parent, name, err := s.openParentFDCreate(rel, "note")
	if err != nil {
		return Note{}, notePathError(rel, err)
	}
	defer parent.Close()
	if stem != "" {
		rel, err = createGeneratedNote(parent, filepath.ToSlash(filepath.Dir(rel)), stem, content)
		if err != nil {
			return Note{}, err
		}
	} else {
		f, err := openAt(parent, name, notebookCreateFlags(), 0600)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				return Note{}, fmt.Errorf("note %s already exists: %w", rel, err)
			}
			return Note{}, notePathError(rel, err)
		}
		if err = writeNewNote(parent, name, f, content); err != nil {
			return Note{}, notePathError(rel, err)
		}
	}
	note, readErr := s.Read(context.WithoutCancel(ctx), rel)
	if readErr != nil {
		// The file was closed successfully, so it is already part of the
		// notebook even though its metadata could not be loaded. Preserve its
		// stable identity for callers that need to report or reopen it without
		// creating a second note.
		partial := Note{ID: rel, Path: filepath.Join(s.Repo, filepath.FromSlash(rel))}
		return partial, fmt.Errorf("%w: %w", ErrCommitted, readErr)
	}
	return note, nil
}

// writeNewNote takes ownership of a newly created file and removes it if the
// write, file sync, or close fails. Directory sync is best effort.
func writeNewNote(parent *os.Root, name string, f *os.File, content string) error {
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		_ = parent.Remove(name)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = parent.Remove(name)
		return err
	}
	if err := f.Close(); err != nil {
		_ = parent.Remove(name)
		return err
	}
	_ = syncDirectory(parent)
	return nil
}

func atomicReplace(root *os.Root, name string, b []byte, mode fs.FileMode, expected [32]byte) error {
	var f *os.File
	var tempRel string
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		var suffix [8]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return err
		}
		tempRel = ".notes-write-" + hex.EncodeToString(suffix[:])
		f, err = root.OpenFile(tempRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		break
	}
	if f == nil {
		return fmt.Errorf("could not create temporary note file")
	}
	defer root.Remove(tempRel)
	defer f.Close()
	if err := f.Chmod(mode.Perm()); err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	current, _, err := readNotebookLeaf(root, name, "note")
	if err != nil {
		return err
	}
	if sha256.Sum256(current) != expected {
		return changedError("note changed on disk during save; local changes were not written")
	}
	if err := root.Rename(tempRel, name); err != nil {
		return err
	}
	// Rename has published the replacement. Directory metadata sync is best
	// effort so a platform-specific directory-sync error cannot make callers
	// retry with a stale revision.
	_ = syncDirectory(root)
	return nil
}
func (s *Store) Save(ctx context.Context, id string, expected [32]byte, content []byte) error {
	if !utf8.Valid(content) {
		return fmt.Errorf("note is not UTF-8")
	}
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	_, rel, err := s.Resolve(id)
	if err != nil {
		return err
	}
	parent, name, err := s.openParent(rel, "note")
	if err != nil {
		return notePathError(rel, err)
	}
	defer parent.Close()
	old, fi, err := readNotebookLeaf(parent, name, "note")
	if err != nil {
		return notePathError(rel, err)
	}
	if sha256.Sum256(old) != expected {
		return changedError("note changed on disk; save a new copy or reload before retrying")
	}
	if bytes.Equal(old, content) {
		return nil
	}
	return atomicReplace(parent, name, content, fi.Mode(), expected)
}
func (s *Store) Mutate(ctx context.Context, id string, fn func([]byte) ([]byte, error)) error {
	// The callback runs once while the repository lock is held. Callbacks must
	// not perform another write through this Store or they will wait on the
	// same lock.
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	_, rel, err := s.Resolve(id)
	if err != nil {
		return err
	}
	parent, name, err := s.openParent(rel, "note")
	if err != nil {
		return notePathError(rel, err)
	}
	defer parent.Close()
	body, fi, err := readNotebookLeaf(parent, name, "note")
	if err != nil {
		return notePathError(rel, err)
	}
	if !utf8.Valid(body) {
		return fmt.Errorf("invalid UTF-8 note %s", rel)
	}
	revision := sha256.Sum256(body)
	input := bytes.Clone(body)
	b, err := fn(input)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if bytes.Equal(b, body) {
		return nil
	}
	if !utf8.Valid(b) {
		return fmt.Errorf("note is not UTF-8")
	}
	return atomicReplace(parent, name, b, fi.Mode(), revision)
}
func (s *Store) Delete(ctx context.Context, id string) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	return s.deleteLocked(ctx, id, nil, true)
}
func (s *Store) DeleteIfUnchanged(ctx context.Context, id string, expected [32]byte) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	return s.deleteLocked(ctx, id, &expected, false)
}

func (s *Store) deleteLocked(ctx context.Context, id string, expected *[32]byte, requireUTF8 bool) error {
	_, rel, err := s.Resolve(id)
	if err != nil {
		return err
	}
	parent, name, err := s.openParent(rel, "note")
	if err != nil {
		return notePathError(rel, err)
	}
	defer parent.Close()
	content, _, err := readNotebookLeaf(parent, name, "note")
	if err != nil {
		return notePathError(rel, err)
	}
	if requireUTF8 && !utf8.Valid(content) {
		return fmt.Errorf("invalid UTF-8 note %s", rel)
	}
	if expected != nil && sha256.Sum256(content) != *expected {
		return changedError("note changed on disk; review it before deleting")
	}
	return notePathError(rel, parent.Remove(name))
}
func (s *Store) Move(ctx context.Context, src, dst string) (Note, error) {
	return s.move(ctx, src, dst, nil, true)
}
