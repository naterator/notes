package syncgit

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/naterator/notes/pkg/notebook"
)

func collisionFixture(t *testing.T) (base, remote string, local, peer Client) {
	t.Helper()
	gitIsolation(t)
	base = t.TempDir()
	remote = filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	local = clone(t, base, remote, "local")
	if _, err := local.Store.Create(t.Context(), notebook.NewOptions{Title: "Base", Path: "base.md"}); err != nil {
		t.Fatal(err)
	}
	if err := local.Sync(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	peer = clone(t, base, remote, "peer")
	return base, remote, local, peer
}

func addLocalExclude(t *testing.T, repo string, patterns ...string) {
	t.Helper()
	path := filepath.Join(repo, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	for _, pattern := range patterns {
		if _, err := fmt.Fprintln(f, pattern); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeTestFile(t *testing.T, repo, rel, content string) {
	t.Helper()
	full := filepath.Join(repo, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertTestFile(t *testing.T, root, rel, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	if string(got) != want {
		t.Fatalf("%s = %q, want %q", rel, got, want)
	}
}

func moveTestPath(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src, dst); err != nil {
		t.Fatalf("move %s -> %s: %v", src, dst, err)
	}
}

func commitPeerFiles(t *testing.T, peer Client) {
	t.Helper()
	git(t, "-C", peer.Store.Repo, "add", "-A")
	git(t, "-C", peer.Store.Repo, "commit", "-m", "peer changes")
	git(t, "-C", peer.Store.Repo, "push", "origin", "HEAD")
}

func commitLocalFile(t *testing.T, client Client, rel, content string) {
	t.Helper()
	writeTestFile(t, client.Store.Repo, rel, content)
	git(t, "-C", client.Store.Repo, "add", "--", rel)
	git(t, "-C", client.Store.Repo, "commit", "-m", "local changes")
}

func receiptBytes(t *testing.T, client Client) []byte {
	t.Helper()
	path, err := client.statusReceiptPath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSyncProtectsIgnoredPathsBeforeMerge(t *testing.T) {
	for _, divergent := range []bool{false, true} {
		name := "fast-forward"
		if divergent {
			name = "divergent"
		}
		t.Run(name, func(t *testing.T) {
			_, remote, local, peer := collisionFixture(t)
			addLocalExclude(t, local.Store.Repo, "local.md", "local.txt", "shape-file.md", "private-folder/", "unrelated.txt")
			writeTestFile(t, local.Store.Repo, "local.md", "private markdown\n")
			writeTestFile(t, local.Store.Repo, "local.txt", "private text\n")
			writeTestFile(t, local.Store.Repo, "shape-file.md", "private file replaced by directory\n")
			writeTestFile(t, local.Store.Repo, "private-folder/secret.md", "private folder replaced by file\n")
			writeTestFile(t, local.Store.Repo, "unrelated.txt", "unrelated ignored\n")
			if divergent {
				commitLocalFile(t, local, "local-work.md", "# Local work\n")
			}

			writeTestFile(t, peer.Store.Repo, "local.md", "# Incoming markdown\n")
			writeTestFile(t, peer.Store.Repo, "local.txt", "incoming text\n")
			writeTestFile(t, peer.Store.Repo, "shape-file.md/child.md", "# Incoming child\n")
			writeTestFile(t, peer.Store.Repo, "private-folder", "incoming file\n")
			commitPeerFiles(t, peer)

			peerHead := git(t, "--git-dir", remote, "rev-parse", "main")
			localHeadBefore := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD")
			receiptBefore := receiptBytes(t, local)

			err := local.Sync(t.Context(), "", false)
			if err == nil {
				t.Fatal("sync overwrote ignored local paths")
			}
			for _, want := range []string{"local.md", "local.txt", "shape-file.md", "private-folder", "ignored", "incoming"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("collision error omitted %q: %v", want, err)
				}
			}
			assertTestFile(t, local.Store.Repo, "local.md", "private markdown\n")
			assertTestFile(t, local.Store.Repo, "local.txt", "private text\n")
			assertTestFile(t, local.Store.Repo, "shape-file.md", "private file replaced by directory\n")
			assertTestFile(t, local.Store.Repo, "private-folder/secret.md", "private folder replaced by file\n")
			assertTestFile(t, local.Store.Repo, "unrelated.txt", "unrelated ignored\n")
			if info, statErr := os.Lstat(filepath.Join(local.Store.Repo, "shape-file.md")); statErr != nil || !info.Mode().IsRegular() {
				t.Fatalf("ignored file was replaced by a directory: %v, %v", info, statErr)
			}
			if info, statErr := os.Stat(filepath.Join(local.Store.Repo, "private-folder")); statErr != nil || !info.IsDir() {
				t.Fatalf("ignored directory was replaced by a file: %v, %v", info, statErr)
			}
			if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
				t.Fatalf("failed sync changed receipt: %q -> %q", receiptBefore, got)
			}
			status, err := local.Status(t.Context())
			if err != nil || !status.ReceiptKnown || status.LastCommit != strings.Split(string(receiptBefore), "\n")[1] {
				t.Fatalf("failed sync changed receipt status: %+v, %v", status, err)
			}
			if got := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD"); got != localHeadBefore {
				t.Fatalf("failed sync changed local HEAD: %s -> %s", localHeadBefore, got)
			}
			if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != peerHead {
				t.Fatalf("failed sync changed remote main: %s -> %s", peerHead, got)
			}

			backup := t.TempDir()
			for _, rel := range []string{"local.md", "local.txt", "shape-file.md", "private-folder"} {
				moveTestPath(t, filepath.Join(local.Store.Repo, filepath.FromSlash(rel)), filepath.Join(backup, filepath.FromSlash(rel)))
			}
			if err := local.Sync(t.Context(), "", false); err != nil {
				t.Fatalf("retry after moving ignored collisions: %v", err)
			}
			assertTestFile(t, local.Store.Repo, "local.md", "# Incoming markdown\n")
			assertTestFile(t, local.Store.Repo, "local.txt", "incoming text\n")
			assertTestFile(t, local.Store.Repo, "shape-file.md/child.md", "# Incoming child\n")
			assertTestFile(t, local.Store.Repo, "private-folder", "incoming file\n")
			assertTestFile(t, local.Store.Repo, "unrelated.txt", "unrelated ignored\n")
			assertTestFile(t, backup, "local.md", "private markdown\n")
			assertTestFile(t, backup, "local.txt", "private text\n")
			assertTestFile(t, backup, "shape-file.md", "private file replaced by directory\n")
			assertTestFile(t, backup, "private-folder/secret.md", "private folder replaced by file\n")
			if got := receiptBytes(t, local); bytes.Equal(got, receiptBefore) {
				t.Fatal("successful retry did not update the receipt")
			}
			localHead := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD")
			if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != localHead {
				t.Fatalf("successful retry did not publish local HEAD: remote=%s local=%s", got, localHead)
			}
			if divergent {
				if got := git(t, "-C", local.Store.Repo, "show", "HEAD:local-work.md"); got != "# Local work" {
					t.Fatalf("retry lost local commit: %q", got)
				}
				if got := git(t, "--git-dir", remote, "show", "main:local-work.md"); got != "# Local work" {
					t.Fatalf("retry did not publish local commit: %q", got)
				}
			}
		})
	}
}

func TestSyncProtectsIgnoredDirectoryEntriesWithArbitraryNames(t *testing.T) {
	_, remote, local, peer := collisionFixture(t)
	addLocalExclude(t, local.Store.Repo, "private/")
	names := []string{
		"space name.md",
		"bracket [draft].md",
		"-leading-dash.md",
		"unicodé-笔记.md",
		"quote'apostrophe.md",
		"$dollar&amp;semi;colon.md",
	}
	if runtime.GOOS != "windows" {
		names = append(names,
			"line\nbreak.md",
			"tab\tcolumn.md",
			`quote"double.md`,
			"star*question?.md",
			`back\slash.md`,
			"trailing space.md",
		)
	}
	for i, name := range names {
		writeTestFile(t, local.Store.Repo, "private/"+name, fmt.Sprintf("local %d\n", i))
		writeTestFile(t, peer.Store.Repo, "private/"+name, fmt.Sprintf("incoming %d\n", i))
	}
	writeTestFile(t, local.Store.Repo, "private/unrelated.md", "unrelated local\n")
	commitPeerFiles(t, peer)

	remoteHead := git(t, "--git-dir", remote, "rev-parse", "main")
	receiptBefore := receiptBytes(t, local)
	err := local.Sync(t.Context(), "", false)
	if err == nil {
		t.Fatal("sync overwrote ignored files with unusual names")
	}
	for _, want := range []string{"ignored", "incoming"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("collision error omitted %q: %v", want, err)
		}
	}
	for i, name := range names {
		rel := "private/" + name
		want := strconv.Quote(rel)
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("collision error omitted %s: %v", want, err)
		}
		assertTestFile(t, local.Store.Repo, rel, fmt.Sprintf("local %d\n", i))
	}
	assertTestFile(t, local.Store.Repo, "private/unrelated.md", "unrelated local\n")
	if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
		t.Fatalf("failed sync changed receipt: %q -> %q", receiptBefore, got)
	}
	if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
		t.Fatalf("failed sync changed remote main: %s -> %s", remoteHead, got)
	}

	backup := t.TempDir()
	for _, name := range names {
		moveTestPath(t, filepath.Join(local.Store.Repo, "private", name), filepath.Join(backup, name))
	}
	if err := local.Sync(t.Context(), "", false); err != nil {
		t.Fatalf("retry after moving unusual ignored files: %v", err)
	}
	for i, name := range names {
		rel := "private/" + name
		assertTestFile(t, local.Store.Repo, rel, fmt.Sprintf("incoming %d\n", i))
		assertTestFile(t, backup, name, fmt.Sprintf("local %d\n", i))
	}
	assertTestFile(t, local.Store.Repo, "private/unrelated.md", "unrelated local\n")
	if got := receiptBytes(t, local); bytes.Equal(got, receiptBefore) {
		t.Fatal("successful retry did not update the receipt")
	}
}

