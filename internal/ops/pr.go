package ops

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"dboss/internal/apps"
	"dboss/internal/config"
	"dboss/internal/fault"
	"dboss/internal/git"
	"dboss/internal/preview"
	"dboss/internal/supervisor"
)

// What pr-deploy and pr-close did, in PRCopy.Result.
const (
	PRCreated   = "created"
	PRRecreated = "recreated"
	PRUnchanged = "unchanged"
	PRClosed    = "closed"
	PRAbsent    = "absent"
)

// PRCopy is one PR copy of an app: what pr-list lists and what pr-deploy and pr-close answer.
type PRCopy struct {
	App    string `json:"app"`
	Parent string `json:"parent"`
	// Ref is the copy's label: the pull request number, or `c` plus 8 hex of the commit.
	Ref    string              `json:"ref"`
	Commit string              `json:"commit,omitempty"`
	Result string              `json:"result,omitempty"`
	State  supervisor.State    `json:"state,omitempty"`
	URLs   []supervisor.WebURL `json:"urls,omitempty"`
	// Link is the pull request or commit page on GitHub or GitLab, when the remote is one of them.
	Link string `json:"link,omitempty"`
}

// prDeploy creates the copy of parent that ref names, or, when it exists at another commit (or
// force is set), deletes it and creates it again. A copy already at that commit is only started.
// A failed create leaves nothing behind, so a retry starts clean.
func (s *Service) prDeploy(parent, ref string, force bool) (PRCopy, error) {
	cfg := s.runtime.HostConfig()
	parsed, remote, err := s.prSource(cfg, parent, ref)
	if err != nil {
		return PRCopy{}, err
	}
	ctx := context.Background()
	commit := parsed.Commit
	switch {
	case parsed.Number > 0:
		commit, err = git.PullHead(ctx, remote, parsed.Number, cfg.Tokens.Github)
	case !parsed.FullCommit():
		commit, err = git.ResolveCommit(ctx, remote, parsed.Commit, cfg.Tokens.Github)
	}
	if err != nil {
		return PRCopy{}, err
	}
	label := parsed.Label(commit)
	name := config.PRApp(parent, label)
	lock := s.appLock(name)
	lock.Lock()
	defer lock.Unlock()

	dir := filepath.Join(cfg.Apps, name)
	result := PRCreated
	if _, err := os.Lstat(dir); err == nil {
		head, headErr := git.Head(ctx, dir)
		if _, loadErr := s.runtime.Snapshot(name); headErr == nil && loadErr == nil && head == commit && !force {
			if err := s.runtime.Start(name); err != nil {
				return PRCopy{}, err
			}
			return s.describeCopy(name, PRUnchanged)
		}
		if err := s.removeCopy(cfg, name); err != nil {
			return PRCopy{}, err
		}
		result = PRRecreated
	}
	if err := git.FetchCommit(ctx, dir, remote, commit, "pr-"+label, cfg.Tokens.Github); err != nil {
		_ = os.RemoveAll(dir)
		return PRCopy{}, err
	}
	if loaded, err := s.loadCopy(cfg, name, dir, label); err != nil {
		_ = apps.Destroy(cfg.Apps, name)
		if loaded {
			_, _ = s.runtime.Rescan()
		}
		return PRCopy{}, err
	}
	return s.describeCopy(name, result)
}

// prClose deletes the copy of parent that ref names. No copy is no error: the webhook and CI may
// close twice.
func (s *Service) prClose(parent, ref string) (PRCopy, error) {
	cfg := s.runtime.HostConfig()
	if cfg.Dev() {
		return PRCopy{}, fault.Invalidf("a single-app session has no PR copies")
	}
	parsed, err := config.ParsePRRef(ref)
	if err != nil {
		return PRCopy{}, fault.Invalid(err)
	}
	var matches []string
	for _, name := range copyNames(cfg, parent) {
		if _, label, _ := config.ParsePRApp(name); parsed.Matches(label) {
			matches = append(matches, name)
		}
	}
	switch len(matches) {
	case 0:
		return PRCopy{Parent: parent, Ref: ref, Result: PRAbsent}, nil
	case 1:
	default:
		return PRCopy{}, fault.Invalidf("ref %s matches %s; give more characters", ref, strings.Join(matches, ", "))
	}
	name := matches[0]
	lock := s.appLock(name)
	lock.Lock()
	defer lock.Unlock()
	_, label, _ := config.ParsePRApp(name)
	if err := s.removeCopy(cfg, name); err != nil {
		return PRCopy{}, err
	}
	return PRCopy{App: name, Parent: parent, Ref: label, Result: PRClosed}, nil
}

// prList lists the copies of parent, or of every app when parent is empty.
func (s *Service) prList(parent string) ([]PRCopy, error) {
	copies := []PRCopy{}
	for _, snapshot := range s.Apps() {
		if owner, _, ok := config.ParsePRApp(snapshot.Name); ok && (parent == "" || owner == parent) {
			copies = append(copies, s.copyOf(snapshot, ""))
		}
	}
	return copies, nil
}

