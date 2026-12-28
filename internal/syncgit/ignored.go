package syncgit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type ignoredCollision struct {
	Local    string
	Incoming string
}

type ignoredCollisionError struct {
	Collisions []ignoredCollision
}

func (e *ignoredCollisionError) Error() string {
	if len(e.Collisions) == 1 {
		c := e.Collisions[0]
		if c.Local == c.Incoming {
			return fmt.Sprintf("incoming Git changes would overwrite ignored local path %q; move or remove the local path and retry sync", c.Local)
		}
		return fmt.Sprintf("incoming Git changes would overwrite ignored local path %q with incoming path %q; move or remove the local path and retry sync", c.Local, c.Incoming)
	}
	details := make([]string, 0, len(e.Collisions))
	for _, c := range e.Collisions {
		if c.Local == c.Incoming {
			details = append(details, fmt.Sprintf("%q", c.Local))
		} else {
			details = append(details, fmt.Sprintf("%q (incoming %q)", c.Local, c.Incoming))
		}
	}
	return "incoming Git changes would overwrite ignored local paths: " + strings.Join(details, ", ") + "; move or remove them and retry sync"
}

// checkIncomingIgnoredCollisions protects ignored and otherwise untracked
// local paths that Git status omits before an incoming merge can replace them.
// Both revisions are pinned commit IDs captured by the caller so concurrent
// branch updates cannot change what is checked.
func (g Client) checkIncomingIgnoredCollisions(ctx context.Context, localHead, incomingHead string) error {
	if incomingHead == "" || localHead == incomingHead {
		return nil
	}
	fastForward := localHead == ""
	if localHead != "" {
		localAncestor, err := g.isAncestor(ctx, localHead, incomingHead)
		if err != nil {
			return err
		}
		fastForward = localAncestor
		if !localAncestor {
			incomingAncestor, err := g.isAncestor(ctx, incomingHead, localHead)
			if err != nil {
				return err
			}
			if incomingAncestor {
				return nil
			}
		}
	}

	var candidates []string
	var err error
	if fastForward {
		// A fast-forward only writes paths present in the incoming tree.
		candidates, err = g.treePathsAt(ctx, incomingHead)
	} else {
		candidates, err = g.predictedMergePaths(ctx, localHead, incomingHead)
		if errors.Is(err, errMergePredictionUnsupported) {
			untracked, untrackedErr := g.untrackedPaths(ctx)
			if untrackedErr != nil {
				return untrackedErr
			}
			if len(untracked) == 0 {
				return nil
			}
			return mergePredictionUnavailable(untracked)
		}
	}
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}

	var tracked trackedPaths
	if localHead != "" {
		local, err := g.treePathsAt(ctx, localHead)
		if err != nil {
			return err
		}
		tracked = newTrackedPaths(local)
	} else {
		tracked = newTrackedPaths(nil)
	}
	repo, err := repoPath(g.Store)
	if err != nil {
		return err
	}
	resolver := newLocalPathResolver(repo)
	byLocal := make(map[string]ignoredCollision)
	for _, path := range candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		if tracked.contains(path) {
			continue
		}
		collision, err := checkLocalCollision(ctx, repo, resolver, tracked, path)
		if err != nil {
			return err
		}
		if collision == nil {
			continue
		}
		if existing, ok := byLocal[collision.Local]; !ok || collision.Incoming < existing.Incoming {
			byLocal[collision.Local] = *collision
		}
	}
	if len(byLocal) == 0 {
		return nil
	}
	collisions := make([]ignoredCollision, 0, len(byLocal))
	for _, collision := range byLocal {
		collisions = append(collisions, collision)
	}
	sort.Slice(collisions, func(i, j int) bool {
		if collisions[i].Local != collisions[j].Local {
			return collisions[i].Local < collisions[j].Local
		}
		return collisions[i].Incoming < collisions[j].Incoming
	})
	return &ignoredCollisionError{Collisions: collisions}
}