func TestSyncDistinguishesIncomingChangesFromUnchangedRemotePaths(t *testing.T) {
	t.Run("origin unchanged", func(t *testing.T) {
		_, remote, local, _ := collisionFixture(t)
		git(t, "-C", local.Store.Repo, "rm", "base.md")
		git(t, "-C", local.Store.Repo, "commit", "-m", "delete base")
		addLocalExclude(t, local.Store.Repo, "base.md")
		writeTestFile(t, local.Store.Repo, "base.md", "# Private base\n")
		receiptBefore := receiptBytes(t, local)

		if err := local.Sync(t.Context(), "", false); err != nil {
			t.Fatalf("unchanged origin path blocked sync: %v", err)
		}
		assertTestFile(t, local.Store.Repo, "base.md", "# Private base\n")
		if got := receiptBytes(t, local); bytes.Equal(got, receiptBefore) {
			t.Fatal("successful sync did not update the receipt")
		}
		if err := exec.Command("git", "--git-dir", remote, "cat-file", "-e", "main:base.md").Run(); err == nil {
			t.Fatal("local deletion was not published")
		}
	})

	t.Run("peer adds unrelated note", func(t *testing.T) {
		_, remote, local, peer := collisionFixture(t)
		git(t, "-C", local.Store.Repo, "rm", "base.md")
		git(t, "-C", local.Store.Repo, "commit", "-m", "delete base")
		addLocalExclude(t, local.Store.Repo, "base.md")
		writeTestFile(t, local.Store.Repo, "base.md", "# Private base\n")
		writeTestFile(t, peer.Store.Repo, "other.md", "# Other\n")
		commitPeerFiles(t, peer)
		receiptBefore := receiptBytes(t, local)

		if err := local.Sync(t.Context(), "", false); err != nil {
			t.Fatalf("unchanged remote ancestor blocked unrelated incoming change: %v", err)
		}
		assertTestFile(t, local.Store.Repo, "base.md", "# Private base\n")
		assertTestFile(t, local.Store.Repo, "other.md", "# Other\n")
		if got := receiptBytes(t, local); bytes.Equal(got, receiptBefore) {
			t.Fatal("successful sync did not update the receipt")
		}
		if got := git(t, "--git-dir", remote, "show", "main:other.md"); got != "# Other" {
			t.Fatalf("incoming note was not merged and pushed: %q", got)
		}
		if err := exec.Command("git", "--git-dir", remote, "cat-file", "-e", "main:base.md").Run(); err == nil {
			t.Fatal("local deletion was not published")
		}
	})

	t.Run("peer modifies deleted path", func(t *testing.T) {
		_, remote, local, peer := collisionFixture(t)
		git(t, "-C", local.Store.Repo, "rm", "base.md")
		git(t, "-C", local.Store.Repo, "commit", "-m", "delete base")
		addLocalExclude(t, local.Store.Repo, "base.md")
		writeTestFile(t, local.Store.Repo, "base.md", "# Private base\n")
		writeTestFile(t, peer.Store.Repo, "base.md", "# Remote modified base\n")
		commitPeerFiles(t, peer)
		peerHead := git(t, "--git-dir", remote, "rev-parse", "main")
		localHead := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD")
		receiptBefore := receiptBytes(t, local)

		err := local.Sync(t.Context(), "", false)
		if err == nil {
			t.Fatal("incoming modification of deleted tracked path overwrote private copy")
		}
		for _, want := range []string{"base.md", "ignored", "incoming"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("collision error omitted %q: %v", want, err)
			}
		}
		assertTestFile(t, local.Store.Repo, "base.md", "# Private base\n")
		if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
			t.Fatalf("failed sync changed receipt: %q -> %q", receiptBefore, got)
		}
		if got := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD"); got != localHead {
			t.Fatalf("failed sync changed local HEAD: %s -> %s", localHead, got)
		}
		if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != peerHead {
			t.Fatalf("failed sync changed remote main: %s -> %s", peerHead, got)
		}

		backup := t.TempDir()
		moveTestPath(t, filepath.Join(local.Store.Repo, "base.md"), filepath.Join(backup, "base.md"))
		if err := local.Sync(t.Context(), "", false); !errors.Is(err, ErrConflict) {
			t.Fatalf("modify/delete hazard was not reported as a conflict: %v", err)
		}
		assertTestFile(t, backup, "base.md", "# Private base\n")
		if got := git(t, "-C", local.Store.Repo, "status", "--porcelain=v1"); got != "" {
			t.Fatalf("modify/delete conflict left merge state behind: %q", got)
		}
	})
}

