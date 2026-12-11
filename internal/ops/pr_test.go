package ops

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"dboss/internal/apps"
	"dboss/internal/config"
	"dboss/internal/supervisor"
)

const prApp = "procfile:\n  web:\n    command: ./server $PR_REF\n    host: [shop.example.com]\n    host_pr: [pr-$PR_REF.example.com]\nhooks:\n  pr: true\n"

// prRemote is a bare repository with main and the GitHub ref of pull request 7, plus a work tree
// that pushes to it; the parent app is a clone of the bare one, so its origin is the remote.
type prRemote struct {
	t      *testing.T
	work   string
	parent string
}

func newPRRemote(t *testing.T, appFile string) *prRemote {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	r := &prRemote{t: t, work: filepath.Join(root, "work"), parent: filepath.Join(root, "shop")}
	bare := filepath.Join(root, "origin.git")
	r.git(root, "init", "-q", "--bare", bare)
	r.git(root, "init", "-q", "-b", "main", r.work)
	r.git(r.work, "remote", "add", "origin", bare)
	r.commit(appFile)
	r.git(r.work, "push", "-q", "origin", "main")
	r.pushPR()
	r.git(root, "clone", "-q", bare, r.parent)
	return r
}

func (r *prRemote) git(dir string, args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes the app file and commits it, returning the new head.
func (r *prRemote) commit(appFile string) string {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.work, config.FileName), []byte(appFile), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git(r.work, "add", "-A")
	r.git(r.work, "commit", "-q", "--allow-empty", "-m", "change")
	return r.git(r.work, "rev-parse", "HEAD")
}

func (r *prRemote) pushPR() { r.git(r.work, "push", "-q", "-f", "origin", "HEAD:refs/pull/7/head") }

// prRuntime is a host whose rescan loads every folder and whose destroy removes it, like the
// supervisor does.
func prRuntime(t *testing.T, remote *prRemote) *fakeRuntime {
	t.Helper()
	parent := webSnapshot("shop", false, "shop.example.com")
	parent.Dir, parent.Deletable, parent.PRHook = remote.parent, true, true
	runtime := addRuntime(t, parent)
	runtime.onDestroy = func(f *fakeRuntime, name string) {
		if !strings.HasPrefix(name, config.PRAppPrefix) {
			return
		}
		if err := apps.Destroy(f.host.Apps, name); err != nil {
			t.Fatal(err)
		}
		f.onRescan(f)
	}
	return runtime
}

func deploy(t *testing.T, service *Service, ref string, force bool) PRCopy {
	t.Helper()
	result, err := service.Do(Request{Method: ActionPRDeploy, App: "shop", Ref: ref, Force: force})
	if err != nil {
		t.Fatal(err)
	}
	return result.(PRCopy)
}

