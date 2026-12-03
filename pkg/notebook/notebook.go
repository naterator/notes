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
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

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
	cur := repo
	parts := strings.Split(rel, string(filepath.Separator))
	for _, p := range parts {
		cur = filepath.Join(cur, p)
		fi, e := os.Lstat(cur)
		if e == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", "", fmt.Errorf("symlink note path: %s", id)
		}
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return "", "", e
		}
	}
	return filepath.Join(repo, filepath.FromSlash(rel)), filepath.ToSlash(rel), nil
}
func (s *Store) Read(ctx context.Context, id string) (Note, error) {
	if err := ctx.Err(); err != nil {
		return Note{}, err
	}
	path, rel, err := s.Resolve(id)
	if err != nil {
		return Note{}, err
	}
	b, fi, err := s.readFile(rel, "note")
	if err != nil {
		return Note{}, err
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

func (s *Store) openParentFD(rel, kind string) (*os.File, string, error) {
	return s.openParentFDWithCreate(rel, kind, false)
}

func (s *Store) openParentFDCreate(rel, kind string) (*os.File, string, error) {
	return s.openParentFDWithCreate(rel, kind, true)
}

func (s *Store) openParentFDWithCreate(rel, kind string, create bool) (*os.File, string, error) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return nil, "", fmt.Errorf("invalid %s path: %s", kind, rel)
	}
	fd, err := unix.Open(s.Repo, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, "", err
	}
	parent := os.NewFile(uintptr(fd), s.Repo)
	for _, part := range parts[:len(parts)-1] {
		nextFD, err := unix.Openat(int(parent.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if errors.Is(err, unix.ENOENT) && create {
			err = unix.Mkdirat(int(parent.Fd()), part, 0700)
			if errors.Is(err, unix.EEXIST) {
				err = nil
			}
			if err == nil {
				nextFD, err = unix.Openat(int(parent.Fd()), part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
			}
		}
		if err != nil {
			parent.Close()
			return nil, "", err
		}
		parent.Close()
		parent = os.NewFile(uintptr(nextFD), part)
	}
	return parent, parts[len(parts)-1], nil
}

func openAt(parent *os.File, name string, flags int, perm fs.FileMode) (*os.File, error) {
	fd, err := unix.Openat(int(parent.Fd()), name, flags, uint32(perm.Perm()))
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

func statAt(parent *os.File, name string) (unix.Stat_t, error) {
	var stat unix.Stat_t
	if err := unix.Fstatat(int(parent.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return unix.Stat_t{}, err
	}
	return stat, nil
}

func sameStat(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode&unix.S_IFMT == b.Mode&unix.S_IFMT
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

func openRegularAt(parent *os.File, name, kind string) (*os.File, unix.Stat_t, fs.FileInfo, error) {
	f, err := openAt(parent, name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, unix.Stat_t{}, nil, err
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &stat); err != nil {
		f.Close()
		return nil, unix.Stat_t{}, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, unix.Stat_t{}, nil, err
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, unix.Stat_t{}, nil, fmt.Errorf("not a regular %s: %s", kind, name)
	}
	return f, stat, fi, nil
}

func sourceReadChanged(f *os.File, expectedStat unix.Stat_t, expectedInfo fs.FileInfo, expected []byte) error {
	var stat unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &stat); err != nil {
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

func removeOwnedLink(parent *os.File, name string, expected unix.Stat_t) {
	stat, err := statAt(parent, name)
	if err == nil && sameStat(expected, stat) {
		_ = unix.Unlinkat(int(parent.Fd()), name, 0)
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
	f, err := parent.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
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
			n, entryErr = s.Read(ctx, filepath.ToSlash(rel))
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

var slugSplit = regexp.MustCompile(`[^a-z0-9]+`)

func Slug(title string) string {
	v := strings.ToLower(title)
	v = slugSplit.ReplaceAllString(v, "-")
	v = strings.Trim(v, "-")
	if v == "" {
		return "note"
	}
	if len(v) > 60 {
		v = strings.Trim(v[:60], "-")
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
		f, openErr := os.OpenFile(o.Template, os.O_RDONLY|syscall.O_NONBLOCK, 0)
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
	if path == "" {
		path = filepath.ToSlash(filepath.Join(o.Category, o.Now.Format("20060102-150405")+"-"+Slug(o.Title)+".md"))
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
		return Note{}, err
	}
	defer parent.Close()
	f, err := openAt(parent, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if errors.Is(err, unix.EEXIST) && o.Path == "" {
		var suffix [3]byte
		if _, e := rand.Read(suffix[:]); e != nil {
			return Note{}, e
		}
		rel = strings.TrimSuffix(rel, ".md") + "-" + hex.EncodeToString(suffix[:]) + ".md"
		name = filepath.Base(rel)
		f, err = openAt(parent, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	}
	if err != nil {
		return Note{}, err
	}
	if _, err = f.WriteString(content); err != nil {
		_ = f.Close()
		_ = unix.Unlinkat(int(parent.Fd()), name, 0)
		return Note{}, err
	}
	if err = f.Close(); err != nil {
		_ = unix.Unlinkat(int(parent.Fd()), name, 0)
		return Note{}, err
	}
	return s.Read(context.WithoutCancel(ctx), rel)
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
	return root.Rename(tempRel, name)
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
		return err
	}
	defer parent.Close()
	old, fi, err := readNotebookLeaf(parent, name, "note")
	if err != nil {
		return err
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
		return err
	}
	defer parent.Close()
	body, fi, err := readNotebookLeaf(parent, name, "note")
	if err != nil {
		return err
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
		return err
	}
	defer parent.Close()
	content, _, err := readNotebookLeaf(parent, name, "note")
	if err != nil {
		return err
	}
	if requireUTF8 && !utf8.Valid(content) {
		return fmt.Errorf("invalid UTF-8 note %s", rel)
	}
	if expected != nil && sha256.Sum256(content) != *expected {
		return changedError("note changed on disk; review it before deleting")
	}
	return parent.Remove(name)
}
func (s *Store) Move(ctx context.Context, src, dst string) (Note, error) {
	if hasControl(dst) {
		return Note{}, fmt.Errorf("%w: destination path contains control characters", ErrInvalidInput)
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
	_, dstRel, err := s.Resolve(dst)
	if err != nil {
		return Note{}, err
	}
	if srcRel == dstRel {
		return Note{}, fmt.Errorf("%w: source and destination are the same", ErrInvalidInput)
	}
	srcParent, srcName, err := s.openParentFD(srcRel, "source")
	if err != nil {
		return Note{}, err
	}
	defer srcParent.Close()
	sourceStat, err := statAt(srcParent, srcName)
	if err != nil {
		return Note{}, err
	}
	if sourceStat.Mode&unix.S_IFMT != unix.S_IFREG {
		return Note{}, fmt.Errorf("not a regular source: %s", srcRel)
	}
	sourceFile, openedSourceStat, _, err := openRegularAt(srcParent, srcName, "source")
	if err != nil {
		return Note{}, err
	}
	defer sourceFile.Close()
	if !sameStat(sourceStat, openedSourceStat) {
		return Note{}, changedError("source note changed during move")
	}
	content, sourceInfo, err := readRegularFile(sourceFile, "source")
	if err != nil {
		return Note{}, err
	}
	if !utf8.Valid(content) {
		return Note{}, fmt.Errorf("invalid UTF-8 note %s", srcRel)
	}
	if err = os.MkdirAll(s.Repo, 0700); err != nil {
		return Note{}, err
	}
	dstParent, dstName, err := s.openParentFDCreate(dstRel, "destination")
	if err != nil {
		return Note{}, err
	}
	defer dstParent.Close()
	currentSource, err := statAt(srcParent, srcName)
	if err != nil {
		return Note{}, err
	}
	if !sameStat(sourceStat, currentSource) {
		return Note{}, changedError("source note changed during move")
	}
	if err := sourceReadChanged(sourceFile, sourceStat, sourceInfo, content); err != nil {
		return Note{}, err
	}
	if err = unix.Linkat(int(srcParent.Fd()), srcName, int(dstParent.Fd()), dstName, 0); err != nil {
		return Note{}, err
	}
	linkedStat, statErr := statAt(dstParent, dstName)
	if statErr != nil || !sameStat(sourceStat, linkedStat) {
		if statErr != nil {
			return Note{}, statErr
		}
		return Note{}, changedError("destination note changed during move")
	}
	currentSource, sourceErr := statAt(srcParent, srcName)
	if sourceErr != nil || !sameStat(sourceStat, currentSource) {
		removeOwnedLink(dstParent, dstName, sourceStat)
		if sourceErr != nil {
			return Note{}, sourceErr
		}
		return Note{}, changedError("source note changed during move")
	}
	if err := sourceReadChanged(sourceFile, sourceStat, sourceInfo, content); err != nil {
		removeOwnedLink(dstParent, dstName, sourceStat)
		return Note{}, err
	}
	if err = unix.Unlinkat(int(srcParent.Fd()), srcName, 0); err != nil {
		removeOwnedLink(dstParent, dstName, sourceStat)
		return Note{}, err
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