// prSource checks that parent can have copies and returns the ref and the remote they come from:
// the parent's own checkout's tracking remote, else origin.
func (s *Service) prSource(cfg config.Config, parent, ref string) (config.PRRef, string, error) {
	if cfg.Dev() {
		return config.PRRef{}, "", fault.Invalidf("a single-app session has no apps folder for PR copies")
	}
	parsed, err := config.ParsePRRef(ref)
	if err != nil {
		return config.PRRef{}, "", fault.Invalid(err)
	}
	snapshot, err := s.runtime.Snapshot(parent)
	if err != nil {
		return config.PRRef{}, "", err
	}
	if err := config.ValidAppName(parent); err != nil {
		return config.PRRef{}, "", fault.Invalidf("app %s cannot have PR copies: %v", parent, err)
	}
	remote := apps.RemoteURL(snapshot.Dir)
	if remote == "" {
		return config.PRRef{}, "", fault.Invalidf("app %s is not the root of a git checkout with a remote", parent)
	}
	return parsed, remote, nil
}

// loadCopy writes the copy's app file from the checkout's own and hands it to the same load, host
// check, rescan and start an added app goes through. loaded reports whether the rescan picked the
// copy up.
func (s *Service) loadCopy(cfg config.Config, name, dir, label string) (bool, error) {
	path, err := config.FindInDir(dir)
	if errors.Is(err, config.ErrNoConfig) {
		return false, fault.Invalidf("the commit has no %s, so it cannot run as a copy", config.FileName)
	}
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	rendered, err := preview.Render(data, label)
	if err != nil {
		return false, fault.Invalidf("%s: %v", path, err)
	}
	local := config.LocalFor(path)
	if err := os.WriteFile(local, rendered, 0o644); err != nil {
		return false, err
	}
	relative, err := filepath.Rel(dir, local)
	if err != nil {
		return false, err
	}
	if err := git.Exclude(dir, "/"+filepath.ToSlash(relative)); err != nil {
		return false, err
	}
	_, loaded, err := s.loadAdded(cfg, name, dir, "", nil)
	return loaded, err
}

// removeCopy stops a copy, runs its destroy step and removes its folder; a copy the rescan could
// not load is only removed from disk.
func (s *Service) removeCopy(cfg config.Config, name string) error {
	if _, err := s.runtime.Snapshot(name); err != nil {
		return apps.Destroy(cfg.Apps, name)
	}
	if err := s.runtime.Destroy(name); err != nil {
		return err
	}
	if s.pubsub != nil {
		s.pubsub.Reconcile(s.runtime.Snapshots())
	}
	return nil
}

// copyNames lists the copy folders of parent in the apps folder, loaded or not.
func copyNames(cfg config.Config, parent string) []string {
	entries, err := os.ReadDir(cfg.Apps)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if owner, _, ok := config.ParsePRApp(entry.Name()); ok && owner == parent && entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names
}

func (s *Service) describeCopy(name, result string) (PRCopy, error) {
	snapshot, err := s.app(name)
	if err != nil {
		return PRCopy{}, err
	}
	return s.copyOf(snapshot, result), nil
}

func (s *Service) copyOf(snapshot supervisor.Snapshot, result string) PRCopy {
	parent, label, _ := config.ParsePRApp(snapshot.Name)
	commit, _ := git.Head(context.Background(), snapshot.Dir)
	return PRCopy{
		App: snapshot.Name, Parent: parent, Ref: label, Commit: commit, Result: result,
		State: snapshot.State, URLs: snapshot.URLs, Link: prLink(apps.RemoteURL(snapshot.Dir), label, commit),
	}
}

// prLink is the page of a copy's pull request or commit on GitHub or GitLab; other hosts get none,
// since their paths differ.
func prLink(remote, label, commit string) string {
	web := apps.RepoWebURL(remote)
	parsed, err := url.Parse(web)
	if web == "" || err != nil {
		return ""
	}
	gitlab := strings.Contains(parsed.Hostname(), "gitlab")
	if !gitlab && parsed.Hostname() != "github.com" {
		return ""
	}
	switch {
	case !strings.HasPrefix(label, "c") && gitlab:
		return web + "/-/merge_requests/" + label
	case !strings.HasPrefix(label, "c"):
		return web + "/pull/" + label
	case commit == "":
		return ""
	case gitlab:
		return web + "/-/commit/" + commit
	default:
		return web + "/commit/" + commit
	}
}

// appLock returns the mutex that serializes the adds and PR deploys of one app name, so two
// pushes to one pull request never race the same folder while different apps proceed in parallel.
func (s *Service) appLock(name string) *sync.Mutex {
	s.appMu.Lock()
	defer s.appMu.Unlock()
	if s.appLocks == nil {
		s.appLocks = map[string]*sync.Mutex{}
	}
	lock := s.appLocks[name]
	if lock == nil {
		lock = &sync.Mutex{}
		s.appLocks[name] = lock
	}
	return lock
}