var errMergePredictionUnsupported = errors.New("Git merge-tree --write-tree is unavailable")

func (g Client) untrackedPaths(ctx context.Context) ([]string, error) {
	raw, err := g.run(ctx, false, "ls-files", "--others", "-z")
	if err != nil {
		return nil, err
	}
	return parseNULPaths(raw, "untracked Git path list")
}

func mergePredictionUnavailable(paths []string) error {
	sort.Strings(paths)
	examples := paths[:min(3, len(paths))]
	quoted := make([]string, 0, len(examples))
	for _, path := range examples {
		quoted = append(quoted, fmt.Sprintf("%q", path))
	}
	more := ""
	if len(paths) > len(examples) {
		more = fmt.Sprintf(" (+%d more)", len(paths)-len(examples))
	}
	return fmt.Errorf(`cannot safely predict incoming Git merge paths because this Git does not support "merge-tree --write-tree"; local ignored or untracked files could be overwritten: %s%s; move or remove them, or upgrade Git, and retry sync`, strings.Join(quoted, ", "), more)
}

func (g Client) predictedMergePaths(ctx context.Context, localHead, incomingHead string) ([]string, error) {
	// The real merge labels its current side "HEAD" when synthesizing conflict
	// paths such as "notes~HEAD". Validate that HEAD still resolves to the
	// pinned local revision before and after requesting the prediction.
	head, err := g.headRevision(ctx)
	if err != nil {
		return nil, err
	}
	if head != localHead {
		return nil, errors.New("Git HEAD changed before merge prediction; retry sync after reviewing the external edits")
	}
	raw, runErr := g.run(ctx, false, "merge-tree", "--write-tree", "-z", "HEAD", incomingHead)
	if runErr != nil && (errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded)) {
		return nil, runErr
	}
	if runErr != nil && !gitExitStatus(runErr, 1) {
		if mergeTreeUnsupported(runErr) {
			return nil, errMergePredictionUnsupported
		}
		return nil, fmt.Errorf("predict incoming Git merge: %w", runErr)
	}
	tree, conflictPaths, ok := parseMergeTreeOutput(raw)
	if !ok || !validCommitID(tree) {
		return nil, errors.New("cannot verify incoming Git merge paths: malformed merge-tree prediction; move or remove ignored or untracked local files and retry sync")
	}
	head, err = g.headRevision(ctx)
	if err != nil {
		return nil, err
	}
	if head != localHead {
		return nil, errors.New("Git HEAD changed during merge prediction; retry sync after reviewing the external edits")
	}
	treePaths, err := g.treePathsAt(ctx, tree)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(treePaths)+len(conflictPaths))
	paths := make([]string, 0, len(treePaths)+len(conflictPaths))
	appendPath := func(path string) {
		if _, exists := seen[path]; exists {
			return
		}
		seen[path] = struct{}{}
		paths = append(paths, path)
	}
	for _, path := range treePaths {
		appendPath(path)
	}
	for _, path := range conflictPaths {
		appendPath(path)
	}
	return paths, nil
}