func directoryRenameFixture(t *testing.T) (remote string, local, peer Client) {
	t.Helper()
	gitIsolation(t)
	base := t.TempDir()
	remote = filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	seed := clone(t, base, remote, "seed")
	writeTestFile(t, seed.Store.Repo, "old/base.md", "# Base\n")
	git(t, "-C", seed.Store.Repo, "add", "-A")
	git(t, "-C", seed.Store.Repo, "commit", "-m", "base")
	git(t, "-C", seed.Store.Repo, "push", "origin", "HEAD")
	local = clone(t, base, remote, "local")
	if err := local.Sync(t.Context(), "", false); err != nil {
		t.Fatalf("initial local sync for receipt: %v", err)
	}
	peer = clone(t, base, remote, "peer")
	git(t, "-C", local.Store.Repo, "mv", "old", "new")
	git(t, "-C", local.Store.Repo, "commit", "-m", "rename old to new")
	addLocalExclude(t, local.Store.Repo, "/new/extra.md")
	writeTestFile(t, local.Store.Repo, "new/extra.md", "private new extra\n")
	writeTestFile(t, peer.Store.Repo, "old/extra.md", "peer extra\n")
	commitPeerFiles(t, peer)
	return remote, local, peer
}

func TestSyncProtectsSynthesizedDirectoryRenameDestinations(t *testing.T) {
	for _, tc := range []struct {
		name, directoryRenames string
	}{
		{name: "directory rename conflict"},
		{name: "directory renames enabled", directoryRenames: "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote, local, _ := directoryRenameFixture(t)
			if tc.directoryRenames != "" {
				git(t, "-C", local.Store.Repo, "config", "merge.directoryRenames", tc.directoryRenames)
			}
			remoteHead := git(t, "--git-dir", remote, "rev-parse", "main")
			localHead := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD")
			receiptBefore := receiptBytes(t, local)

			err := local.Sync(t.Context(), "", false)
			if err == nil {
				t.Fatal("sync overwrote synthesized directory rename destination")
			}
			for _, want := range []string{"new/extra.md", "ignored", "incoming"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("collision error omitted %q: %v", want, err)
				}
			}
			assertTestFile(t, local.Store.Repo, "new/extra.md", "private new extra\n")
			if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
				t.Fatalf("failed sync changed receipt: %q -> %q", receiptBefore, got)
			}
			if got := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD"); got != localHead {
				t.Fatalf("failed sync changed local HEAD: %s -> %s", localHead, got)
			}
			if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
				t.Fatalf("failed sync changed remote main: %s -> %s", remoteHead, got)
			}
			if got := git(t, "-C", local.Store.Repo, "status", "--porcelain=v1"); got != "" {
				t.Fatalf("failed sync left local changes behind: %q", got)
			}

			backup := t.TempDir()
			moveTestPath(t, filepath.Join(local.Store.Repo, "new", "extra.md"), filepath.Join(backup, "extra.md"))
			if tc.directoryRenames == "true" {
				if err := local.Sync(t.Context(), "", false); err != nil {
					t.Fatalf("retry after moving synthesized collision: %v", err)
				}
				assertTestFile(t, local.Store.Repo, "new/extra.md", "peer extra\n")
				assertTestFile(t, backup, "extra.md", "private new extra\n")
				if got := receiptBytes(t, local); bytes.Equal(got, receiptBefore) {
					t.Fatal("successful retry did not update the receipt")
				}
				localHead = git(t, "-C", local.Store.Repo, "rev-parse", "HEAD")
				if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != localHead {
					t.Fatalf("successful retry did not publish HEAD: remote=%s local=%s", got, localHead)
				}
				return
			}
			if err := local.Sync(t.Context(), "", false); !errors.Is(err, ErrConflict) {
				t.Fatalf("directory rename conflict was not reported after moving the local copy: %v", err)
			}
			assertTestFile(t, backup, "extra.md", "private new extra\n")
			if got := git(t, "-C", local.Store.Repo, "status", "--porcelain=v1"); got != "" {
				t.Fatalf("directory rename conflict left merge state behind: %q", got)
			}
			if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
				t.Fatalf("conflicted retry changed receipt: %q -> %q", receiptBefore, got)
			}
			if got := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD"); got != localHead {
				t.Fatalf("conflicted retry changed local HEAD: %s -> %s", localHead, got)
			}
			if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
				t.Fatalf("conflicted retry changed remote main: %s -> %s", remoteHead, got)
			}
		})
	}
}

