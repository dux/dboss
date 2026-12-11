package git

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"dboss/internal/fault"
)

// prTimeout bounds one remote read or fetch of a PR copy.
const prTimeout = 10 * time.Minute

// PullHead reads the head commit of pull request number on remote without fetching anything:
// GitHub's refs/pull/<n>/head, else GitLab's refs/merge-requests/<n>/head. Both live in the base
// repository, so a pull request from a fork needs no fork URL.
func PullHead(ctx context.Context, remote string, number int, token string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, prTimeout)
	defer cancel()
	refs := []string{"refs/pull/" + strconv.Itoa(number) + "/head", "refs/merge-requests/" + strconv.Itoa(number) + "/head"}
	out, err := command(ctx, os.TempDir(), commandEnv(token), nil, "ls-remote", "--", remote, refs[0], refs[1])
	if err != nil {
		return "", err
	}
	found := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if commit, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			found[ref] = commit
		}
	}
	for _, ref := range refs {
		if commit := found[ref]; commit != "" {
			return commit, nil
		}
	}
	return "", fault.Invalidf("pull request #%d not found on %s", number, remote)
}

// ResolveCommit expands an abbreviated commit against every branch and pull request of remote.
// It fetches their history without file contents into a scratch repository, so it costs one
// metadata fetch; a full hash needs no call at all.
func ResolveCommit(ctx context.Context, remote, short, token string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, prTimeout)
	defer cancel()
	scratch, err := os.MkdirTemp("", "dboss-pr-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	env := commandEnv(token)
	if _, err := command(ctx, scratch, env, nil, "init", "--quiet", "--bare"); err != nil {
		return "", err
	}
	if _, err := command(ctx, scratch, env, nil, "fetch", "--quiet", "--no-tags", "--filter=blob:none", "--", remote,
		"+refs/heads/*:refs/heads/*", "+refs/pull/*/head:refs/pull/*", "+refs/merge-requests/*/head:refs/merge-requests/*"); err != nil {
		return "", err
	}
	commit, err := command(ctx, scratch, env, nil, "rev-parse", "--verify", "--end-of-options", short+"^{commit}")
	if err != nil {
		return "", fault.Invalidf("commit %s is unknown on %s or ambiguous; give more characters: %v", short, remote, err)
	}
	return strings.TrimSpace(commit), nil
}

// FetchCommit makes dir, which must not exist, a checkout of commit alone: a new repository whose
// origin is remote, holding that one commit (depth 1) on its own branch.
func FetchCommit(ctx context.Context, dir, remote, commit, branch, token string) error {
	ctx, cancel := context.WithTimeout(ctx, prTimeout)
	defer cancel()
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	env := commandEnv(token)
	steps := [][]string{
		{"init", "--quiet"},
		// config takes the URL as a value, so a remote can never be read as a flag.
		{"config", "remote.origin.url", remote},
		{"fetch", "--quiet", "--no-tags", "--depth", "1", "origin", commit},
		{"checkout", "--quiet", "-B", branch, commit},
	}
	for _, step := range steps {
		if _, err := command(ctx, dir, env, nil, step...); err != nil {
			return err
		}
	}
	return nil
}

// Head is the commit dir has checked out.
func Head(ctx context.Context, dir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, worktreeTimeout)
	defer cancel()
	out, err := command(ctx, dir, localEnv(), nil, "rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}
