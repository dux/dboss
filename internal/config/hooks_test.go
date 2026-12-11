package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseAppReadsHooks(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	app, err := ParseApp([]byte(`procfile:
  web: ./server
hooks:
  deploy:
    command: ./deploy.sh
    timeout: 10m
    restart: true
  notify:
    command: ./notify.sh
    disabled: true
`), path, Default().Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if len(app.Hooks) != 2 {
		t.Fatalf("hooks = %+v", app.Hooks)
	}
	deploy := app.Hooks["deploy"]
	if deploy.Command != "./deploy.sh" || deploy.Timeout.Value() != 10*time.Minute || !deploy.Restart {
		t.Fatalf("deploy = %+v", deploy)
	}
	if notify := app.Hooks["notify"]; !notify.Disabled {
		t.Fatalf("notify = %+v", notify)
	}
}

func TestHookPullShorthand(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	app, err := ParseApp([]byte("procfile:\n  web: ./server\nhooks:\n  deploy: true\n"), path, Default().Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if deploy := app.Hooks["deploy"]; deploy.Command != pullCommand || !deploy.Restart || !deploy.Pull {
		t.Fatalf("deploy = %+v", deploy)
	}
	if _, err := ParseApp([]byte("procfile:\n  web: ./server\nhooks:\n  deploy: false\n"), path, Default().Defaults); err == nil {
		t.Fatal("scalar false was accepted")
	}
}

func TestTokensAreHostKeys(t *testing.T) {
	cfg, err := Parse([]byte("apps: ./apps\ntokens:\n  github: gh\n  dboss: db\n"), "/srv/dboss-server.yaml")
	if err != nil || cfg.Tokens.Github != "gh" || cfg.Tokens.Dboss != "db" {
		t.Fatalf("tokens = %+v, %v", cfg.Tokens, err)
	}
	path := filepath.Join(t.TempDir(), FileName)
	if _, err := ParseApp([]byte("procfile:\n  web: ./server\ntokens:\n  github: x\n"), path, Default().Defaults); err == nil || !strings.Contains(err.Error(), "only valid in dboss-server.yaml") {
		t.Fatalf("tokens in an app file = %v", err)
	}
}

func TestHostFileHooksPointAtPRCopies(t *testing.T) {
	path := filepath.Join(t.TempDir(), ServerFileName)
	for name, body := range map[string]string{
		"old github_pr": "hooks:\n  github_pr:\n    repo: https://github.com/example/repo.git\n    template:\n      name: x\n",
		"any host hook": "hooks:\n  deploy:\n    command: ./run\n",
	} {
		_, err := Parse([]byte("apps: ./apps\n"+body), path)
		if err == nil || !strings.Contains(err.Error(), "hooks: {pr: true}") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestPRHook(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	app, err := ParseApp([]byte("procfile:\n  web: ./server\nhooks:\n  pr: true\n"), path, Default().Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if !app.PRHook || len(app.Hooks) != 0 {
		t.Fatalf("pr hook = %v, hooks = %+v", app.PRHook, app.Hooks)
	}
	if _, err := ParseApp([]byte("procfile:\n  web: ./server\nhooks:\n  pr:\n    command: ./run\n"), path, Default().Defaults); err == nil || !strings.Contains(err.Error(), "takes no options") {
		t.Fatalf("pr hook with a command: %v", err)
	}
}

func TestPRRefs(t *testing.T) {
	for ref, want := range map[string]PRRef{
		"12":        {Number: 12},
		" 999999 ":  {Number: 999999},
		"1234567":   {Commit: "1234567"},
		"1A2B3C4":   {Commit: "1a2b3c4"},
		"deadbeef1": {Commit: "deadbeef1"},
	} {
		if got, err := ParsePRRef(ref); err != nil || got != want {
			t.Errorf("ParsePRRef(%q) = %+v, %v; want %+v", ref, got, err, want)
		}
	}
	for _, ref := range []string{"", "0", "012", "123456z", "abc", strings.Repeat("a", 41), "feature/x"} {
		if _, err := ParsePRRef(ref); err == nil {
			t.Errorf("ParsePRRef(%q) was accepted", ref)
		}
	}
	commit := "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d"
	short, _ := ParsePRRef("1a2b3c4")
	long, _ := ParsePRRef(commit)
	if short.Label(commit) != "c1a2b3c4d" || long.Label(commit) != "c1a2b3c4d" || !long.FullCommit() || short.FullCommit() {
		t.Fatalf("labels = %q, %q", short.Label(commit), long.Label(commit))
	}
	if !short.Matches("c1a2b3c4d") || !long.Matches("c1a2b3c4d") || short.Matches("12") || (PRRef{Number: 12}).Matches("c1a2b3c4d") {
		t.Fatal("Matches mixed up a pull request and a commit")
	}
}

func TestPRAppNames(t *testing.T) {
	for _, tc := range []struct{ parent, label string }{{"shop", "12"}, {"my_shop", "7"}, {"a-b_c", "c1a2b3c4d"}} {
		parent, label, ok := ParsePRApp(PRApp(tc.parent, tc.label))
		if !ok || parent != tc.parent || label != tc.label {
			t.Errorf("round trip of %+v = %q, %q, %v", tc, parent, label, ok)
		}
	}
	for _, name := range []string{"shop", "dboss_pr_shop", "dboss_pr__12", "dboss_pr_shop_x1", "dboss_pr_shop_c123", "dboss_pr_shop_012"} {
		if _, _, ok := ParsePRApp(name); ok {
			t.Errorf("ParsePRApp(%q) accepted", name)
		}
	}
	if err := ValidAppName("dboss_pr_shop_12"); err == nil {
		t.Fatal("the PR copy prefix was accepted as an app name")
	}
}

func TestHookValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	base := "procfile:\n  web: ./server\nhooks:\n  deploy:\n"
	for name, body := range map[string]string{
		"empty command":  "    command: \"  \"\n",
		"negative time":  "    command: ./run\n    timeout: -1m\n",
		"unknown option": "    command: ./run\n    retries: 3\n",
	} {
		if _, err := ParseApp([]byte(base+body), path, Default().Defaults); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := ParseApp([]byte("procfile:\n  web: ./server\nhooks:\n  Bad Name:\n    command: ./run\n"), path, Default().Defaults); err == nil || !strings.Contains(err.Error(), "invalid hook name") {
		t.Fatalf("bad hook name err = %v", err)
	}
	if _, err := ParseApp([]byte(base+"    command: ./run\n"), path, Default().Defaults); err != nil {
		t.Fatalf("valid hook rejected: %v", err)
	}
}

func TestLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	base := "procfile:\n  web: ./server\n"
	app, err := ParseApp([]byte(base+"lifecycle:\n  create: bin/setup\n  start: {command: bin/migrate, timeout: 10m}\n  destroy: bin/cleanup\n"), path, Default().Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if got := app.Lifecycle["create"]; got.Command != "bin/setup" || got.Timeout != 0 {
		t.Errorf("create = %+v", got)
	}
	if got := app.Lifecycle["start"]; got.Command != "bin/migrate" || got.Timeout.Value() != 10*time.Minute {
		t.Errorf("start = %+v", got)
	}
	for name, body := range map[string]string{
		"unknown step":  "lifecycle:\n  deploy: ./x\n",
		"empty command": "lifecycle:\n  start: {timeout: 1m}\n",
		"unknown key":   "lifecycle:\n  start: {command: ./x, restart: true}\n",
		"negative":      "lifecycle:\n  start: {command: ./x, timeout: -1s}\n",
	} {
		if _, err := ParseApp([]byte(base+body), path, Default().Defaults); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestParseAppValidatesBranch(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	for _, branch := range []string{"main", "release/2.1", "feature_x-1"} {
		app, err := ParseApp([]byte("procfile:\n  web: ./server\nbranch: "+branch+"\n"), path, Default().Defaults)
		if err != nil || app.Branch != branch {
			t.Fatalf("branch %q = %q, %v", branch, app.Branch, err)
		}
	}
	for _, branch := range []string{"-main", "a..b", "a b", "a/", "a//b", "x.lock", "'quote'", "a/.b", "$(id)"} {
		if _, err := ParseApp([]byte("procfile:\n  web: ./server\nbranch: \""+branch+"\"\n"), path, Default().Defaults); err == nil || !strings.Contains(err.Error(), "invalid git branch name") {
			t.Fatalf("branch %q = %v", branch, err)
		}
	}
}