func generatedConflictFixture(t *testing.T) (remote string, local, peer Client) {
	t.Helper()
	gitIsolation(t)
	base := t.TempDir()
	remote = filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	seed := clone(t, base, remote, "seed")
	writeTestFile(t, seed.Store.Repo, "readme.md", "# Base\n")
	git(t, "-C", seed.Store.Repo, "add", "-A")
	git(t, "-C", seed.Store.Repo, "commit", "-m", "base")
	git(t, "-C", seed.Store.Repo, "push", "origin", "HEAD")
	local = clone(t, base, remote, "local")
	if err := local.Sync(t.Context(), "", false); err != nil {
		t.Fatalf("initial local sync for receipt: %v", err)
	}
	peer = clone(t, base, remote, "peer")
	writeTestFile(t, local.Store.Repo, "notes", "local file notes\n")
	git(t, "-C", local.Store.Repo, "add", "notes")
	git(t, "-C", local.Store.Repo, "commit", "-m", "local notes file")
	addLocalExclude(t, local.Store.Repo, "notes~HEAD")
	writeTestFile(t, local.Store.Repo, "notes~HEAD", "private tilde bytes\n")
	writeTestFile(t, peer.Store.Repo, "notes/hi.md", "# Peer hi\n")
	commitPeerFiles(t, peer)
	return remote, local, peer
}