func mergeTreeUnsupported(err error) bool {
	if gitExitStatus(err, 129) {
		return true
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "usage: git merge-tree") {
		return true
	}
	if !strings.Contains(message, "--write-tree") {
		return false
	}
	for _, marker := range []string{"unknown option", "not a valid object name", "unrecognized", "usage:"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// parseMergeTreeOutput parses the NUL-delimited output of
// "git merge-tree --write-tree -z": the top-level tree OID, zero or more
// conflicted stage records ending at an empty field, then informational
// messages that are not needed for path protection.
func parseMergeTreeOutput(raw string) (string, []string, bool) {
	data := []byte(raw)
	tree, ok := consumeNUL(&data)
	if !ok || tree == "" {
		return "", nil, false
	}
	var conflicts []string
	for len(data) > 0 {
		entry, ok := consumeNUL(&data)
		if !ok {
			return "", nil, false
		}
		if entry == "" {
			break
		}
		tab := strings.IndexByte(entry, '\t')
		if tab < 0 {
			return "", nil, false
		}
		path := entry[tab+1:]
		if path == "" {
			return "", nil, false
		}
		conflicts = append(conflicts, path)
	}
	return tree, conflicts, true
}

func (g Client) isAncestor(ctx context.Context, ancestor, descendant string) (bool, error) {
	_, err := g.run(ctx, false, "merge-base", "--is-ancestor", ancestor, descendant)
	if err == nil {
		return true, nil
	}
	if gitExitStatus(err, 1) {
		return false, nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false, err
	}
	return false, fmt.Errorf("check Git ancestry: %w", err)
}

func (g Client) treePathsAt(ctx context.Context, revision string) ([]string, error) {
	raw, err := g.run(ctx, false, "ls-tree", "-r", "-z", "--name-only", "--full-tree", revision)
	if err != nil {
		return nil, err
	}
	return parseNULPaths(raw, "Git tree listing")
}

func parseNULPaths(raw, label string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	if !strings.HasSuffix(raw, "\x00") {
		return nil, fmt.Errorf("malformed %s", label)
	}
	paths := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	for _, path := range paths {
		if path == "" {
			return nil, fmt.Errorf("malformed %s", label)
		}
	}
	return paths, nil
}

type trackedPaths struct {
	exact  map[string]struct{}
	folded map[string][]string
}

func newTrackedPaths(paths []string) trackedPaths {
	tracked := trackedPaths{
		exact:  make(map[string]struct{}, len(paths)),
		folded: make(map[string][]string),
	}
	for _, path := range paths {
		tracked.exact[path] = struct{}{}
		key := strings.ToLower(path)
		tracked.folded[key] = append(tracked.folded[key], path)
	}
	return tracked
}

func (t trackedPaths) contains(path string) bool {
	_, ok := t.exact[path]
	return ok
}

// matches reports whether an existing local path corresponds to a tracked
// path. On case-insensitive volumes Git may track "sub/a.md" while the clean
// working tree spells it "Sub/a.md"; requiring SameFile keeps a distinct
// ignored sibling protected on case-sensitive volumes.
func (t trackedPaths) matches(repo, rel string, info os.FileInfo) bool {
	if _, ok := t.exact[rel]; ok {
		return true
	}
	if info == nil {
		return false
	}
	for _, tracked := range t.folded[strings.ToLower(rel)] {
		if !strings.EqualFold(tracked, rel) {
			continue
		}
		trackedInfo, err := os.Lstat(filepath.Join(repo, filepath.FromSlash(tracked)))
		if err == nil && os.SameFile(info, trackedInfo) {
			return true
		}
	}
	return false
}

type localDirCache struct {
	entries []os.DirEntry
	byName  map[string]os.DirEntry
}

type localPathResolver struct {
	repo string
	dirs map[string]*localDirCache
}

func newLocalPathResolver(repo string) *localPathResolver {
	return &localPathResolver{repo: repo, dirs: map[string]*localDirCache{}}
}

func (r *localPathResolver) cache(dir string) (*localDirCache, error) {
	if cached, ok := r.dirs[dir]; ok {
		return cached, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("inspect local directory %q: %w", dir, err)
	}
	cached := &localDirCache{entries: entries, byName: make(map[string]os.DirEntry, len(entries))}
	for _, entry := range entries {
		cached.byName[entry.Name()] = entry
	}
	r.dirs[dir] = cached
	return cached, nil
}

type localResolvedPath struct {
	rel      string
	abs      string
	info     os.FileInfo
	ancestor bool
}

// resolve walks the existing local prefix of rel. On case-insensitive
// volumes an existing differently-cased name is resolved to its on-disk
// spelling through the parent directory entries.
func (r *localPathResolver) resolve(ctx context.Context, rel string) (localResolvedPath, bool, error) {
	parts := strings.Split(rel, "/")
	actualParts := make([]string, 0, len(parts))
	dirAbs := r.repo
	for i, want := range parts {
		if err := ctx.Err(); err != nil {
			return localResolvedPath{}, false, err
		}
		cached, err := r.cache(dirAbs)
		if err != nil {
			return localResolvedPath{}, false, err
		}
		var name string
		var info os.FileInfo
		if entry, ok := cached.byName[want]; ok {
			info, err = entry.Info()
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return localResolvedPath{}, false, nil
				}
				return localResolvedPath{}, false, err
			}
			name = entry.Name()
		} else {
			info, err = os.Lstat(filepath.Join(dirAbs, want))
			if errors.Is(err, os.ErrNotExist) {
				return localResolvedPath{}, false, nil
			}
			if err != nil {
				return localResolvedPath{}, false, err
			}
			found := false
			for _, entry := range cached.entries {
				if !strings.EqualFold(entry.Name(), want) {
					continue
				}
				entryInfo, infoErr := entry.Info()
				if errors.Is(infoErr, os.ErrNotExist) {
					continue
				}
				if infoErr != nil {
					return localResolvedPath{}, false, infoErr
				}
				if os.SameFile(info, entryInfo) {
					name, info, found = entry.Name(), entryInfo, true
					break
				}
			}
			if !found {
				for _, entry := range cached.entries {
					entryInfo, infoErr := entry.Info()
					if errors.Is(infoErr, os.ErrNotExist) {
						continue
					}
					if infoErr != nil {
						return localResolvedPath{}, false, infoErr
					}
					if os.SameFile(info, entryInfo) {
						name, info, found = entry.Name(), entryInfo, true
						break
					}
				}
			}
			if !found {
				return localResolvedPath{}, false, fmt.Errorf("local path %q changed while checking incoming Git changes", rel)
			}
		}
		actualParts = append(actualParts, name)
		actualRel := strings.Join(actualParts, "/")
		fullAbs := filepath.Join(dirAbs, name)
		last := i == len(parts)-1
		if !last {
			if !info.IsDir() {
				return localResolvedPath{rel: actualRel, abs: fullAbs, info: info, ancestor: true}, true, nil
			}
			dirAbs = fullAbs
			continue
		}
		return localResolvedPath{rel: actualRel, abs: fullAbs, info: info}, true, nil
	}
	return localResolvedPath{}, false, nil
}

