package ops

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"dboss/internal/config"
	"dboss/internal/git"
	"dboss/internal/supervisor"
)

// sourceRepo commits files into a fresh repository and returns its path.
func sourceRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "shop")
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	for name, contents := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

// addRuntime is a host whose rescan loads every app folder that parses, like discovery does.
func addRuntime(t *testing.T, existing ...supervisor.Snapshot) *fakeRuntime {
	t.Helper()
	original := normalizeRepo
	normalizeRepo = func(input string) (string, string, error) {
		name, err := git.RepoName(input)
		return input, name, err
	}
	t.Cleanup(func() { normalizeRepo = original })

	cfg := config.Default()
	cfg.Apps = t.TempDir()
	return &fakeRuntime{host: &cfg, snapshots: existing, onRescan: func(f *fakeRuntime) {
		f.snapshots = append([]supervisor.Snapshot(nil), existing...)
		entries, _ := os.ReadDir(cfg.Apps)
		for _, entry := range entries {
			path, err := config.FindInDir(filepath.Join(cfg.Apps, entry.Name()))
			if err != nil {
				continue
			}
			app, err := config.LoadApp(path, cfg.Defaults)
			if err != nil {
				continue
			}
			f.snapshots = append(f.snapshots, supervisor.Snapshot{Name: entry.Name(), Dir: filepath.Join(cfg.Apps, entry.Name()), Hosts: app.Hosts, WebProcesses: supervisor.WebProcessSnapshots(app.WebProcesses), Deletable: app.Deletable})
		}
	}}
}

const subdomainApp = "domain: example.com\nprocfile:\n  web:\n    command: ./server\n    subdomain: \"@\"\n"

// webSnapshot is a running app with one web process serving hosts.
func webSnapshot(name string, subdomain bool, hosts ...string) supervisor.Snapshot {
	return supervisor.Snapshot{Name: name, Hosts: hosts, WebProcesses: []supervisor.WebProcessSnapshot{{Name: "web", Hosts: hosts, Subdomain: subdomain}}}
}

const webApp = "procfile:\n  web:\n    command: ./server\n    host: [shop.example.com]\n    canonical_host: shop.example.com\n"

func TestAddClonesLoadsAndStarts(t *testing.T) {
	source := sourceRepo(t, map[string]string{"dboss.yaml": webApp})
	runtime := addRuntime(t)
	result, err := New(runtime, nil, nil, nil, nil, nil).Do(Request{Method: ActionAdd, Repo: source})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot := result.(supervisor.Snapshot); snapshot.Name != "shop" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if got := strings.Join(runtime.actions, ","); got != "rescan,start shop" {
		t.Fatalf("actions = %s", got)
	}
	if _, err := os.Stat(filepath.Join(runtime.host.Apps, "shop", config.LocalFileName)); !os.IsNotExist(err) {
		t.Fatalf("no host given, but a local file exists: %v", err)
	}
}

