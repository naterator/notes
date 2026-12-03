package syncgit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// fetchBranch captures the commit from this fetch in a private ref. Concurrent
// Git clients can update FETCH_HEAD or origin/<branch> without changing it.
func (g Client) fetchBranch(ctx context.Context, remoteBranch string) (revision string, err error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	dest := "refs/notes-sync/" + hex.EncodeToString(nonce[:])
	source := "refs/heads/" + remoteBranch
	defer func() {
		// A canceled fetch may have installed its ref before returning.
		cleanupCtx, cancel := g.cleanupContext(ctx)
		defer cancel()
		_, cleanupErr := g.run(cleanupCtx, false, "update-ref", "-d", dest)
		if cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()
	_, err = g.run(ctx, true, "fetch", "--no-tags", "origin", source+":"+dest)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", err
		}
		// A new notebook has no remote branch yet. Git has no distinct fetch
		// exit code for an absent ref; ls-remote returns 2 for that case.
		if _, probeErr := g.run(ctx, true, "ls-remote", "--exit-code", "--heads", "origin", source); gitExitStatus(probeErr, 2) {
			return "", nil
		}
		return "", err
	}
	out, err := g.run(ctx, false, "rev-parse", "--verify", dest+"^{commit}")
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(out)
	if !validCommitID(oid) {
		return "", fmt.Errorf("invalid commit ID from fetch: %q", oid)
	}
	return oid, nil
}

func validCommitID(oid string) bool {
	if len(oid) != 40 && len(oid) != 64 {
		return false
	}
	_, err := hex.DecodeString(oid)
	return err == nil && strings.Trim(oid, "0") != ""
}

// A SHA-based push cannot infer the local tracking branch through -u.
func (g Client) setUpstream(ctx context.Context, local, remote string) error {
	key := "branch." + local
	if _, err := g.run(ctx, false, "config", "--local", key+".remote", "origin"); err != nil {
		return err
	}
	_, err := g.run(ctx, false, "config", "--local", "--replace-all", key+".merge", "refs/heads/"+remote)
	return err
}

// verifiedMergeResult identifies a no-op, a fast-forward, or a two-parent
// merge of the revisions we checked. An independent commit after Git returns
// from merge must stay local even if it leaves a clean index and worktree.
func (g Client) verifiedMergeResult(ctx context.Context, local, fetched string) (string, error) {
	head, err := g.headRevision(ctx)
	if err != nil {
		return "", err
	}
	if head == fetched || head == local && head != "" {
		return head, nil
	}
	if local != "" && validCommitID(head) {
		parents, err := g.run(ctx, false, "show", "-s", "--no-show-signature", "--format=%P", head)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(parents) == local+" "+fetched {
			return head, nil
		}
	}
	return "", errors.New("Git HEAD changed after merge; review the local commit before syncing")
}