func checkLocalCollision(ctx context.Context, repo string, resolver *localPathResolver, tracked trackedPaths, incoming string) (*ignoredCollision, error) {
	resolved, exists, err := resolver.resolve(ctx, incoming)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	if tracked.matches(repo, resolved.rel, resolved.info) {
		return nil, nil
	}
	if resolved.ancestor {
		return &ignoredCollision{Local: resolved.rel, Incoming: incoming}, nil
	}
	if resolved.info.IsDir() {
		localPath, found, err := findUntrackedLocalPath(ctx, repo, resolved.abs, resolved.rel, tracked)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, nil
		}
		return &ignoredCollision{Local: localPath, Incoming: incoming}, nil
	}
	return &ignoredCollision{Local: resolved.rel, Incoming: incoming}, nil
}

func findUntrackedLocalPath(ctx context.Context, repo, absDir, relDir string, tracked trackedPaths) (string, bool, error) {
	entries, err := os.ReadDir(absDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		childRel := relDir + "/" + entry.Name()
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		if info.IsDir() {
			found, ok, err := findUntrackedLocalPath(ctx, repo, filepath.Join(absDir, entry.Name()), childRel, tracked)
			if err != nil {
				return "", false, err
			}
			if ok {
				return found, true, nil
			}
			continue
		}
		if !tracked.matches(repo, childRel, info) {
			return childRel, true, nil
		}
	}
	return "", false, nil
}