func TestAddHostOverrideWritesLocalFile(t *testing.T) {
	source := sourceRepo(t, map[string]string{"config/dboss.yaml": webApp})
	runtime := addRuntime(t)
	if _, err := New(runtime, nil, nil, nil, nil, nil).Do(Request{Method: ActionAdd, Repo: source, App: "store", Host: "Store.Box.Test"}); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(runtime.host.Apps, "store", "config", config.LocalFileName)
	app, err := config.LoadApp(local, runtime.host.Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if len(app.Hosts) != 1 || app.Hosts[0] != "store.box.test" || app.WebProcesses[0].CanonicalHost != "" {
		t.Fatalf("hosts = %v canonical = %q", app.Hosts, app.WebProcesses[0].CanonicalHost)
	}
}

// A host the new app claims with `host` is no clash with one a running app only derives from its
// subdomain: the rescan moves it to the new app.
func TestAddHostTakesARunningSubdomainHost(t *testing.T) {
	source := sourceRepo(t, map[string]string{"dboss.yaml": webApp})
	runtime := addRuntime(t, webSnapshot("tenant", true, "*.shop.example.com", "shop.example.com"))
	if _, err := New(runtime, nil, nil, nil, nil, nil).Do(Request{Method: ActionAdd, Repo: source}); err != nil {
		t.Fatal(err)
	}
}

func TestAddHostOverrideReplacesSubdomain(t *testing.T) {
	source := sourceRepo(t, map[string]string{"dboss.yaml": "domain: shop.example.com\nprocfile:\n  web:\n    command: ./server\n    subdomain: www\n"})
	runtime := addRuntime(t)
	if _, err := New(runtime, nil, nil, nil, nil, nil).Do(Request{Method: ActionAdd, Repo: source, App: "store", Host: "store.box.test"}); err != nil {
		t.Fatal(err)
	}
	app, err := config.LoadApp(filepath.Join(runtime.host.Apps, "store", config.LocalFileName), runtime.host.Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if len(app.Hosts) != 1 || app.Hosts[0] != "store.box.test" || app.Domain != "" {
		t.Fatalf("hosts = %v domain = %q", app.Hosts, app.Domain)
	}
}

func TestAddRefusesAndCleansUp(t *testing.T) {
	twoWebs := "procfile:\n  web:\n    command: ./a\n    host: [a.test]\n  api:\n    command: ./b\n    host: [b.test]\n"
	cases := []struct {
		name    string
		files   map[string]string
		request Request
		running []supervisor.Snapshot
		want    string
	}{
		{"no config", map[string]string{"README": "x"}, Request{}, nil, "not a dboss app"},
		{"invalid config", map[string]string{"dboss.yaml": "procfile: {}\n"}, Request{}, nil, "procfile"},
		{"host clash", map[string]string{"dboss.yaml": webApp}, Request{}, []supervisor.Snapshot{webSnapshot("old", false, "SHOP.example.com")}, "already served by app old"},
		{"subdomain clash", map[string]string{"dboss.yaml": subdomainApp}, Request{}, []supervisor.Snapshot{webSnapshot("old", true, "example.com")}, "already served by app old"},
		{"override needs one web", map[string]string{"dboss.yaml": twoWebs}, Request{Host: "x.test"}, nil, "exactly one web process"},
		{"invalid name", map[string]string{"dboss.yaml": webApp}, Request{App: "Bad Name"}, nil, "invalid app name"},
		{"committed env file", map[string]string{"dboss.yaml": webApp, ".env.local": "A=1\n"}, Request{Env: map[string]string{"A": "2"}}, nil, "commits .env.local"},
		{"invalid env name", map[string]string{"dboss.yaml": webApp}, Request{Env: map[string]string{"BAD-NAME": "x"}}, nil, "invalid env name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runtime := addRuntime(t, tc.running...)
			request := tc.request
			request.Method, request.Repo = ActionAdd, sourceRepo(t, tc.files)
			_, err := New(runtime, nil, nil, nil, nil, nil).Do(request)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if entries, _ := os.ReadDir(runtime.host.Apps); len(entries) != 0 {
				t.Fatalf("apps folder kept %d entries", len(entries))
			}
			for _, action := range runtime.actions {
				if strings.HasPrefix(action, "start") || strings.HasPrefix(action, "stop") {
					t.Fatalf("unexpected action %s", action)
				}
			}
		})
	}
}

func TestAddRefusesAnExistingApp(t *testing.T) {
	source := sourceRepo(t, map[string]string{"dboss.yaml": webApp})
	runtime := addRuntime(t)
	existing := filepath.Join(runtime.host.Apps, "shop")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := New(runtime, nil, nil, nil, nil, nil).Do(Request{Method: ActionAdd, Repo: source})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(existing); err != nil {
		t.Fatalf("existing folder was removed: %v", err)
	}
}

// The env of an add lands in .env.local where git cannot see it: the box's own commit stages
// everything and a reset stashes untracked files, so a visible file would leak or vanish.
func TestAddWritesEnvHiddenFromGit(t *testing.T) {
	store := &auditStore{}
	runtime := addRuntime(t)
	source := sourceRepo(t, map[string]string{"dboss.yaml": webApp})
	request := Request{Method: ActionAdd, Repo: source, Env: map[string]string{"DATABASE_URL": "postgres://s3cret@db/shop", "API_KEY": "k"}}
	if _, err := New(runtime, store, nil, nil, nil, nil).Do(request); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(runtime.host.Apps, "shop")
	info, err := os.Stat(filepath.Join(dir, ".env.local"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("env file = %v, %v", info, err)
	}
	if out, err := exec.Command("git", "-C", dir, "status", "--porcelain").CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("git status = %q, %v", out, err)
	}
	if detail := store.rows[0].Detail; detail != source+" env=API_KEY,DATABASE_URL" {
		t.Fatalf("audit detail = %q", detail)
	}
}

func TestAddAuditsTheDerivedName(t *testing.T) {
	store := &auditStore{}
	runtime := addRuntime(t)
	source := sourceRepo(t, map[string]string{"dboss.yaml": webApp})
	if _, err := New(runtime, store, nil, nil, nil, nil).Do(Request{Method: ActionAdd, Repo: source, Branch: "no-such-branch", Actor: "bob"}); err == nil {
		t.Fatal("expected the missing branch to fail the clone")
	}
	entry := store.rows[0]
	if entry.App != "shop" || entry.Action != ActionAdd || entry.Result != "error" || entry.Detail != source+" branch=no-such-branch" {
		t.Fatalf("audit = %+v", entry)
	}
}