func TestSyncProtectsGeneratedConflictPathWithHEADLabel(t *testing.T) {
	remote, local, _ := generatedConflictFixture(t)
	remoteHead := git(t, "--git-dir", remote, "rev-parse", "main")
	localHead := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD")
	receiptBefore := receiptBytes(t, local)

	err := local.Sync(t.Context(), "", false)
	if err == nil {
		t.Fatal("sync overwrote generated conflict path notes~HEAD")
	}
	for _, want := range []string{"notes~HEAD", "ignored", "incoming"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("collision error omitted %q: %v", want, err)
		}
	}
	assertTestFile(t, local.Store.Repo, "notes~HEAD", "private tilde bytes\n")
	assertTestFile(t, local.Store.Repo, "notes", "local file notes\n")
	if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
		t.Fatalf("failed sync changed receipt: %q -> %q", receiptBefore, got)
	}
	if got := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD"); got != localHead {
		t.Fatalf("failed sync changed local HEAD: %s -> %s", localHead, got)
	}
	if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
		t.Fatalf("failed sync changed remote main: %s -> %s", remoteHead, got)
	}
	if got := git(t, "-C", local.Store.Repo, "status", "--porcelain=v1"); got != "" {
		t.Fatalf("failed sync left local changes behind: %q", got)
	}

	backup := t.TempDir()
	moveTestPath(t, filepath.Join(local.Store.Repo, "notes~HEAD"), filepath.Join(backup, "notes~HEAD"))
	if err := local.Sync(t.Context(), "", false); !errors.Is(err, ErrConflict) {
		t.Fatalf("file/directory conflict was not reported after moving ignored copy: %v", err)
	}
	assertTestFile(t, backup, "notes~HEAD", "private tilde bytes\n")
	assertTestFile(t, local.Store.Repo, "notes", "local file notes\n")
	if _, statErr := os.Lstat(filepath.Join(local.Store.Repo, "notes~HEAD")); !os.IsNotExist(statErr) {
		t.Fatalf("conflict abort left generated notes~HEAD behind: %v", statErr)
	}
	if got := git(t, "-C", local.Store.Repo, "status", "--porcelain=v1"); got != "" {
		t.Fatalf("file/directory conflict left merge state behind: %q", got)
	}
	if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
		t.Fatalf("conflicted retry changed receipt: %q -> %q", receiptBefore, got)
	}
	if got := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD"); got != localHead {
		t.Fatalf("conflicted retry changed local HEAD: %s -> %s", localHead, got)
	}
	if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
		t.Fatalf("conflicted retry changed remote main: %s -> %s", remoteHead, got)
	}
}

