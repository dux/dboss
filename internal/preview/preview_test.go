package preview

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"dboss/internal/config"
)

const parentFile = `domain: shop.example.com
branch: main
server: box
deletable: false
idle_stop_pr: 30m
db:
  pg: shop
  pg_pr: shop_pr_$PR_REF
procfile:
  web:
    command: ./start.sh --name ${PR_REF} --home $HOME
    subdomain: app
    subdomain_prod: api
    subdomain_pr: pr-$PR_REF
  worker: bin/jobs
hooks:
  pr: true
  migrate: {command: bin/migrate}
`

func TestRenderMakesTheCopysAppFile(t *testing.T) {
	out, err := Render([]byte(parentFile), "12")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "# Written by dboss pr-deploy") {
		t.Fatalf("missing header:\n%s", out)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(out, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"hooks", "server", "branch"} {
		if _, ok := raw[key]; ok {
			t.Fatalf("copy kept %s:\n%s", key, out)
		}
	}
	app, err := config.ParseApp(out, "/tmp/dboss.local.yaml", config.Default().Defaults)
	if err != nil {
		t.Fatalf("rendered app is invalid: %v\n%s", err, out)
	}
	if !app.Deletable || app.DB.PG != "shop_pr_12" || app.IdleStop.Value().String() != "30m0s" {
		t.Fatalf("app = deletable %v, db %q, idle_stop %v", app.Deletable, app.DB.PG, app.IdleStop)
	}
	// _pr beats _prod, which beats the base value.
	if hosts := []string(app.Hosts); len(hosts) != 1 || hosts[0] != "pr-12.shop.example.com" {
		t.Fatalf("hosts = %v", hosts)
	}
	// $PR_REF expands in commands too; any other variable stays for the shell.
	if command := app.Procfile["web"].Command; command != "./start.sh --name 12 --home $HOME" {
		t.Fatalf("web command = %q", command)
	}
	if app.PRHook || len(app.Hooks) != 0 {
		t.Fatalf("copy has hooks: pr %v, %v", app.PRHook, app.Hooks)
	}
}

func TestParentNeverSeesPRValues(t *testing.T) {
	app, err := config.ParseApp([]byte(parentFile), "/tmp/dboss.yaml", config.Default().Defaults)
	if err != nil {
		t.Fatal(err)
	}
	if app.DB.PG != "shop" || app.IdleStop.Value() != 0 || !app.PRHook {
		t.Fatalf("parent = db %q, idle_stop %v, pr hook %v", app.DB.PG, app.IdleStop, app.PRHook)
	}
	if hosts := []string(app.Hosts); len(hosts) != 1 || hosts[0] != "api.shop.example.com" {
		t.Fatalf("hosts = %v", hosts)
	}
	if _, ok := app.Hooks["pr"]; ok || app.Hooks["migrate"].Command != "bin/migrate" {
		t.Fatalf("hooks = %+v", app.Hooks)
	}
}

func TestExpandOnlyTouchesPRRef(t *testing.T) {
	cases := map[string]string{
		"pr-$PR_REF":          "pr-c1a2b3c4d",
		"${PR_REF}x":          "c1a2b3c4dx",
		"$PR_REFS and $PR_RE": "$PR_REFS and $PR_RE",
		"cost $5 $":           "cost $5 $",
		"${OTHER} $PR_REF":    "${OTHER} c1a2b3c4d",
	}
	for in, want := range cases {
		if got := expand(in, "c1a2b3c4d"); got != want {
			t.Errorf("expand(%q) = %q, want %q", in, got, want)
		}
	}
}
