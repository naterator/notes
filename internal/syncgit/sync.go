package syncgit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/naterator/notes/internal/repolock"
	"github.com/naterator/notes/pkg/notebook"
)

type Client struct {
	Store   *notebook.Store
	Timeout time.Duration
	Now     func() time.Time
}

const defaultGitTimeout = 30 * time.Second

// SavedSyncError reports a sync failure after an edit was saved locally.
type SavedSyncError struct{ Err error }

func (e SavedSyncError) Error() string {
	return "note saved locally, but sync failed; run `notes sync` to retry: " + e.Err.Error()
}
func (e SavedSyncError) Unwrap() error { return e.Err }

type Status struct {
	Branch       string          `json:"branch"`
	Dirty        []string        `json:"dirty"`
	Ahead        int             `json:"ahead"`
	Behind       int             `json:"behind"`
	AheadKnown   bool            `json:"ahead_known"`
	BehindKnown  bool            `json:"behind_known"`
	Tracking     string          `json:"tracking,omitempty"`
	ReceiptKnown bool            `json:"receipt_known"`
	LastSync     string          `json:"last_sync,omitempty"`
	LastCommit   string          `json:"last_commit,omitempty"`
	Blockers     []StatusBlocker `json:"blockers,omitempty"`
}

// StatusBlocker explains why a repository is not currently eligible for an
// automatic write. Status remains useful when blockers are present; Sync
// continues to enforce the same conditions through preflight.
type StatusBlocker struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var (
	ErrConflict = errors.New("Git conflict requires manual resolution")
	// ErrNoRepo means the configured Notes directory does not have its own
	// local Git repository. It deliberately does not classify an invalid
	// existing .git marker as missing.
	ErrNoRepo = errors.New("notes repository is not initialized")
)

func repoPath(s *notebook.Store) (string, error) {
	if s == nil {
		return "", errors.New("notes store is nil")
	}
	path, err := filepath.Abs(s.Repo)
	if err != nil {
		return "", err
	}
	return filepath.Clean(path), nil
}

func samePath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if resolved, err := filepath.EvalSymlinks(a); err == nil {
		a = resolved
	}
	if resolved, err := filepath.EvalSymlinks(b); err == nil {
		b = resolved
	}
	return a == b
}

// CheckRepo validates only the configured directory's local Git repository.
// It never creates files and never contacts a remote. A parent checkout does
// not satisfy this check because Notes owns a separate repository directory.
func (g Client) CheckRepo(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	repo, err := repoPath(g.Store)
	if err != nil {
		return err
	}
	info, err := os.Stat(repo)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNoRepo, repo)
	}
	if err != nil {
		return fmt.Errorf("inspect notes repository %s: %w", repo, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("notes repository path is not a directory: %s", repo)
	}
	marker, err := os.Lstat(filepath.Join(repo, ".git"))
	if errors.Is(err, os.ErrNotExist) {
		// A bare repository has no .git marker. Detect it explicitly so it
		// cannot be mistaken for a fresh notebook directory.
		if bare, bareErr := g.run(ctx, false, "rev-parse", "--is-bare-repository"); bareErr == nil && strings.TrimSpace(bare) == "true" {
			return fmt.Errorf("configured notes repository is a bare Git repository: %s", repo)
		} else if errors.Is(bareErr, context.DeadlineExceeded) || errors.Is(bareErr, context.Canceled) {
			return bareErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("%w: %s", ErrNoRepo, repo)
	}
	if err != nil {
		return fmt.Errorf("inspect Git metadata %s: %w", filepath.Join(repo, ".git"), err)
	}
	if marker.Mode()&os.ModeSymlink == 0 && !marker.IsDir() && !marker.Mode().IsRegular() {
		return fmt.Errorf("invalid Git metadata marker: %s", filepath.Join(repo, ".git"))
	}
	root, err := g.run(ctx, false, "rev-parse", "--show-toplevel")
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return err
		}
		if bare, bareErr := g.run(ctx, false, "rev-parse", "--is-bare-repository"); bareErr == nil && strings.TrimSpace(bare) == "true" {
			return fmt.Errorf("configured notes repository is a bare Git repository: %s", repo)
		} else if errors.Is(bareErr, context.DeadlineExceeded) || errors.Is(bareErr, context.Canceled) {
			return bareErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("invalid Git metadata in notes repository %s: %w", repo, err)
	}
	root = strings.TrimSuffix(root, "\n")
	if !samePath(repo, root) {
		return fmt.Errorf("Git root %s differs from configured notes repo %s", root, repo)
	}
	return nil
}

// EnsureRepo initializes the configured Notes repository after explicit setup.
// A valid existing repository is left in place.
func (g Client) EnsureRepo(ctx context.Context) error {
	repo, err := repoPath(g.Store)
	if err != nil {
		return err
	}
	release, err := g.Store.Lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	if err := g.CheckRepo(ctx); err == nil {
		return nil
	} else if !errors.Is(err, ErrNoRepo) {
		return err
	}
	if err := os.MkdirAll(repo, 0700); err != nil {
		return err
	}
	_, err = g.run(ctx, false, "init", "-b", "main")
	if err != nil {
		return err
	}
	return g.CheckRepo(ctx)
}

func (g Client) HasOrigin(ctx context.Context) (bool, error) {
	remotes, err := g.run(ctx, false, "remote")
	if err != nil {
		return false, err
	}
	for _, remote := range strings.Fields(remotes) {
		if remote == "origin" {
			return true, nil
		}
	}
	return false, nil
}

func (g Client) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g Client) run(ctx context.Context, background bool, args ...string) (string, error) {
	return g.runEnv(ctx, nil, background, args...)
}