func installGitShim(t *testing.T, script string) {
	t.Helper()
	skipPOSIXShell(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NOTES_REAL_GIT", realGit)
}

const oldGitShim = `#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = "--write-tree" ]; then
        printf 'usage: git merge-tree <base-tree> <branch1> <branch2>\n' >&2
        exit 129
    fi
done
exec "$NOTES_REAL_GIT" "$@"
`

func TestSyncOldGitFallback(t *testing.T) {
	t.Run("fast-forward allows unrelated ignored path", func(t *testing.T) {
		_, _, local, peer := collisionFixture(t)
		addLocalExclude(t, local.Store.Repo, "unrelated.txt")
		writeTestFile(t, local.Store.Repo, "unrelated.txt", "keep me\n")
		writeTestFile(t, peer.Store.Repo, "incoming.md", "# Incoming\n")
		commitPeerFiles(t, peer)
		installGitShim(t, oldGitShim)
		receiptBefore := receiptBytes(t, local)

		if err := local.Sync(t.Context(), "", false); err != nil {
			t.Fatalf("old Git fast-forward fallback failed: %v", err)
		}
		assertTestFile(t, local.Store.Repo, "incoming.md", "# Incoming\n")
		assertTestFile(t, local.Store.Repo, "unrelated.txt", "keep me\n")
		if got := receiptBytes(t, local); bytes.Equal(got, receiptBefore) {
			t.Fatal("successful fallback sync did not update the receipt")
		}
	})

	t.Run("fast-forward blocks direct ignored collision", func(t *testing.T) {
		_, _, local, peer := collisionFixture(t)
		addLocalExclude(t, local.Store.Repo, "local.md")
		writeTestFile(t, local.Store.Repo, "local.md", "private\n")
		writeTestFile(t, peer.Store.Repo, "local.md", "incoming\n")
		commitPeerFiles(t, peer)
		installGitShim(t, oldGitShim)
		receiptBefore := receiptBytes(t, local)

		err := local.Sync(t.Context(), "", false)
		if err == nil {
			t.Fatal("old Git fallback overwrote direct ignored collision")
		}
		for _, want := range []string{"local.md", "ignored", "incoming"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("collision error omitted %q: %v", want, err)
			}
		}
		assertTestFile(t, local.Store.Repo, "local.md", "private\n")
		if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
			t.Fatalf("failed fallback sync changed receipt: %q -> %q", receiptBefore, got)
		}
	})

	t.Run("divergent merge without untracked files still works", func(t *testing.T) {
		_, remote, local, peer := collisionFixture(t)
		commitLocalFile(t, local, "local-work.md", "# Local work\n")
		writeTestFile(t, peer.Store.Repo, "remote.md", "# Remote\n")
		commitPeerFiles(t, peer)
		installGitShim(t, oldGitShim)

		if err := local.Sync(t.Context(), "", false); err != nil {
			t.Fatalf("old Git divergent merge without untracked files failed: %v", err)
		}
		assertTestFile(t, local.Store.Repo, "remote.md", "# Remote\n")
		assertTestFile(t, local.Store.Repo, "local-work.md", "# Local work\n")
		if got := git(t, "--git-dir", remote, "show", "main:local-work.md"); got != "# Local work" {
			t.Fatalf("old Git divergent merge did not publish local note: %q", got)
		}
	})

	t.Run("divergent directory rename with ignored file fails closed and retries", func(t *testing.T) {
		remote, local, _ := directoryRenameFixture(t)
		git(t, "-C", local.Store.Repo, "config", "merge.directoryRenames", "true")
		installGitShim(t, oldGitShim)
		remoteHead := git(t, "--git-dir", remote, "rev-parse", "main")
		localHead := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD")
		receiptBefore := receiptBytes(t, local)

		err := local.Sync(t.Context(), "", false)
		if err == nil {
			t.Fatal("old Git fallback silently merged an unpredictable divergent history")
		}
		for _, want := range []string{"merge-tree --write-tree", "ignored", "untracked", "move", "upgrade", "new/extra.md"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("prediction refusal omitted %q: %v", want, err)
			}
		}
		assertTestFile(t, local.Store.Repo, "new/extra.md", "private new extra\n")
		if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
			t.Fatalf("refused merge changed receipt: %q -> %q", receiptBefore, got)
		}
		if got := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD"); got != localHead {
			t.Fatalf("refused merge changed local HEAD: %s -> %s", localHead, got)
		}
		if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
			t.Fatalf("refused merge changed remote main: %s -> %s", remoteHead, got)
		}
		if got := git(t, "-C", local.Store.Repo, "status", "--porcelain=v1"); got != "" {
			t.Fatalf("refused merge left local changes behind: %q", got)
		}

		backup := t.TempDir()
		moveTestPath(t, filepath.Join(local.Store.Repo, "new", "extra.md"), filepath.Join(backup, "extra.md"))
		if err := local.Sync(t.Context(), "", false); err != nil {
			t.Fatalf("old Git retry after moving ignored file failed: %v", err)
		}
		assertTestFile(t, local.Store.Repo, "new/extra.md", "peer extra\n")
		assertTestFile(t, backup, "extra.md", "private new extra\n")
		if got := receiptBytes(t, local); bytes.Equal(got, receiptBefore) {
			t.Fatal("successful old Git retry did not update the receipt")
		}
		localHead = git(t, "-C", local.Store.Repo, "rev-parse", "HEAD")
		if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != localHead {
			t.Fatalf("successful old Git retry did not publish HEAD: remote=%s local=%s", got, localHead)
		}
	})
}

func TestSyncMergePredictionFailuresFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		want         string
	}{
		{
			name: "malformed output",
			script: `#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = "--write-tree" ]; then
        printf 'malformed merge prediction'
        exit 0
    fi
done
exec "$NOTES_REAL_GIT" "$@"
`,
			want: "malformed",
		},
		{
			name: "unexpected failure",
			script: `#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = "--write-tree" ]; then
        printf 'diagnostic: merge-tree failed unexpectedly\n' >&2
        exit 7
    fi
done
exec "$NOTES_REAL_GIT" "$@"
`,
			want: "diagnostic: merge-tree failed unexpectedly",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote, local, _ := directoryRenameFixture(t)
			git(t, "-C", local.Store.Repo, "config", "merge.directoryRenames", "true")
			installGitShim(t, tc.script)
			remoteHead := git(t, "--git-dir", remote, "rev-parse", "main")
			localHead := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD")
			receiptBefore := receiptBytes(t, local)

			err := local.Sync(t.Context(), "", false)
			if err == nil {
				t.Fatal("merge prediction failure was ignored")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("prediction error omitted %q: %v", tc.want, err)
			}
			if tc.name == "malformed output" {
				for _, want := range []string{"merge-tree", "ignored", "untracked", "move"} {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("malformed prediction error omitted %q: %v", want, err)
					}
				}
			}
			assertTestFile(t, local.Store.Repo, "new/extra.md", "private new extra\n")
			if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
				t.Fatalf("failed prediction changed receipt: %q -> %q", receiptBefore, got)
			}
			if got := git(t, "-C", local.Store.Repo, "rev-parse", "HEAD"); got != localHead {
				t.Fatalf("failed prediction changed local HEAD: %s -> %s", localHead, got)
			}
			if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
				t.Fatalf("failed prediction changed remote main: %s -> %s", remoteHead, got)
			}
		})
	}
}

func trackedSubFixture(t *testing.T) (remote string, local, peer Client) {
	t.Helper()
	gitIsolation(t)
	base := t.TempDir()
	remote = filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	seed := clone(t, base, remote, "seed")
	writeTestFile(t, seed.Store.Repo, "sub/a.md", "# Base\n")
	git(t, "-C", seed.Store.Repo, "add", "-A")
	git(t, "-C", seed.Store.Repo, "commit", "-m", "base")
	git(t, "-C", seed.Store.Repo, "push", "origin", "HEAD")
	local = clone(t, base, remote, "local")
	if err := local.Sync(t.Context(), "", false); err != nil {
		t.Fatalf("initial local sync for receipt: %v", err)
	}
	peer = clone(t, base, remote, "peer")
	return remote, local, peer
}

func TestSyncMatchesTrackedSpellingOnCaseInsensitiveVolume(t *testing.T) {
	remote, local, peer := trackedSubFixture(t)
	if !filesystemCaseInsensitive(t, local.Store.Repo) {
		t.Skip("requires a case-insensitive volume")
	}
	if err := os.Rename(filepath.Join(local.Store.Repo, "sub"), filepath.Join(local.Store.Repo, "Sub")); err != nil {
		t.Fatal(err)
	}
	if got := git(t, "-C", local.Store.Repo, "status", "--porcelain=v1"); got != "" {
		t.Fatalf("disk case rename should leave Git status clean: %q", got)
	}
	git(t, "-C", peer.Store.Repo, "rm", "sub/a.md")
	if err := os.RemoveAll(filepath.Join(peer.Store.Repo, "sub")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, peer.Store.Repo, "sub", "peer file replacing directory\n")
	commitPeerFiles(t, peer)

	if err := local.Sync(t.Context(), "", false); err != nil {
		t.Fatalf("tracked path with on-disk casing difference was reported as ignored collision: %v", err)
	}
	assertTestFile(t, local.Store.Repo, "sub", "peer file replacing directory\n")
	if info, err := os.Stat(filepath.Join(local.Store.Repo, "sub")); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("incoming file did not replace the tracked directory: %v, %v", info, err)
	}
	if got := git(t, "-C", local.Store.Repo, "status", "--porcelain=v1"); got != "" {
		t.Fatalf("successful sync left local changes behind: %q", got)
	}
	if got := git(t, "--git-dir", remote, "rev-parse", "main"); got == "" {
		t.Fatal("remote main missing")
	}
}

func TestSyncProtectsIgnoredCaseSiblingOnCaseSensitiveVolume(t *testing.T) {
	remote, local, peer := trackedSubFixture(t)
	if filesystemCaseInsensitive(t, local.Store.Repo) {
		t.Skip("requires a case-sensitive volume")
	}
	addLocalExclude(t, local.Store.Repo, "Sub/a.md")
	writeTestFile(t, local.Store.Repo, "Sub/a.md", "ignored sibling\n")
	writeTestFile(t, peer.Store.Repo, "Sub/a.md", "# Remote sibling\n")
	commitPeerFiles(t, peer)
	remoteHead := git(t, "--git-dir", remote, "rev-parse", "main")
	receiptBefore := receiptBytes(t, local)

	err := local.Sync(t.Context(), "", false)
	if err == nil {
		t.Fatal("ignored case sibling was treated as the tracked path")
	}
	for _, want := range []string{"Sub/a.md", "ignored", "incoming"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("collision error omitted %q: %v", want, err)
		}
	}
	assertTestFile(t, local.Store.Repo, "Sub/a.md", "ignored sibling\n")
	assertTestFile(t, local.Store.Repo, "sub/a.md", "# Base\n")
	if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
		t.Fatalf("failed sync changed receipt: %q -> %q", receiptBefore, got)
	}
	if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
		t.Fatalf("failed sync changed remote main: %s -> %s", remoteHead, got)
	}
}

