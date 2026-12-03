package syncgit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/naterator/notes/pkg/notebook"
)

func TestSyncCannotDeleteRemoteBranchFromUnbornHEAD(t *testing.T) {
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "origin.git")
	git(t, "init", "--bare", "-b", "main", remote)
	seed := clone(t, base, remote, "seed")
	git(t, "-C", seed.Store.Repo, "commit", "--allow-empty", "-m", "seed")
	git(t, "-C", seed.Store.Repo, "push", "origin", "HEAD:refs/heads/topic")
	before := git(t, "--git-dir", remote, "rev-parse", "refs/heads/topic")
	client := clone(t, base, remote, "client")
	git(t, "-C", client.Store.Repo, "symbolic-ref", "HEAD", "refs/heads/topic")
	git(t, "-C", client.Store.Repo, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/main:refs/remotes/origin/main")
	if err := client.Sync(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	if got := git(t, "--git-dir", remote, "rev-parse", "refs/heads/topic"); got != before {
		t.Fatalf("remote branch changed: %s, want %s", got, before)
	}
	if got := git(t, "-C", client.Store.Repo, "rev-parse", "HEAD"); got != before {
		t.Fatal("did not adopt fetched topic")
	}
	// A configured upstream may have a different name and no tracking
	// ref under the restricted fetch spec.
	git(t, "-C", client.Store.Repo, "branch", "-m", "local-topic")
	git(t, "-C", client.Store.Repo, "update-ref", "-d", "refs/remotes/origin/topic")
	if err := client.Sync(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	if got := git(t, "--git-dir", remote, "for-each-ref", "--format=%(refname)", "refs/heads/local-topic"); got != "" {
		t.Fatalf("sync pushed to the local branch name instead of the configured upstream: %s", got)
	}

	empty := clone(t, base, remote, "empty")
	git(t, "-C", empty.Store.Repo, "symbolic-ref", "HEAD", "refs/heads/unborn")
	if err := empty.Sync(t.Context(), "", false); err == nil || !strings.Contains(err.Error(), "nothing to push") {
		t.Fatalf("empty sync: %v", err)
	}
}

func TestFetchPinsObjectAndFirstPushSetsUpstream(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "origin.git")
	git(t, "init", "--bare", "-b", "main", remote)
	path := filepath.Join(base, "client")
	git(t, "init", "-b", "main", path)
	git(t, "-C", path, "config", "user.name", "fixture")
	git(t, "-C", path, "config", "user.email", "fixture@example.invalid")
	git(t, "-C", path, "remote", "add", "origin", remote)
	client := Client{Store: notebook.New(path, filepath.Join(base, "state"))}
	git(t, "-C", path, "commit", "--allow-empty", "-m", "initial")
	if err := client.Sync(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	if upstream := git(t, "-C", path, "rev-parse", "--abbrev-ref", "@{u}"); upstream != "origin/main" {
		t.Fatal(upstream)
	}
	original := git(t, "-C", path, "rev-parse", "HEAD")
	replacement := git(t, "-C", path, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "independent")
	bin := t.TempDir()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("REAL_GIT", real)
	t.Setenv("REPLACEMENT", replacement)
	script := "#!/bin/sh\nif [ \"$3\" = fetch ]; then\n \"$REAL_GIT\" \"$@\" || exit $?\n exec \"$REAL_GIT\" -C \"$2\" update-ref refs/remotes/origin/main \"$REPLACEMENT\"\nfi\nexec \"$REAL_GIT\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := client.Sync(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	if head := git(t, "--git-dir", remote, "rev-parse", "main"); head != original {
		t.Fatalf("published an unrelated tracking ref: %s", head)
	}
	if refs := git(t, "-C", path, "for-each-ref", "--format=%(refname)", "refs/notes-sync/"); refs != "" {
		t.Fatalf("temporary fetch refs remain: %q", refs)
	}
}

func TestSyncPreservesDifferentBlobStagedAtSamePath(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	base := t.TempDir()
	origin := filepath.Join(base, "origin.git")
	git(t, "init", "--bare", "-b", "main", origin)
	client := clone(t, base, origin, "client")
	file := filepath.Join(client.Store.Repo, "note.md")
	if err := os.WriteFile(file, []byte("working copy\n"), 0600); err != nil {
		t.Fatal(err)
	}
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	shim := t.TempDir()
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("REAL_GIT", real)
	script := `#!/bin/sh
if [ "$3" = write-tree ]; then
    printf 'independent staged copy\n' > "$2/note.md"
    "$REAL_GIT" -C "$2" add note.md || exit $?
    printf 'working copy\n' > "$2/note.md"
fi
exec "$REAL_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(shim, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := client.Sync(t.Context(), "", false); !errors.Is(err, errStagedContentChanged) {
		t.Fatalf("expected same-path staging conflict, got %v", err)
	}
	if got := git(t, "-C", client.Store.Repo, "show", ":note.md"); got != "independent staged copy" {
		t.Fatalf("staged content lost: %q", got)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "working copy\n" {
		t.Fatalf("working file changed: %q, %v", got, err)
	}
	if got := git(t, "--git-dir", origin, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "" {
		t.Fatalf("published an unapproved tree: %s", got)
	}
}