func (g Client) runEnv(ctx context.Context, overrides map[string]string, _ bool, args ...string) (string, error) {
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = defaultGitTimeout
	}
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", g.Store.Repo}, args...)...)
	// Platform helpers cancel Git and, where supported, its process group.
	// Git may leave an SSH or credential helper holding output pipes after
	// its own process exits, so WaitDelay bounds any descendants that remain.
	configureGitCommand(cmd)
	cmd.Cancel = func() error { return cancelGitCommand(cmd) }
	cmd.WaitDelay = 500 * time.Millisecond
	// Every Git operation is noninteractive. In particular, helpers called by
	// the TUI must never consume terminal input while they are running in a
	// Bubble Tea command. The context deadline also applies to local commands
	// such as status and staging, not only network operations.
	cmd.Env = noninteractiveEnv()
	if os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	for key, value := range overrides {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := stdout.String()
	if err != nil {
		diagnostics := gitDiagnostics(out, stderr.String())
		if ctxErr := ctx.Err(); ctxErr != nil {
			if diagnostics != "" {
				return out, fmt.Errorf("git %s: %w: %s", args[0], ctxErr, diagnostics)
			}
			return out, fmt.Errorf("git %s: %w", args[0], ctxErr)
		}
		if diagnostics != "" {
			return out, fmt.Errorf("git %s: %w: %s", args[0], err, diagnostics)
		}
		return out, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}

// gitDiagnostics keeps stderr available on failures without allowing Git
// warnings or tracing on stderr to contaminate stdout parsed by callers.
func gitDiagnostics(stdout, stderr string) string {
	stdout = strings.TrimSpace(stdout)
	stderr = strings.TrimSpace(stderr)
	switch {
	case stderr != "" && stdout != "":
		return stderr + "\n" + stdout
	case stderr != "":
		return stderr
	default:
		return stdout
	}
}

func noninteractiveEnv() []string {
	overrides := map[string]string{
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_EDITOR":          "true",
		"GIT_SEQUENCE_EDITOR": "true",
		"GIT_MERGE_AUTOEDIT":  "no",
		"GIT_ASKPASS":         "/usr/bin/false",
		"SSH_ASKPASS_REQUIRE": "never",
	}
	env := make([]string, 0, len(os.Environ())+len(overrides))
	for _, value := range os.Environ() {
		key, _, ok := strings.Cut(value, "=")
		if ok {
			if _, override := overrides[key]; override {
				continue
			}
		}
		env = append(env, value)
	}
	for key, value := range overrides {
		env = append(env, key+"="+value)
	}
	return env
}

func gitExitStatus(err error, status int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == status
}

func (g Client) checkIndex(ctx context.Context, dirtyMessage string) error {
	_, err := g.run(ctx, false, "diff", "--cached", "--quiet")
	if gitExitStatus(err, 1) {
		return errors.New(dirtyMessage)
	}
	return err
}

func (g Client) preflight(ctx context.Context) (string, error) {
	if err := g.CheckRepo(ctx); err != nil {
		return "", err
	}
	branch, err := g.run(ctx, false, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return "", fmt.Errorf("notes repository has detached HEAD or no branch: %w", err)
	}
	for _, ref := range []string{"MERGE_HEAD", "REBASE_HEAD"} {
		if _, err = g.run(ctx, false, "rev-parse", "-q", "--verify", ref); err == nil {
			return "", fmt.Errorf("%w: Git %s is in progress", ErrConflict, ref)
		} else if !gitExitStatus(err, 1) {
			return "", err
		}
	}
	for _, marker := range []string{"rebase-merge", "rebase-apply"} {
		path, e := g.run(ctx, false, "rev-parse", "--git-path", marker)
		if e != nil {
			return "", e
		}
		path = strings.TrimSpace(path)
		if !filepath.IsAbs(path) {
			path = filepath.Join(g.Store.Repo, path)
		}
		if _, e = os.Stat(path); e == nil {
			return "", fmt.Errorf("%w: Git rebase is in progress", ErrConflict)
		} else if !errors.Is(e, os.ErrNotExist) {
			return "", e
		}
	}
	if unresolved, e := g.run(ctx, false, "ls-files", "-u", "-z"); e != nil {
		return "", e
	} else if unresolved != "" {
		return "", fmt.Errorf("%w: Git has unresolved paths", ErrConflict)
	}
	if err = g.checkIndex(ctx, "Git index has staged changes; commit or unstage them before notes sync"); err != nil {
		return "", err
	}
	for _, field := range []string{"user.name", "user.email"} {
		v, e := g.run(ctx, false, "config", "--get", field)
		if e != nil {
			if gitExitStatus(e, 1) {
				return "", fmt.Errorf("Git %s is not configured", field)
			}
			return "", e
		}
		if strings.TrimSpace(v) == "" {
			return "", fmt.Errorf("Git %s is not configured", field)
		}
	}
	return strings.TrimSpace(branch), nil
}
func (g Client) remoteBranch(ctx context.Context, local string) (string, error) {
	// Read the configured source ref even if the fetch refspec excludes it
	// or the local tracking ref has not been created yet.
	key := "branch." + local
	remote, err := g.run(ctx, false, "config", "--get", key+".remote")
	if gitExitStatus(err, 1) {
		return local, nil
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(remote) != "origin" {
		return local, nil
	}
	merge, err := g.run(ctx, false, "config", "--get", key+".merge")
	if gitExitStatus(err, 1) {
		return local, nil
	}
	if err != nil {
		return "", err
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(merge), "refs/heads/")
	if !ok || branch == "" {
		return "", fmt.Errorf("invalid upstream branch: %q", strings.TrimSpace(merge))
	}
	return branch, nil
}

func (g Client) hasRef(ctx context.Context, ref string) (bool, error) {
	_, err := g.run(ctx, false, "show-ref", "--verify", "--quiet", ref)
	if err == nil {
		return true, nil
	}
	if gitExitStatus(err, 1) {
		return false, nil
	}
	return false, err
}
func consumeNUL(data *[]byte) (string, bool) {
	end := bytes.IndexByte(*data, 0)
	if end < 0 {
		return "", false
	}
	value := string((*data)[:end])
	*data = (*data)[end+1:]
	return value, true
}

func defaultCommitMessage(paths []string) string {
	labels := make([]string, 0, min(len(paths), 3))
	for _, path := range paths {
		label := filepath.ToSlash(path)
		label = strings.TrimSuffix(label, filepath.Ext(label))
		if label == "" {
			continue
		}
		labels = append(labels, label)
		if len(labels) == 3 {
			break
		}
	}
	if len(paths) == 1 {
		if len(labels) == 1 {
			return "notes: update note " + labels[0]
		}
		return "notes: update 1 note"
	}
	message := fmt.Sprintf("notes: update %d notes", len(paths))
	if len(labels) > 0 {
		message += " (" + strings.Join(labels, ", ")
		if len(paths) > len(labels) {
			message += fmt.Sprintf(" +%d", len(paths)-len(labels))
		}
		message += ")"
	}
	return message
}

// changed returns working-tree paths. Rename/copy records are rejected during
// the initial snapshot so externally staged work remains a sync blocker; the
// post-staging check passes true because Notes itself may have just created a
// rename in the index from an ordinary filesystem move.
func (g Client) changed(ctx context.Context, allowRenames ...bool) ([]string, error) {
	raw, err := g.run(ctx, false, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	data := []byte(raw)
	paths := []string{}
	permitRenames := len(allowRenames) > 0 && allowRenames[0]
	appendPath := func(path, xy string) error {
		if xy == "??" && harmlessUntrackedPath(path) {
			return nil
		}
		if syncablePath(path) {
			info, statErr := os.Lstat(filepath.Join(g.Store.Repo, filepath.FromSlash(path)))
			if statErr == nil && !info.Mode().IsRegular() {
				return fmt.Errorf("non-regular note %q blocks sync", path)
			}
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				return statErr
			}
			paths = append(paths, path)
			return nil
		}
		return fmt.Errorf("non-note change %q blocks automatic staging", path)
	}
	for len(data) > 0 {
		entry, ok := consumeNUL(&data)
		if !ok {
			return nil, fmt.Errorf("malformed Git status")
		}
		if len(entry) < 4 {
			return nil, fmt.Errorf("malformed Git status entry")
		}
		xy, path := entry[:2], entry[3:]
		if strings.ContainsAny(xy, "RC") {
			if !permitRenames {
				return nil, fmt.Errorf("Git rename/copy pending; resolve it before sync")
			}
			source, ok := consumeNUL(&data)
			if !ok || source == "" {
				return nil, fmt.Errorf("malformed Git rename/copy status")
			}
			if err := appendPath(source, " M"); err != nil {
				return nil, err
			}
			if err := appendPath(path, xy); err != nil {
				return nil, err
			}
			continue
		}
		if err := appendPath(path, xy); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

// harmlessUntrackedPath lists incidental OS and editor files that Notes can
// safely leave out of a note commit. The list is deliberately narrow. A user
// attachment or any other untracked file still blocks sync until it is
// explicitly ignored or tracked.
func harmlessUntrackedPath(path string) bool {
	base := filepath.Base(filepath.FromSlash(path))
	if strings.EqualFold(base, ".DS_Store") || strings.EqualFold(base, "Thumbs.db") || strings.EqualFold(base, "desktop.ini") {
		return true
	}
	if strings.HasPrefix(base, ".#") || strings.HasSuffix(base, "~") {
		return true
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".swp", ".swo", ".swn":
		return true
	default:
		return false
	}
}

func syncablePath(path string) bool {
	if !strings.HasSuffix(strings.ToLower(path), ".md") {
		return false
	}
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ".") && (i != len(parts)-1 || part != ".template.md") {
			return false
		}
	}
	return true
}
func (g Client) Ignored(ctx context.Context, id string) (bool, error) {
	_, err := g.run(ctx, false, "check-ignore", "--quiet", "--", id)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func (g Client) currentBranch(ctx context.Context) (string, error) {
	branch, err := g.run(ctx, false, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(branch), nil
}

func (g Client) headRevision(ctx context.Context) (string, error) {
	head, err := g.run(ctx, false, "rev-parse", "--verify", "HEAD")
	if err == nil {
		return strings.TrimSpace(head), nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 128 {
		// An empty repository has a symbolic HEAD but no commit yet.
		return "", nil
	}
	return "", err
}

func samePathSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(a))
	for _, path := range a {
		counts[path]++
	}
	for _, path := range b {
		if counts[path] == 0 {
			return false
		}
		counts[path]--
	}
	return true
}

func (g Client) snapshotPaths(paths []string) (map[string][32]byte, error) {
	result := make(map[string][32]byte, len(paths))
	for _, path := range paths {
		fullPath := filepath.Join(g.Store.Repo, filepath.FromSlash(path))
		info, err := os.Lstat(fullPath)
		if errors.Is(err, os.ErrNotExist) {
			result[path] = [32]byte{}
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("non-regular note %q blocks sync", path)
		}
		// Platform-specific opening preserves the Unix no-follow/non-blocking
		// behavior and performs a post-open identity check where those flags
		// are unavailable.
		f, err := openSnapshotFile(fullPath, info)
		if errors.Is(err, os.ErrNotExist) {
			result[path] = [32]byte{}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read note %q: %w", path, err)
		}
		opened, statErr := f.Stat()
		if statErr != nil {
			_ = f.Close()
			return nil, statErr
		}
		if !opened.Mode().IsRegular() {
			_ = f.Close()
			return nil, fmt.Errorf("non-regular note %q blocks sync", path)
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		closeErr := f.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		var digest [32]byte
		copy(digest[:], h.Sum(nil))
		result[path] = digest
	}
	return result, nil
}

func addStatusBlocker(blockers *[]StatusBlocker, code, message string) {
	for _, blocker := range *blockers {
		if blocker.Code == code && blocker.Message == message {
			return
		}
	}
	*blockers = append(*blockers, StatusBlocker{Code: code, Message: message})
}

// statusChanged is deliberately less strict than changed. It reports all
// useful local paths and describes write blockers instead of returning before
// the caller can render branch, dirty, and tracking information.
func (g Client) statusChanged(ctx context.Context) ([]string, []StatusBlocker, error) {
	raw, err := g.run(ctx, false, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, nil, err
	}
	data := []byte(raw)
	paths := []string{}
	blockers := []StatusBlocker{}
	seen := make(map[string]struct{})
	addPath := func(path string) {
		if _, ok := seen[path]; ok {
			return
		}
		seen[path] = struct{}{}
		paths = append(paths, path)
	}
	for len(data) > 0 {
		entry, ok := consumeNUL(&data)
		if !ok {
			return nil, nil, fmt.Errorf("malformed Git status")
		}
		if len(entry) < 4 {
			return nil, nil, fmt.Errorf("malformed Git status entry")
		}
		xy, path := entry[:2], entry[3:]
		if strings.ContainsAny(xy, "RC") {
			source, ok := consumeNUL(&data)
			if !ok || source == "" {
				return nil, nil, fmt.Errorf("malformed Git rename/copy status")
			}
			addStatusBlocker(&blockers, "rename_or_copy", fmt.Sprintf("Git rename/copy %q -> %q requires manual review", source, path))
			// Porcelain -z stores the destination in the status record and the
			// source path in the following NUL-delimited record. Both endpoints
			// are dirty even though only the destination appears in the first
			// record; retain both so callers can explain the complete operation.
			addPath(source)
			addPath(path)
			continue
		}
		if strings.ContainsRune(xy, 'U') {
			addStatusBlocker(&blockers, "unresolved_paths", fmt.Sprintf("Git has an unresolved path %q", path))
		}
		if xy[0] != ' ' && xy != "??" {
			addStatusBlocker(&blockers, "staged_changes", fmt.Sprintf("Git index contains staged work at %q", path))
		}
		if xy == "??" && harmlessUntrackedPath(path) {
			continue
		}
		if !syncablePath(path) {
			addStatusBlocker(&blockers, "non_note_change", fmt.Sprintf("non-note change %q blocks automatic staging", path))
			if xy == "??" {
				addStatusBlocker(&blockers, "untracked_file", fmt.Sprintf("untracked file %q is not in the Notes attachment allowlist", path))
			}
			continue
		}
		fullPath := filepath.Join(g.Store.Repo, filepath.FromSlash(path))
		info, statErr := os.Lstat(fullPath)
		if statErr == nil && !info.Mode().IsRegular() {
			addStatusBlocker(&blockers, "non_regular_note", fmt.Sprintf("non-regular note %q blocks sync", path))
		}
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return nil, nil, statErr
		}
		addPath(path)
	}
	return paths, blockers, nil
}

func (g Client) statusReceiptPath() (string, error) {
	id, err := repolock.ID(g.Store.Repo)
	if err != nil {
		return "", err
	}
	return filepath.Join(g.Store.StateDir, "last-sync-"+id+".receipt"), nil
}

func (g Client) readReceipt() (syncTime, syncCommit string, known bool, err error) {
	path, err := g.statusReceiptPath()
	if err != nil {
		return "", "", false, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		// The old unscoped last-sync file is intentionally not read. It may
		// belong to another repository that shared the state directory.
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	timestamp, revision, ok := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if !ok || !validCommitID(revision) {
		return "", "", false, fmt.Errorf("invalid sync receipt %s", path)
	}
	if _, err := time.Parse(time.RFC3339, timestamp); err != nil {
		return "", "", false, fmt.Errorf("invalid sync receipt %s: %w", path, err)
	}
	return timestamp, revision, true, nil
}

func (g Client) writeReceipt(revision string) error {
	path, err := g.statusReceiptPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(g.Store.StateDir, 0700); err != nil {
		return err
	}
	if !validCommitID(revision) {
		return errors.New("invalid sync receipt commit ID")
	}
	state := g.now().UTC().Format(time.RFC3339) + "\n" + revision + "\n"
	tmp, err := os.CreateTemp(g.Store.StateDir, ".last-sync-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.WriteString(tmp, state); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	return nil
}

func (g Client) addStatusTracking(ctx context.Context, s *Status, blockers *[]StatusBlocker) error {
	if s.Branch == "" {
		return nil
	}
	remoteBranch, err := g.remoteBranch(ctx, s.Branch)
	if err != nil {
		return err
	}
	ref := "refs/remotes/origin/" + remoteBranch
	hasRef, err := g.hasRef(ctx, ref)
	if err != nil {
		return err
	}
	if !hasRef {
		// Keep the local commit count for DueIn's existing offline behavior,
		// but mark both directions unknown because no fetched remote ref can
		// establish a comparison. The CLI renders this as unknown.
		if head, headErr := g.headRevision(ctx); headErr != nil {
			return headErr
		} else if head != "" {
			v, countErr := g.run(ctx, false, "rev-list", "--count", "HEAD")
			if countErr == nil {
				s.Ahead, _ = strconv.Atoi(strings.TrimSpace(v))
			} else if ctx.Err() != nil {
				return countErr
			}
		}
		return nil
	}
	v, err := g.run(ctx, false, "rev-list", "--left-right", "--count", "HEAD..."+ref)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		addStatusBlocker(blockers, "tracking_unknown", "Git tracking counts are unavailable")
		return nil
	}
	parts := strings.Fields(v)
	if len(parts) != 2 {
		addStatusBlocker(blockers, "tracking_unknown", "Git returned invalid tracking counts")
		return nil
	}
	s.Ahead, err = strconv.Atoi(parts[0])
	if err != nil {
		addStatusBlocker(blockers, "tracking_unknown", "Git returned invalid ahead count")
		return nil
	}
	s.Behind, err = strconv.Atoi(parts[1])
	if err != nil {
		addStatusBlocker(blockers, "tracking_unknown", "Git returned invalid behind count")
		return nil
	}
	s.AheadKnown, s.BehindKnown = true, true
	s.Tracking = "origin/" + remoteBranch
	return nil
}

func (g Client) Status(ctx context.Context) (Status, error) {
	if err := g.CheckRepo(ctx); err != nil {
		return Status{}, err
	}
	s := Status{}
	blockers := []StatusBlocker{}
	if branch, err := g.currentBranch(ctx); err == nil {
		s.Branch = branch
	} else if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		return Status{}, err
	} else {
		addStatusBlocker(&blockers, "detached_head", "Git HEAD is detached or has no branch")
	}
	paths, pathBlockers, err := g.statusChanged(ctx)
	if err != nil {
		return Status{}, err
	}
	s.Dirty = paths
	blockers = append(blockers, pathBlockers...)
	if _, err := g.run(ctx, false, "diff", "--cached", "--quiet"); err != nil {
		if gitExitStatus(err, 1) {
			addStatusBlocker(&blockers, "staged_changes", "Git index has staged changes; commit or unstage them before notes sync")
		} else {
			return Status{}, err
		}
	}
	if unresolved, err := g.run(ctx, false, "ls-files", "-u", "-z"); err != nil {
		return Status{}, err
	} else if unresolved != "" {
		addStatusBlocker(&blockers, "unresolved_paths", "Git has unresolved paths")
	}
	for _, ref := range []string{"MERGE_HEAD", "REBASE_HEAD"} {
		if _, err := g.run(ctx, false, "rev-parse", "-q", "--verify", ref); err == nil {
			addStatusBlocker(&blockers, "merge_in_progress", "Git operation is in progress: "+ref)
		} else if !gitExitStatus(err, 1) {
			return Status{}, err
		}
	}
	for _, marker := range []string{"rebase-merge", "rebase-apply"} {
		path, err := g.run(ctx, false, "rev-parse", "--git-path", marker)
		if err != nil {
			return Status{}, err
		}
		path = strings.TrimSpace(path)
		if !filepath.IsAbs(path) {
			path = filepath.Join(g.Store.Repo, path)
		}
		if _, err := os.Stat(path); err == nil {
			addStatusBlocker(&blockers, "rebase_in_progress", "Git rebase is in progress")
		} else if !errors.Is(err, os.ErrNotExist) {
			return Status{}, err
		}
	}
	for _, field := range []string{"user.name", "user.email"} {
		value, err := g.run(ctx, false, "config", "--get", field)
		if err != nil {
			if gitExitStatus(err, 1) {
				addStatusBlocker(&blockers, "missing_"+strings.ReplaceAll(field, ".", "_"), "Git "+field+" is not configured")
				continue
			}
			return Status{}, err
		}
		if strings.TrimSpace(value) == "" {
			addStatusBlocker(&blockers, "missing_"+strings.ReplaceAll(field, ".", "_"), "Git "+field+" is not configured")
		}
	}
	if origin, err := g.HasOrigin(ctx); err != nil {
		return Status{}, err
	} else if !origin {
		addStatusBlocker(&blockers, "origin_missing", "origin remote is not configured; local Git history will be kept until one is added")
	} else if err := g.addStatusTracking(ctx, &s, &blockers); err != nil {
		return Status{}, err
	}
	lastSync, lastCommit, known, err := g.readReceipt()
	if err != nil {
		addStatusBlocker(&blockers, "receipt_unknown", err.Error())
	} else if known {
		s.LastSync, s.LastCommit, s.ReceiptKnown = lastSync, lastCommit, true
	}
	s.Blockers = blockers
	return s, nil
}
func (g Client) Due(ctx context.Context, max time.Duration) (bool, error) {
	wait, err := g.DueIn(ctx, max)
	return wait <= 0, err
}
func (g Client) DueIn(ctx context.Context, max time.Duration) (time.Duration, error) {
	st, err := g.Status(ctx)
	if err != nil {
		return 0, err
	}
	if st.Ahead > 0 {
		return 0, nil
	}
	if len(st.Dirty) == 0 {
		// A clean worktree can still have remote changes. The per-notebook
		// receipt records the last successful poll, even if no note changed.
		if !st.ReceiptKnown {
			return 0, nil
		}
		last, err := time.Parse(time.RFC3339, st.LastSync)
		if err != nil {
			return 0, fmt.Errorf("invalid last sync time: %w", err)
		}
		return max - elapsedSince(g.now(), last), nil
	}
	for _, blocker := range st.Blockers {
		if blocker.Code == "origin_missing" {
			return 0, nil
		}
	}
	log, err := g.run(ctx, false, "log", "-1", "--format=%ct")
	if err != nil {
		return 0, nil
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(log), 10, 64)
	if err != nil {
		return 0, nil
	}
	return max - elapsedSince(g.now(), time.Unix(seconds, 0)), nil
}

// Clamp clock skew so that a future timestamp cannot defer polling indefinitely.
func elapsedSince(now, then time.Time) time.Duration {
	return max(time.Duration(0), now.Sub(then))
}

func (g Client) syncLock(ctx context.Context) (func(), error) {
	path, err := repolock.Path(g.Store.StateDir, g.Store.Repo, "sync-")
	if err != nil {
		return nil, err
	}
	return repolock.Acquire(ctx, path)
}

func (g Client) cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Err() == nil {
		return ctx, func() {}
	}
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = defaultGitTimeout
	}
	return context.WithTimeout(context.Background(), timeout)
}

func (g Client) mergeRef(ctx context.Context, ref string) error {
	_, mergeErr := g.run(ctx, false, "merge", "--no-edit", ref)
	if mergeErr == nil {
		return nil
	}
	checkCtx, cancel := g.cleanupContext(ctx)
	defer cancel()
	if _, verifyErr := g.run(checkCtx, false, "rev-parse", "-q", "--verify", "MERGE_HEAD"); verifyErr != nil {
		return fmt.Errorf("pull failed; local state preserved: %w", mergeErr)
	}
	unresolved, _ := g.run(checkCtx, false, "diff", "--name-only", "--diff-filter=U", "-z")
	files := []string{}
	for _, path := range strings.Split(strings.TrimSuffix(unresolved, "\x00"), "\x00") {
		if path != "" {
			files = append(files, fmt.Sprintf("%q", path))
		}
	}
	where := ""
	if len(files) > 0 {
		where = " in " + strings.Join(files, ", ")
	}
	if _, abortErr := g.run(checkCtx, false, "merge", "--abort"); abortErr != nil {
		return fmt.Errorf("%w%s: pull failed: %w; merge abort failed: %w", ErrConflict, where, mergeErr, abortErr)
	}
	if _, mergeStateErr := g.run(checkCtx, false, "rev-parse", "-q", "--verify", "MERGE_HEAD"); mergeStateErr == nil {
		return fmt.Errorf("%w%s: merge abort returned success but MERGE_HEAD remains; resolve Git state manually", ErrConflict, where)
	}
	if unresolvedAfter, checkErr := g.run(checkCtx, false, "ls-files", "-u", "-z"); checkErr != nil || unresolvedAfter != "" {
		return fmt.Errorf("%w%s: unresolved Git paths remain after abort; resolve Git state manually", ErrConflict, where)
	}
	return fmt.Errorf("%w%s: pull failed; local notes remain committed: %w", ErrConflict, where, mergeErr)
}

func (g Client) resetStaged(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	// Roll back the index even when a short Git deadline interrupted staging.
	if g.Timeout > 0 {
		g.Timeout = max(g.Timeout, time.Second)
	}
	cleanupCtx, cancel := g.cleanupContext(ctx)
	defer cancel()
	args := []string{"reset", "--mixed", "--"}
	for _, path := range paths {
		args = append(args, ":(literal)"+path)
	}
	_, err := g.run(cleanupCtx, false, args...)
	return err
}

func (g Client) stagedPaths(ctx context.Context) ([]string, error) {
	return g.stagedPathsEnv(ctx, "")
}

func (g Client) stagedPathsEnv(ctx context.Context, indexPath string) ([]string, error) {
	overrides := map[string]string(nil)
	if indexPath != "" {
		overrides = map[string]string{"GIT_INDEX_FILE": indexPath}
	}
	raw, err := g.runEnv(ctx, overrides, false, "diff", "--cached", "--name-status", "-z", "--")
	if err != nil {
		return nil, err
	}
	data := []byte(raw)
	paths := []string{}
	for len(data) > 0 {
		status, ok := consumeNUL(&data)
		if !ok || status == "" {
			return nil, fmt.Errorf("malformed staged Git path list")
		}
		path, ok := consumeNUL(&data)
		if !ok || path == "" {
			return nil, fmt.Errorf("malformed staged Git path list")
		}
		paths = append(paths, path)
		if status[0] == 'R' || status[0] == 'C' {
			path, ok = consumeNUL(&data)
			if !ok || path == "" {
				return nil, fmt.Errorf("malformed staged Git rename/copy path list")
			}
			paths = append(paths, path)
		}
	}
	return paths, nil
}

var errStagedContentChanged = errors.New("staged note content changed during sync; review the index and working files")

// Commit the captured tree through a private index so later changes to the
// real index and working files remain pending. Git still runs commit hooks
// and honors the notebook's signing settings.
func (g Client) commitStaged(ctx context.Context, message string, paths []string, expected map[string][32]byte) (string, error) {
	treeOutput, err := g.run(ctx, false, "write-tree")
	if err != nil {
		return "", err
	}
	tree := strings.TrimSpace(treeOutput)
	if !validCommitID(tree) {
		return "", fmt.Errorf("invalid Git tree ID from write-tree: %q", tree)
	}
	dir, err := os.MkdirTemp(g.Store.StateDir, ".notes-commit-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	index := filepath.Join(dir, "index")
	env := map[string]string{"GIT_INDEX_FILE": index}
	if _, err := g.runEnv(ctx, env, false, "read-tree", tree); err != nil {
		return "", err
	}
	staged, err := g.stagedPathsEnv(ctx, index)
	if err != nil {
		return "", err
	}
	if !samePathSet(staged, paths) {
		return "", errors.New("Git private staged set changed during sync; unrelated work remains staged")
	}
	// Check Git's filtered view as well as the original bytes. This accepts
	// normal clean filters and catches a different blob staged at the same path.
	if _, err := g.runEnv(ctx, env, false, "diff", "--no-ext-diff", "--quiet", "--"); err != nil {
		if gitExitStatus(err, 1) {
			return "", errStagedContentChanged
		}
		return "", err
	}
	current, err := g.snapshotPaths(paths)
	if err != nil {
		return "", err
	}
	if !maps.Equal(expected, current) {
		return "", errors.New("note files changed during staging; local edits remain pending")
	}
	if _, err := g.runEnv(ctx, env, false, "commit", "-m", message); err != nil {
		return "", err
	}
	return tree, nil
}

func (g Client) Sync(ctx context.Context, message string, background bool) error {
	syncRelease, err := g.syncLock(ctx)
	if err != nil {
		return err
	}
	defer syncRelease()

	// Protect the initial snapshot and every local Git transaction with the
	// store lock. Remote work happens outside it so note saves remain
	// responsive while fetch and push are waiting on the network.
	release, err := g.Store.Lock(ctx)
	if err != nil {
		return err
	}
	branch, err := g.preflight(ctx)
	if err != nil {
		release()
		return err
	}
	paths, err := g.changed(ctx)
	if err != nil {
		release()
		return err
	}
	headBefore, err := g.headRevision(ctx)
	if err != nil {
		release()
		return err
	}
	hasOrigin, err := g.HasOrigin(ctx)
	if err != nil {
		release()
		return err
	}
	remoteBranch := branch
	if hasOrigin {
		remoteBranch, err = g.remoteBranch(ctx, branch)
		if err != nil {
			release()
			return err
		}
	}
	before, err := g.snapshotPaths(paths)
	release()
	if err != nil {
		return err
	}

	var fetchedRevision string
	var fetchErr error
	if hasOrigin {
		fetchedRevision, fetchErr = g.fetchBranch(ctx, remoteBranch)
	}

	release, err = g.Store.Lock(ctx)
	if err != nil {
		return err
	}
	branchAfter, err := g.currentBranch(ctx)
	if err != nil {
		release()
		return err
	}
	if branchAfter != branch {
		release()
		return fmt.Errorf("Git branch changed during remote check: %s -> %s", branch, branchAfter)
	}
	headAfter, err := g.headRevision(ctx)
	if err != nil {
		release()
		return err
	}
	if headBefore != headAfter {
		release()
		return fmt.Errorf("Git HEAD changed during remote check; retry sync after reviewing the external edits")
	}
	pathsAfter, err := g.changed(ctx)
	if err != nil {
		release()
		return fmt.Errorf("working tree changed during remote check: %w", err)
	}
	if !samePathSet(paths, pathsAfter) {
		release()
		return fmt.Errorf("note files changed during remote check; retry sync after reviewing the external edits")
	}
	after, err := g.snapshotPaths(pathsAfter)
	if err != nil {
		release()
		return err
	}
	if !maps.Equal(before, after) {
		release()
		return fmt.Errorf("note files changed during remote check; retry sync after reviewing the external edits")
	}
	if err = g.checkIndex(ctx, "Git index changed during remote check; leave externally staged work untouched"); err != nil {
		release()
		return err
	}
	committed := false
	committedTree := ""
	if len(paths) > 0 {
		args := []string{"add", "-A", "--"}
		for _, path := range paths {
			args = append(args, ":(literal)"+path)
		}
		if _, err = g.run(ctx, false, args...); err != nil {
			if cleanupErr := g.resetStaged(ctx, paths); cleanupErr != nil {
				release()
				return fmt.Errorf("%w; staging cleanup failed: %v", err, cleanupErr)
			}
			release()
			return err
		}
		staged, stagedErr := g.stagedPaths(ctx)
		if stagedErr != nil {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(stagedErr, cleanupErr)
		}
		if !samePathSet(staged, paths) {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(errors.New("Git staged set changed during sync; unrelated work remains staged"), cleanupErr)
		}
		pending, pendingErr := g.changed(ctx, true)
		if pendingErr != nil {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(pendingErr, cleanupErr)
		}
		if !samePathSet(pending, paths) {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(errors.New("note files changed during staging; local edits remain pending"), cleanupErr)
		}
		afterStage, snapshotErr := g.snapshotPaths(paths)
		if snapshotErr != nil {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(snapshotErr, cleanupErr)
		}
		if !maps.Equal(after, afterStage) {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(errors.New("note files changed during staging; local edits remain pending"), cleanupErr)
		}
		branchAtCommit, branchErr := g.currentBranch(ctx)
		if branchErr != nil {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(branchErr, cleanupErr)
		}
		headAtCommit, headErr := g.headRevision(ctx)
		if headErr != nil {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(headErr, cleanupErr)
		}
		if branchAtCommit != branch || headAtCommit != headBefore {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(errors.New("Git branch or HEAD changed during staging; retry sync after reviewing the external edits"), cleanupErr)
		}
		_, err = g.run(ctx, false, "diff", "--cached", "--quiet")
		if err != nil && !gitExitStatus(err, 1) {
			cleanupErr := g.resetStaged(ctx, paths)
			release()
			return errors.Join(err, cleanupErr)
		}
		if err != nil {
			if message == "" {
				message = defaultCommitMessage(paths)
			}
			committedTree, err = g.commitStaged(ctx, message, paths, before)
			if errors.Is(err, errStagedContentChanged) {
				// Another client may have deliberately staged different bytes
				// at the same path. Preserve its index for review.
				release()
				return err
			}
			if err != nil {
				cleanupErr := g.resetStaged(ctx, paths)
				release()
				return errors.Join(err, cleanupErr)
			}
			committed = true
		}
	}
	expectedMergeHead := headBefore
	if committed {
		// Capture the commit created by this transaction while the local
		// repository lock is still held. Reading it after release could
		// mistake an external commit for our expected merge base.
		expectedMergeHead, err = g.headRevision(ctx)
		if err != nil {
			release()
			return err
		}
		// Inspect the pinned object, including the zero-parent case, even if
		// something else advances the branch after headRevision returns.
		actual, err := g.run(ctx, false, "show", "-s", "--no-show-signature", "--format=%T %P", expectedMergeHead)
		if err != nil {
			release()
			return err
		}
		if strings.TrimSpace(actual) != strings.TrimSpace(committedTree+" "+headBefore) {
			release()
			return errors.New("Git commit tree or parents changed during sync; review the local branch")
		}
	}
	if !hasOrigin {
		release()
		return nil
	}
	release()
	if fetchErr != nil {
		if committed {
			return fmt.Errorf("local note commit saved; remote check failed: %w", fetchErr)
		}
		return fmt.Errorf("remote check failed; local state preserved: %w", fetchErr)
	}

	expectedPushHead := expectedMergeHead
	if fetchedRevision != "" {
		release, err = g.Store.Lock(ctx)
		if err != nil {
			return err
		}
		branchBeforeMerge, branchErr := g.currentBranch(ctx)
		if branchErr != nil {
			release()
			return branchErr
		}
		if branchBeforeMerge != branch {
			release()
			return fmt.Errorf("Git branch changed before merge: %s -> %s", branch, branchBeforeMerge)
		}
		headBeforeMerge, headErr := g.headRevision(ctx)
		if headErr != nil {
			release()
			return headErr
		}
		if headBeforeMerge != expectedMergeHead {
			release()
			return fmt.Errorf("Git HEAD changed before merge; retry sync after reviewing the external edits")
		}
		if err = g.checkIndex(ctx, "Git index changed before merge; leave externally staged work untouched"); err != nil {
			release()
			return err
		}
		if pending, checkErr := g.changed(ctx); checkErr != nil {
			release()
			return fmt.Errorf("working tree changed before merge: %w", checkErr)
		} else if len(pending) > 0 {
			release()
			return fmt.Errorf("note files changed during sync; local edits remain pending: %s", strings.Join(pending, ", "))
		}
		if fetchedRevision != expectedMergeHead {
			if err = g.checkIncomingIgnoredCollisions(ctx, expectedMergeHead, fetchedRevision); err != nil {
				release()
				return err
			}
		}
		if err := g.mergeRef(ctx, fetchedRevision); err != nil {
			release()
			return err
		}
		expectedPushHead, err = g.verifiedMergeResult(ctx, expectedMergeHead, fetchedRevision)
		release()
		if err != nil {
			return err
		}
	}

	release, err = g.Store.Lock(ctx)
	if err != nil {
		return err
	}
	if err = g.checkIndex(ctx, "Git index changed during sync; leave externally staged work untouched"); err != nil {
		release()
		return err
	}
	if pending, checkErr := g.changed(ctx); checkErr != nil {
		release()
		return fmt.Errorf("working tree changed during sync: %w", checkErr)
	} else if len(pending) > 0 {
		release()
		return fmt.Errorf("note files changed during sync; local edits remain pending: %s", strings.Join(pending, ", "))
	}
	pushBranch, err := g.currentBranch(ctx)
	if err != nil {
		release()
		return err
	}
	if pushBranch != branch {
		release()
		return fmt.Errorf("Git branch changed before push: %s -> %s", branch, pushBranch)
	}
	pushHead, err := g.headRevision(ctx)
	if err != nil {
		release()
		return err
	}
	release()

	if pushHead != expectedPushHead {
		return errors.New("Git HEAD changed after merge; review the local commit before syncing")
	}
	// Never construct a deletion refspec from an unborn or invalid HEAD.
	if !validCommitID(pushHead) {
		return fmt.Errorf("nothing to push: the local branch has no valid commit")
	}
	if _, err = g.run(ctx, background, "push", "origin", pushHead+":refs/heads/"+remoteBranch); err != nil {
		return fmt.Errorf("push failed; local state remains pending: %w", err)
	}

	release, err = g.Store.Lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	// Record the exact object named as the push source. A cooperating Git
	// client may advance HEAD while the transport is running; reading HEAD
	// here would otherwise claim that the newer, unpushed object was sent.
	if err = g.writeReceipt(pushHead); err != nil {
		return fmt.Errorf("push succeeded but recording the sync receipt failed: %w", err)
	}
	if err = g.setUpstream(ctx, branch, remoteBranch); err != nil {
		return fmt.Errorf("push succeeded but setting upstream failed: %w", err)
	}
	branchAfterPush, err := g.currentBranch(ctx)
	if err != nil {
		return err
	}
	headAfterPush, err := g.headRevision(ctx)
	if err != nil {
		return err
	}
	if branchAfterPush != branch || headAfterPush != pushHead {
		return fmt.Errorf("push succeeded but Git branch or HEAD changed during sync; local state remains pending")
	}
	if err = g.checkIndex(ctx, "push succeeded but Git index changed during sync; leave externally staged work untouched"); err != nil {
		return err
	}
	if pending, checkErr := g.changed(ctx); checkErr != nil {
		return fmt.Errorf("push succeeded but working tree changed during sync: %w", checkErr)
	} else if len(pending) > 0 {
		return fmt.Errorf("push succeeded but new local edits remain pending: %s", strings.Join(pending, ", "))
	}
	return nil
}

var ErrNotDue = errors.New("sync not due")
