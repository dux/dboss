package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// PRHook is the app hook name of the built-in that turns pull requests into PR copies. It is the
// only hook that takes no command: `hooks: {pr: true}` turns its webhook on.
const PRHook = "pr"

// PRAppPrefix starts the name of every PR copy, dboss_pr_<parent>_<label>, so the copies sit in the
// apps root next to every other app and their name alone says whose copy they are.
const PRAppPrefix = "dboss_pr_"

var (
	prNumber    = regexp.MustCompile(`^[1-9][0-9]{0,5}$`)
	commitHex   = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	commitLabel = regexp.MustCompile(`^c[0-9a-f]{8}$`)
)

// PRRef is what a copy is made from: a pull request number, or a commit given in full or
// abbreviated. Exactly one of the two is set.
type PRRef struct {
	Number int
	Commit string
}

// ParsePRRef reads a ref the way every trigger takes it: up to 6 digits is a pull request number,
// 7 to 40 hex characters a commit. Length alone decides, so an abbreviated commit that happens
// to be all digits is still a commit.
func ParsePRRef(ref string) (PRRef, error) {
	ref = strings.ToLower(strings.TrimSpace(ref))
	switch {
	case prNumber.MatchString(ref):
		number, _ := strconv.Atoi(ref)
		return PRRef{Number: number}, nil
	case commitHex.MatchString(ref):
		return PRRef{Commit: ref}, nil
	}
	return PRRef{}, fmt.Errorf("invalid ref %q: use a pull request number (1-6 digits) or a commit hash (7-40 hex characters)", ref)
}

// FullCommit reports whether the ref names a commit in full, so it needs no lookup.
func (r PRRef) FullCommit() bool { return len(r.Commit) == 40 }

// Label is the name segment of the copy made from r: the pull request number, or `c` plus the
// first 8 characters of commit, the resolved full hash, so a short and a long form of one commit
// land on one copy.
func (r PRRef) Label(commit string) string {
	if r.Number > 0 {
		return strconv.Itoa(r.Number)
	}
	return "c" + commit[:8]
}

// Matches reports whether a copy's label is the one r names. A commit given shorter than the
// label matches every copy whose hash starts with it.
func (r PRRef) Matches(label string) bool {
	if r.Number > 0 {
		return label == strconv.Itoa(r.Number)
	}
	hash, ok := strings.CutPrefix(label, "c")
	if !ok {
		return false
	}
	if len(r.Commit) >= len(hash) {
		return strings.HasPrefix(r.Commit, hash)
	}
	return strings.HasPrefix(hash, r.Commit)
}

// PRApp is the name of the copy of parent made from label.
func PRApp(parent, label string) string { return PRAppPrefix + parent + "_" + label }

// ParsePRApp splits a copy's name into its parent and label. The label is the last `_` segment:
// all digits for a pull request, `c` plus 8 hex for a commit, so a parent with `_` in its name
// still parses. ok is false for every other name.
func ParsePRApp(name string) (parent, label string, ok bool) {
	rest, found := strings.CutPrefix(name, PRAppPrefix)
	if !found {
		return "", "", false
	}
	cut := strings.LastIndexByte(rest, '_')
	if cut <= 0 {
		return "", "", false
	}
	parent, label = rest[:cut], rest[cut+1:]
	if !prNumber.MatchString(label) && !commitLabel.MatchString(label) {
		return "", "", false
	}
	return parent, label, true
}

// extractPRHook takes the built-in pr entry out of the app's hooks: it is a flag on the app, never
// a command the hook runner starts.
func extractPRHook(app *App) error {
	hook, ok := app.Hooks[PRHook]
	if !ok {
		return nil
	}
	if !hook.Pull {
		return keyErr("hooks."+PRHook, "is the built-in PR hook and takes no options; write %s: true", PRHook)
	}
	delete(app.Hooks, PRHook)
	app.PRHook = true
	return nil
}
