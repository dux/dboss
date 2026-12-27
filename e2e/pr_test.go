//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// prOrigin is a bare repository with main and GitHub's ref of pull request 7, and a work tree that
// pushes to it.
type prOrigin struct {
	t    *testing.T
	bare string
	work string
}

func (o prOrigin) git(dir string, args ...string) string {
	o.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=e2e@dboss", "-c", "user.name=e2e"}, args...)...).CombinedOutput()
	if err != nil {
		o.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// push commits appFile to main and to the pull request, returning the new head.
func (o prOrigin) push(appFile string) string {
	o.t.Helper()
	if err := os.WriteFile(filepath.Join(o.work, "dboss.yaml"), []byte(appFile), 0o644); err != nil {
		o.t.Fatal(err)
	}
	o.git(o.work, "add", "-A")
	o.git(o.work, "commit", "-q", "-m", "change")
	o.git(o.work, "push", "-q", "-f", "origin", "HEAD:main", "HEAD:refs/pull/7/head")
	return o.git(o.work, "rev-parse", "HEAD")
}

// TestPRCopies walks a pull request through the CLI, the API and the webhook: create, an unchanged
// redeploy, a push that recreates the copy, a commit copy, close, and the parent's destroy taking
// its copies along.
func TestPRCopies(t *testing.T) {
	root := t.TempDir()
	origin := prOrigin{t: t, bare: filepath.Join(root, "origin.git"), work: filepath.Join(root, "work")}
	origin.git(root, "init", "-q", "--bare", "-b", "main", origin.bare)
	origin.git(root, "init", "-q", "-b", "main", origin.work)
	origin.git(origin.work, "remote", "add", "origin", origin.bare)
	// The destroy step leaves a mark outside the apps folder, so a recreate shows it ran.
	appFile := fmt.Sprintf(`procfile:
  web:
    command: bun run ../bun/server.js "$PORT"
    host: [prdemo.lvh.me]
    host_pr: [pr-$PR_REF.prdemo.lvh.me]
    health: /up
deletable: true
hooks:
  pr: true
lifecycle:
  destroy: touch %s/destroyed-$PR_REF
`, root)
	first := origin.push(appFile)
	parentDir := filepath.Join(host.root, "apps", "prdemo")
	origin.git(root, "clone", "-q", origin.bare, parentDir)
	api(t, "rescan", nil, nil)
	t.Cleanup(func() { _, _ = apiRaw(t, token, "destroy", map[string]any{"app": "prdemo"}) })
	copyDir := filepath.Join(host.root, "apps", "dboss_pr_prdemo_7")

	t.Run("cli creates, then leaves the same commit alone", func(t *testing.T) {
		if out := cli(t, "app", "pr", "deploy", "7", "--app", "prdemo"); !strings.Contains(out, "created dboss_pr_prdemo_7 at "+first[:12]) {
			t.Fatalf("deploy said %s", out)
		}
		expectBody(t, serving(t, "pr-7.prdemo.lvh.me", "/up"), `"status":"ok"`)
		if out := cli(t, "app", "pr", "deploy", "7", "--app", "prdemo"); !strings.Contains(out, "unchanged dboss_pr_prdemo_7") {
			t.Fatalf("redeploy said %s", out)
		}
	})

	t.Run("api recreates after a push", func(t *testing.T) {
		moved := origin.push(appFile + "# second push\n")
		var got struct {
			App, Result, Commit string
		}
		api(t, "pr-deploy", map[string]any{"app": "prdemo", "ref": "7"}, &got)
		if got.Result != "recreated" || got.Commit != moved {
			t.Fatalf("pr-deploy = %+v", got)
		}
		if _, err := os.Stat(filepath.Join(root, "destroyed-7")); err != nil {
			t.Fatalf("the old copy's destroy step did not run: %v", err)
		}
		expectStatus(t, serving(t, "pr-7.prdemo.lvh.me", "/up"), http.StatusOK)
		var copies []struct{ App, Parent, Ref, Commit string }
		api(t, "pr-list", map[string]any{"app": "prdemo"}, &copies)
		if len(copies) != 1 || copies[0].App != "dboss_pr_prdemo_7" || copies[0].Commit != moved {
			t.Fatalf("pr-list = %+v", copies)
		}
	})

	t.Run("webhook closes", func(t *testing.T) {
		r := call{method: http.MethodPost, addr: host.console, path: "/hooks/prdemo/pr?ref=7&action=closed", header: map[string]string{"Authorization": "Bearer " + token}}.do(t)
		expectStatus(t, r, http.StatusAccepted)
		eventually(t, 30*time.Second, func() error {
			if _, err := os.Stat(copyDir); !os.IsNotExist(err) {
				return fmt.Errorf("copy still on disk: %v", err)
			}
			return nil
		})
	})

	t.Run("a short commit, removed with its parent", func(t *testing.T) {
		head := origin.git(origin.work, "rev-parse", "HEAD")
		if out := cli(t, "app", "pr", "deploy", head[:7], "--app", "prdemo"); !strings.Contains(out, "created dboss_pr_prdemo_c"+head[:8]) {
			t.Fatalf("deploy said %s", out)
		}
		expectStatus(t, serving(t, "pr-c"+head[:8]+".prdemo.lvh.me", "/up"), http.StatusOK)
		api(t, "destroy", map[string]any{"app": "prdemo"}, nil)
		for _, dir := range []string{parentDir, filepath.Join(host.root, "apps", "dboss_pr_prdemo_c"+head[:8])} {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("%s survived the parent's destroy: %v", dir, err)
			}
		}
	})
}