func TestPRDeployCreatesSkipsAndRecreates(t *testing.T) {
	remote := newPRRemote(t, prApp)
	runtime := prRuntime(t, remote)
	service := New(runtime, nil, nil, nil, nil, nil)

	first := deploy(t, service, "7", false)
	head := remote.git(remote.work, "rev-parse", "HEAD")
	if first.Result != PRCreated || first.App != "dboss_pr_shop_7" || first.Parent != "shop" || first.Ref != "7" || first.Commit != head {
		t.Fatalf("first = %+v", first)
	}
	dir := filepath.Join(runtime.host.Apps, first.App)
	app, err := config.LoadApp(filepath.Join(dir, config.LocalFileName), config.Default().Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if hosts := []string(app.Hosts); len(hosts) != 1 || hosts[0] != "pr-7.example.com" || app.Procfile["web"].Command != "./server 7" || !app.Deletable {
		t.Fatalf("copy config = hosts %v, command %q, deletable %v", hosts, app.Procfile["web"].Command, app.Deletable)
	}
	// The rendered file is the box's own, so git never lists it.
	if status := remote.git(dir, "status", "--porcelain"); status != "" {
		t.Fatalf("copy checkout is dirty: %q", status)
	}
	if got := strings.Join(runtime.actions, ","); got != "rescan,start dboss_pr_shop_7" {
		t.Fatalf("actions = %s", got)
	}

	runtime.actions = nil
	if again := deploy(t, service, "7", false); again.Result != PRUnchanged || again.Commit != head {
		t.Fatalf("again = %+v", again)
	}
	if got := strings.Join(runtime.actions, ","); got != "start dboss_pr_shop_7" {
		t.Fatalf("an unchanged deploy did %s", got)
	}

	runtime.actions = nil
	moved := remote.commit(prApp + "# second push\n")
	remote.pushPR()
	if next := deploy(t, service, "7", false); next.Result != PRRecreated || next.Commit != moved {
		t.Fatalf("after a push = %+v", next)
	}
	if got := strings.Join(runtime.actions, ","); !strings.HasPrefix(got, "destroy dboss_pr_shop_7,") || !strings.HasSuffix(got, "start dboss_pr_shop_7") {
		t.Fatalf("a moved pull request did %s", got)
	}
	if forced := deploy(t, service, "7", true); forced.Result != PRRecreated || forced.Commit != moved {
		t.Fatalf("forced = %+v", forced)
	}
}

func TestPRDeployOfACommitShortAndLong(t *testing.T) {
	remote := newPRRemote(t, prApp)
	head := remote.git(remote.work, "rev-parse", "HEAD")
	runtime := prRuntime(t, remote)
	service := New(runtime, nil, nil, nil, nil, nil)

	short := deploy(t, service, head[:7], false)
	if short.Result != PRCreated || short.App != "dboss_pr_shop_c"+head[:8] || short.Commit != head {
		t.Fatalf("short = %+v", short)
	}
	if long := deploy(t, service, strings.ToUpper(head), false); long.Result != PRUnchanged || long.App != short.App {
		t.Fatalf("long = %+v", long)
	}
	if _, err := service.Do(Request{Method: ActionPRDeploy, App: "shop", Ref: "fffffff"}); err == nil || !strings.Contains(err.Error(), "give more characters") {
		t.Fatalf("unknown commit: %v", err)
	}
	listed, err := service.Do(Request{Method: ActionPRList, App: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	if copies := listed.([]PRCopy); len(copies) != 1 || copies[0].App != short.App || copies[0].Commit != head || copies[0].Ref != "c"+head[:8] {
		t.Fatalf("list = %+v", copies)
	}
}

func TestPRCloseAndParentDestroy(t *testing.T) {
	remote := newPRRemote(t, prApp)
	runtime := prRuntime(t, remote)
	service := New(runtime, nil, nil, nil, nil, nil)
	deploy(t, service, "7", false)
	commit := deploy(t, service, remote.git(remote.work, "rev-parse", "HEAD"), false)

	closed, err := service.Do(Request{Method: ActionPRClose, App: "shop", Ref: "7"})
	if err != nil {
		t.Fatal(err)
	}
	if pr := closed.(PRCopy); pr.Result != PRClosed || pr.App != "dboss_pr_shop_7" {
		t.Fatalf("closed = %+v", pr)
	}
	if _, err := os.Stat(filepath.Join(runtime.host.Apps, "dboss_pr_shop_7")); !os.IsNotExist(err) {
		t.Fatalf("closed copy still on disk: %v", err)
	}
	again, err := service.Do(Request{Method: ActionPRClose, App: "shop", Ref: "7"})
	if err != nil || again.(PRCopy).Result != PRAbsent {
		t.Fatalf("second close = %+v, %v", again, err)
	}

	runtime.actions = nil
	if _, err := service.Do(Request{Method: ActionDestroy, App: "shop"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(runtime.actions, ","); !strings.HasPrefix(got, "destroy "+commit.App+",") || !strings.HasSuffix(got, "destroy shop") {
		t.Fatalf("parent destroy did %s", got)
	}
}

func TestPRDeployRefusesAndCleansUp(t *testing.T) {
	// No host_pr: the copy would serve the parent's own host.
	remote := newPRRemote(t, "procfile:\n  web:\n    command: ./server\n    host: [shop.example.com]\n")
	runtime := prRuntime(t, remote)
	service := New(runtime, nil, nil, nil, nil, nil)
	if _, err := service.Do(Request{Method: ActionPRDeploy, App: "shop", Ref: "7"}); err == nil || !strings.Contains(err.Error(), "already served by app shop") {
		t.Fatalf("host clash: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime.host.Apps, "dboss_pr_shop_7")); !os.IsNotExist(err) {
		t.Fatalf("a failed deploy left the folder: %v", err)
	}
	for ref, message := range map[string]string{"8": "pull request #8 not found", "feature/x": "invalid ref"} {
		if _, err := service.Do(Request{Method: ActionPRDeploy, App: "shop", Ref: ref}); err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("ref %s: %v", ref, err)
		}
	}
	runtime.snapshots = append(runtime.snapshots, supervisor.Snapshot{Name: "local", Dir: t.TempDir()})
	if _, err := service.Do(Request{Method: ActionPRDeploy, App: "local", Ref: "7"}); err == nil || !strings.Contains(err.Error(), "git checkout with a remote") {
		t.Fatalf("parent without a remote: %v", err)
	}
}