func TestSyncCollisionErrorDeduplicatesByLocalPath(t *testing.T) {
	_, remote, local, peer := collisionFixture(t)
	addLocalExclude(t, local.Store.Repo, "foo")
	writeTestFile(t, local.Store.Repo, "foo", "private foo\n")
	for i := 0; i < 300; i++ {
		writeTestFile(t, peer.Store.Repo, fmt.Sprintf("foo/file-%03d.md", i), fmt.Sprintf("# Incoming %d\n", i))
	}
	commitPeerFiles(t, peer)
	remoteHead := git(t, "--git-dir", remote, "rev-parse", "main")
	receiptBefore := receiptBytes(t, local)

	err := local.Sync(t.Context(), "", false)
	if err == nil {
		t.Fatal("sync overwrote ignored file obstructing incoming directory")
	}
	message := err.Error()
	if got := strings.Count(message, "foo/file-"); got != 1 {
		t.Fatalf("collision error should include one incoming example, got %d: %v", got, err)
	}
	if len(message) > 400 {
		t.Fatalf("collision error too large (%d bytes): %v", len(message), err)
	}
	for _, want := range []string{`"foo"`, "ignored", "incoming"} {
		if !strings.Contains(message, want) {
			t.Fatalf("collision error omitted %q: %v", want, err)
		}
	}
	assertTestFile(t, local.Store.Repo, "foo", "private foo\n")
	if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
		t.Fatalf("failed sync changed receipt: %q -> %q", receiptBefore, got)
	}
	if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
		t.Fatalf("failed sync changed remote main: %s -> %s", remoteHead, got)
	}
}

func filesystemCaseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	f, err := os.CreateTemp(dir, "CaseProbe*")
	if err != nil {
		t.Fatal(err)
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(name)
	lower := filepath.Join(filepath.Dir(name), strings.ToLower(filepath.Base(name)))
	_, err = os.Lstat(lower)
	return err == nil
}

func TestSyncProtectsIgnoredCaseCollision(t *testing.T) {
	for _, tc := range []struct {
		name, localName, incomingName string
	}{
		{name: "local capital", localName: "Case.md", incomingName: "case.md"},
		{name: "local lower", localName: "case.md", incomingName: "Case.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, remote, local, peer := collisionFixture(t)
			insensitive := filesystemCaseInsensitive(t, local.Store.Repo)
			addLocalExclude(t, local.Store.Repo, tc.localName)
			writeTestFile(t, local.Store.Repo, tc.localName, "local bytes\n")
			writeTestFile(t, peer.Store.Repo, tc.incomingName, "incoming bytes\n")
			commitPeerFiles(t, peer)

			remoteHead := git(t, "--git-dir", remote, "rev-parse", "main")
			receiptBefore := receiptBytes(t, local)
			err := local.Sync(t.Context(), "", false)
			if !insensitive {
				if err != nil {
					t.Fatalf("case-sensitive volume rejected distinct names: %v", err)
				}
				assertTestFile(t, local.Store.Repo, tc.localName, "local bytes\n")
				assertTestFile(t, local.Store.Repo, tc.incomingName, "incoming bytes\n")
				if got := receiptBytes(t, local); bytes.Equal(got, receiptBefore) {
					t.Fatal("successful sync did not update the receipt")
				}
				return
			}
			if err == nil {
				t.Fatalf("sync overwrote ignored %s with incoming %s", tc.localName, tc.incomingName)
			}
			for _, want := range []string{tc.localName, tc.incomingName, "ignored", "incoming"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("collision error omitted %q: %v", want, err)
				}
			}
			assertTestFile(t, local.Store.Repo, tc.localName, "local bytes\n")
			if got := receiptBytes(t, local); !bytes.Equal(got, receiptBefore) {
				t.Fatalf("failed sync changed receipt: %q -> %q", receiptBefore, got)
			}
			if got := git(t, "--git-dir", remote, "rev-parse", "main"); got != remoteHead {
				t.Fatalf("failed sync changed remote main: %s -> %s", remoteHead, got)
			}

			backup := t.TempDir()
			moveTestPath(t, filepath.Join(local.Store.Repo, tc.localName), filepath.Join(backup, tc.localName))
			if err := local.Sync(t.Context(), "", false); err != nil {
				t.Fatalf("retry after moving ignored case collision: %v", err)
			}
			assertTestFile(t, local.Store.Repo, tc.incomingName, "incoming bytes\n")
			assertTestFile(t, backup, tc.localName, "local bytes\n")
			if got := receiptBytes(t, local); bytes.Equal(got, receiptBefore) {
				t.Fatal("successful retry did not update the receipt")
			}
		})
	}
}
