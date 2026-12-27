package cli

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dboss/internal/config"
	"dboss/internal/events"
	"dboss/internal/ops"
	"dboss/internal/res"
	"dboss/internal/supervisor"
	"dboss/internal/version"

	"golang.org/x/crypto/bcrypt"
)

func TestLogOverlapTracksRollingTail(t *testing.T) {
	previous := []string{"a", "b", "c"}
	current := []string{"b", "c", "d"}
	if got := logOverlap(previous, current); got != 2 {
		t.Fatalf("got overlap %d", got)
	}
	if got := logOverlap(previous, []string{"x"}); got != 0 {
		t.Fatalf("got unrelated overlap %d", got)
	}
}

func TestCommonArgsExtractsSharedFlags(t *testing.T) {
	opts, err := commonArgs([]string{"demo", "--json", "-c", "x.yaml", "--socket", "s.sock", "-n", "5"})
	if err != nil {
		t.Fatal(err)
	}
	if !opts.json || opts.config != "x.yaml" || opts.socket != "s.sock" || strings.Join(opts.rest, " ") != "demo -n 5" {
		t.Fatalf("unexpected options: %+v", opts)
	}
	if _, err := commonArgs([]string{"--config"}); err == nil {
		t.Fatal("expected missing path error")
	}
}

func TestParseExecArgsStopsAtTheCommand(t *testing.T) {
	options, err := parseExecArgs([]string{"--timeout", "5m", "-c", "host.yaml", "demo", "/bin/sh", "-c", "exit 3", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if options.timeout != 5*time.Minute || options.configPath != "host.yaml" || options.json {
		t.Fatalf("unexpected options: %+v", options)
	}
	if strings.Join(options.rest, "|") != "demo|/bin/sh|-c|exit 3|--json" {
		t.Fatalf("rest = %v", options.rest)
	}
	if _, err := parseExecArgs([]string{"--config"}); err == nil {
		t.Fatal("expected missing value error")
	}
	if _, err := parseExecArgs([]string{"--timeout", "soon", "cmd"}); err == nil {
		t.Fatal("expected bad duration error")
	}
}

func TestFindConfigOrder(t *testing.T) {
	dir := chdir(t, t.TempDir())
	t.Setenv("DBOSS_CONFIG", "")
	if _, err := findConfig(""); err == nil {
		t.Fatal("expected no config error")
	}
	writeFile(t, filepath.Join(dir, config.FileName), "procfile:\n  web: ./server\n")
	if path, err := findConfig(""); err != nil || path != filepath.Join(dir, config.FileName) {
		t.Fatalf("app file: got %q, %v", path, err)
	}
	writeFile(t, filepath.Join(dir, config.ServerFileName), "apps: ./apps\n")
	if _, err := findConfig(""); err == nil || !strings.Contains(err.Error(), "keep one") {
		t.Fatalf("a folder with both files must be refused, got %v", err)
	}
	if err := os.Remove(filepath.Join(dir, config.FileName)); err != nil {
		t.Fatal(err)
	}
	if path, err := findConfig(""); err != nil || path != filepath.Join(dir, config.ServerFileName) {
		t.Fatalf("server file: got %q, %v", path, err)
	}
	writeFile(t, filepath.Join(dir, config.ServerLocalFileName), "apps: ./apps\n")
	if path, err := findConfig(""); err != nil || path != filepath.Join(dir, config.ServerLocalFileName) {
		t.Fatalf("local file should win: got %q, %v", path, err)
	}
	t.Setenv("DBOSS_CONFIG", "/env/dboss.yaml")
	if path, _ := findConfig(""); path != "/env/dboss.yaml" {
		t.Fatalf("env should win over folder lookup: got %q", path)
	}
	if path, _ := findConfig("/flag/dboss.yaml"); path != "/flag/dboss.yaml" {
		t.Fatalf("flag should win over env: got %q", path)
	}
}

func TestAppArgumentDefaultsToFolderApp(t *testing.T) {
	dir := chdir(t, t.TempDir())
	t.Setenv("DBOSS_CONFIG", "")
	if name, err := (&workdir{}).app([]string{"explicit"}); err != nil || name != "explicit" {
		t.Fatalf("got %q, %v", name, err)
	}
	writeFile(t, filepath.Join(dir, config.FileName), "procfile:\n  web: ./server\n")
	name, err := (&workdir{}).app(nil)
	if err != nil || name != filepath.Base(dir) {
		t.Fatalf("got %q, %v", name, err)
	}
	if err := os.Remove(filepath.Join(dir, config.FileName)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, config.ServerFileName), "apps: ./apps\n")
	if _, err := (&workdir{}).app(nil); err == nil {
		t.Fatal("host config must not supply an implicit app")
	}
}

func TestFindSocketFallsBackToWellKnownPath(t *testing.T) {
	dir := chdir(t, t.TempDir())
	t.Setenv("DBOSS_CONFIG", "")
	t.Setenv("DBOSS_SOCKET", "")
	if socket, _ := (&workdir{}).socket(""); socket != defaultSocket {
		t.Fatalf("got %q", socket)
	}
	writeFile(t, filepath.Join(dir, config.FileName), "procfile:\n  web: ./server\n")
	if socket, _ := (&workdir{}).socket(""); socket != defaultSocket {
		t.Fatalf("missing socket file should fall back, got %q", socket)
	}
	socketPath := filepath.Join(dir, ".dboss", "dboss.sock")
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, socketPath, "")
	if socket, _ := (&workdir{}).socket(""); socket != socketPath {
		t.Fatalf("existing config socket should win, got %q", socket)
	}
	t.Setenv("DBOSS_SOCKET", "/env.sock")
	if socket, _ := (&workdir{}).socket(""); socket != "/env.sock" {
		t.Fatalf("env should win, got %q", socket)
	}
	if socket, _ := (&workdir{}).socket("/flag.sock"); socket != "/flag.sock" {
		t.Fatalf("flag should win, got %q", socket)
	}
}

func TestRenderUnitUsesResolvedPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.ServerFileName)
	writeFile(t, path, "apps: ./apps\n")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	unit := renderUnit(cfg, "deploy", "", "/usr/local/bin/dboss", "/home/deploy")
	for _, want := range []string{
		"User=deploy\n",
		"WorkingDirectory=" + dir + "\n",
		"ExecStart=\"/usr/local/bin/dboss\" start -c \"" + path + "\"\n",
		"WantedBy=multi-user.target\n",
		"Environment=PATH=/home/deploy/.local/bin:/home/deploy/bin:" + systemPATH + "\n",
		"ExecStartPre=+/bin/sh -c 'mkdir -p " + res.DefaultCgroupRoot + " && chown -R deploy " + res.DefaultCgroupRoot + " || true'\n",
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("unit missing %q:\n%s", want, unit)
		}
	}
	if strings.Contains(unit, "Group=") {
		t.Fatalf("Group should be omitted by default:\n%s", unit)
	}
	if grouped := renderUnit(cfg, "deploy", "staff", "/usr/local/bin/dboss", "/home/deploy"); !strings.Contains(grouped, "Group=staff\n") {
		t.Fatalf("explicit group missing:\n%s", grouped)
	}
	// An unknown user has no home, so the unit falls back to the plain system PATH instead of
	// naming a directory that does not exist.
	if homeless := renderUnit(cfg, "deploy", "", "/usr/local/bin/dboss", ""); !strings.Contains(homeless, "Environment=PATH="+systemPATH+"\n") {
		t.Fatalf("PATH without a home should be the system default:\n%s", homeless)
	}
}

// The install path always runs under sudo, so the current user is root there. Defaulting to it
// would put User=root in the unit and undo the point of the service user.
func TestDefaultServiceUserPrefersTheInvoker(t *testing.T) {
	t.Setenv("SUDO_USER", "deploy")
	name, err := defaultServiceUser()
	if err != nil {
		t.Fatal(err)
	}
	want := "deploy"
	if os.Geteuid() != 0 {
		current, err := user.Current()
		if err != nil {
			t.Fatal(err)
		}
		want = current.Username
	}
	if name != want {
		t.Fatalf("user = %q, want %q", name, want)
	}
}

// chdir enters dir for the test and returns it with symlinks resolved, which is what os.Getwd
// reports (macOS puts temp dirs under /var -> /private/var).
func chdir(t *testing.T, dir string) string {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func writeFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPasswordPrintsBcryptHash(t *testing.T) {
	var out, errOut strings.Builder
	cli := CLI{In: strings.NewReader("secret\n"), Out: &out, Err: &errOut}
	if code := cli.Run([]string{"password"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if err := bcrypt.CompareHashAndPassword([]byte(strings.TrimSpace(out.String())), []byte("secret")); err != nil {
		t.Fatalf("output is not a hash of the password: %q", out.String())
	}
	if code := (CLI{In: strings.NewReader("\n"), Out: &out, Err: &errOut}).Run([]string{"password"}); code == 0 {
		t.Fatal("empty password must fail")
	}
}

func TestConfigReferenceIsEmbedded(t *testing.T) {
	var out strings.Builder
	if code := (CLI{Out: &out, Err: io.Discard}).Run([]string{"config", "--reference"}); code != 0 || !strings.Contains(out.String(), "PART 1: <host>/dboss-server.yaml") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

func TestInitGeneratesTemplates(t *testing.T) {
	var out, errOut strings.Builder
	if code := (CLI{In: strings.NewReader(""), Out: &out, Err: &errOut}).Run([]string{"init", "app"}); code != 0 || !strings.Contains(out.String(), "# procfile:") {
		t.Fatalf("init app: exit %d %s", code, errOut.String())
	}
	out.Reset()
	if code := (CLI{In: strings.NewReader("2\n"), Out: &out, Err: &errOut}).Run([]string{"init"}); code != 0 || !strings.Contains(out.String(), "an app's dboss.yaml") {
		t.Fatalf("init prompt: exit %d %s", code, errOut.String())
	}
	out.Reset()
	if code := (CLI{In: strings.NewReader(""), Out: &out, Err: &errOut}).Run([]string{"init"}); code != 0 || !strings.Contains(out.String(), "service configuration (dboss-server.yaml)") {
		t.Fatalf("init default: exit %d %s", code, errOut.String())
	}
	if code := (CLI{In: strings.NewReader(""), Out: &out, Err: &errOut}).Run([]string{"init", "nope"}); code == 0 {
		t.Fatal("init with an unknown type must fail")
	}
}

func TestHelpOutput(t *testing.T) {
	var out, errOut strings.Builder
	if code := (CLI{Out: &out, Err: &errOut}).Run(nil); code != 0 || !strings.Contains(out.String(), "maintenance") || !strings.Contains(out.String(), "Host session") {
		t.Fatalf("bare dboss: exit %d %s", code, out.String())
	}
	if !strings.Contains(out.String(), "Apps (dboss app <command>)") {
		t.Fatalf("bare dboss does not group the app commands: %s", out.String())
	}
	if code := (CLI{Out: &out, Err: &errOut}).Run([]string{"nope"}); code != 2 || !strings.Contains(errOut.String(), `unknown command "nope"`) {
		t.Fatalf("unknown command: exit %d %s", code, errOut.String())
	}
	for _, name := range []string{"start", "systemd", "config", "check", "kill", "ports", "rescan", "audit", "deploy", "cf", "password", "version", "update"} {
		if findCommand(commands, name) == nil {
			t.Errorf("%s has no help entry", name)
		}
	}
	for _, name := range []string{"start", "stop", "restart", "destroy", "status", "logs", "ls", "maintenance", "exec"} {
		if findCommand(appCommands, name) == nil {
			t.Errorf("app %s has no help entry", name)
		}
	}
}

func TestAppHelpForms(t *testing.T) {
	for want, forms := range map[string][][]string{
		"dboss app <command> [options]":  {{"app"}, {"a"}, {"app", "help"}, {"app", "--help"}, {"help", "app"}, {"help", "a"}},
		"dboss app logs [app]":           {{"help", "app", "logs"}, {"app", "help", "logs"}, {"app", "logs", "--help"}, {"a", "logs", "-h"}},
		"dboss app start [app]":          {{"app", "start", "--help"}},
		"dboss start [-c path]":          {{"start", "--help"}, {"help", "start"}},
		"dboss app exec [options] [app]": {{"app", "exec", "--help"}, {"app", "exec", "--json", "--help"}},
	} {
		for _, args := range forms {
			var out, errOut strings.Builder
			if code := (CLI{Out: &out, Err: &errOut}).Run(args); code != 0 || !strings.Contains(out.String(), want) {
				t.Errorf("%v: exit %d, want %q in:\n%s%s", args, code, want, out.String(), errOut.String())
			}
		}
	}
}

// A name typed at the wrong level fails with one line that gives the full command.
func TestMisplacedCommandNamesTheOther(t *testing.T) {
	cases := map[string][]string{
		`dboss: "run" is an app command: dboss app start`:     {"run", "shop"},
		`dboss: "logs" is an app command: dboss app logs`:     {"help", "logs"},
		`dboss: "doctor" is not an app command: dboss doctor`: {"app", "doctor"},
		`dboss: "pg" is not an app command: dboss pg`:         {"app", "help", "pg"},
	}
	for _, cmd := range appCommands {
		// start is valid at both levels.
		if cmd.name != "start" {
			cases[fmt.Sprintf("dboss: %q is an app command: dboss app %s", cmd.name, cmd.name)] = []string{cmd.name}
		}
	}
	for want, args := range cases {
		var out, errOut strings.Builder
		if code := (CLI{Out: &out, Err: &errOut}).Run(args); code != 2 || errOut.String() != want+"\n" || out.Len() != 0 {
			t.Errorf("%v: exit %d, stderr %q, stdout %q", args, code, errOut.String(), out.String())
		}
	}
	var errOut strings.Builder
	if code := (CLI{Out: io.Discard, Err: &errOut}).Run([]string{"app", "nope"}); code != 2 || !strings.Contains(errOut.String(), `unknown app command "nope"`) {
		t.Errorf("app nope: exit %d %s", code, errOut.String())
	}
}

func TestStartWithAnAppNamesAppStart(t *testing.T) {
	var errOut strings.Builder
	if code := (CLI{Out: io.Discard, Err: &errOut}).Run([]string{"start", "shop"}); code != 1 || !strings.Contains(errOut.String(), "dboss app start shop") {
		t.Fatalf("start shop: exit %d %s", code, errOut.String())
	}
}

// --help after the command exec runs belongs to that command, so it must reach the socket.
func TestExecPassesHelpToTheCommand(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.FileName)
	writeFile(t, path, "procfile:\n  job: sleep 1\n")
	socket := filepath.Join(dir, "none.sock")
	var out, errOut strings.Builder
	if code := (CLI{Out: &out, Err: &errOut}).Run([]string{"app", "exec", "-c", path, "--socket", socket, "ls", "--help"}); code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), socket) {
		t.Fatalf("exec ls --help: exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestVersionCommand(t *testing.T) {
	var out, errOut strings.Builder
	if code := (CLI{Out: &out, Err: &errOut}).Run([]string{"version"}); code != 0 || strings.TrimSpace(out.String()) != version.String() {
		t.Fatalf("version: exit %d %q", code, out.String())
	}
}

func TestStartAlias(t *testing.T) {
	if cmd := findCommand(commands, "s"); cmd == nil || cmd.name != "start" {
		t.Fatalf("s does not resolve to start: %+v", cmd)
	}
	var out, errOut strings.Builder
	if code := (CLI{Out: &out, Err: &errOut}).Run([]string{"s", "--help"}); code != 0 || !strings.Contains(out.String(), "dboss start [-c path] [--login] [-w] [--https]") || !strings.Contains(out.String(), "Alias: s") {
		t.Fatalf("s --help: exit %d %s", code, out.String())
	}
}

func TestConfigPrintsGivenFileOrDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, config.ServerFileName)
	writeFile(t, path, "# host\napps: ./apps\ndefaults:\n  idle_stop: 2h # never mind\n")
	var out strings.Builder
	if code := (CLI{Out: &out, Err: io.Discard}).Run([]string{"config", "-c", path}); code != 0 || out.String() != "# host\napps: ./apps\ndefaults:\n  idle_stop: 2h # never mind\n" {
		t.Fatalf("given: exit %d %q", code, out.String())
	}
	out.Reset()
	if code := (CLI{Out: &out, Err: io.Discard}).Run([]string{"config", "-c", path, "--defaults"}); code != 0 || !strings.Contains(out.String(), "\n  idle_stop: 2h0m0s\n") || !strings.Contains(out.String(), "\nports:\n  - 3100\n") {
		t.Fatalf("defaults: exit %d %s", code, out.String())
	}
	var errOut strings.Builder
	writeFile(t, path, "apps: ./apps\ndefaults:\n  idle_stpo: 2h\n")
	if code := (CLI{Out: io.Discard, Err: &errOut}).Run([]string{"config", "-c", path}); code != 1 || !strings.Contains(errOut.String(), "dboss-server.yaml:3: defaults.idle_stpo: unknown key\n  did you mean \"idle_stop\"?") {
		t.Fatalf("typo: exit %d %s", code, errOut.String())
	}
}

func TestParseRemoteReadsFlagsAfterOperands(t *testing.T) {
	c := CLI{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
	opts, err := commonArgs([]string{"publish", "demo", "chat", "--event", "note", "--data", `{"a":1}`, "--process", "api"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := c.parseRemote("pubsub", opts, &workdir{})
	if err != nil {
		t.Fatal(err)
	}
	if request.Method != ops.ActionPubsubPublish || request.App != "demo" || request.Channel != "chat" || request.Event != "note" || request.Process != "api" || string(request.Data) != `{"a":1}` {
		t.Fatalf("request = %+v", request)
	}
	opts, _ = commonArgs([]string{"run", "demo", "deploy"})
	if request, err = c.parseRemote("hooks", opts, &workdir{}); err != nil || request.Method != ops.ActionHookRun || request.App != "demo" || request.Hook != "deploy" {
		t.Fatalf("hooks run = %+v, %v", request, err)
	}
	opts, _ = commonArgs([]string{"demo"})
	if request, err = c.parseRemote("start", opts, &workdir{}); err != nil || request.Method != ops.ActionStart || request.App != "demo" {
		t.Fatalf("start = %+v, %v", request, err)
	}
	opts, _ = commonArgs([]string{"demo", "-n", "5", "-f"})
	if request, err = c.parseRemote("logs", opts, &workdir{}); err != nil || request.App != "demo" || request.Lines != 5 || !opts.follow {
		t.Fatalf("logs = %+v follow=%v, %v", request, opts.follow, err)
	}
	opts, _ = commonArgs([]string{"acme/shop", "--name", "store", "--branch", "prod", "--host", "store.test"})
	if request, err = c.parseRemote("add", opts, &workdir{}); err != nil || request.Method != ops.ActionAdd || request.Repo != "acme/shop" || request.App != "store" || request.Branch != "prod" || request.Host != "store.test" {
		t.Fatalf("add = %+v, %v", request, err)
	}
	opts, _ = commonArgs([]string{"--name", "store"})
	if _, err = c.parseRemote("add", opts, &workdir{}); err == nil {
		t.Fatal("add without a URL must fail")
	}
}

// A hook without a ping URL says which keys give it one.
func TestPrintHumanHooksNamesTheMissingToken(t *testing.T) {
	var out bytes.Buffer
	c := CLI{Out: &out, Err: &out}
	hooks := []supervisor.HookInfo{{HookSnapshot: supervisor.HookSnapshot{Name: "deploy", Command: "./deploy.sh"}}}
	if err := c.printHuman(ops.ActionHook, hooks); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "set tokens.dboss") {
		t.Fatalf("output = %q", out.String())
	}
}

// hosts lists every host of each web process, canonical first and the www/apex redirect last,
// and skips workers.
func TestPrintHostsListsResolvedHosts(t *testing.T) {
	var out bytes.Buffer
	c := CLI{Out: &out, Err: &out}
	apps := []supervisor.Snapshot{{
		Name: "sohotasks",
		WebProcesses: []supervisor.WebProcessSnapshot{
			{Name: "web", Hosts: []string{"sohotasks.com", "*.sohotasks.com", "www.sohotasks.com"}, Redirect: &config.HostRedirect{From: "www.sohotasks.com", To: "sohotasks.com"}},
			{Name: "job", Hosts: []string{"job.sohotasks.com"}, CanonicalHost: "job.sohotasks.com"},
		},
	}}
	if err := c.printHosts(apps, ""); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"APP", "PROCESS", "HOSTS", "sohotasks", "web", "sohotasks.com, *.sohotasks.com, www.sohotasks.com -> sohotasks.com", "job.sohotasks.com"} {
		if !strings.Contains(text, want) {
			t.Errorf("hosts output missing %q:\n%s", want, text)
		}
	}
	if err := c.printHosts(apps, "missing"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `app "missing" has no web processes`) {
		t.Errorf("empty filter should name the app:\n%s", out.String())
	}
}

// ls lists one row per service with the app's URL, its own uptime and memory, and the app's last
// activity once. A worker has a port but no URL.
func TestPrintHumanListShowsServices(t *testing.T) {
	var out bytes.Buffer
	c := CLI{Out: &out, Err: &out}
	started := time.Now().Add(-2 * time.Hour)
	apps := []supervisor.Snapshot{{
		Name:         "bun",
		State:        supervisor.Running,
		LastActivity: time.Now().Add(-2 * time.Minute),
		URLs: []supervisor.WebURL{
			{Process: "web", URL: "http://bun.lvh.me:3113"},
			{Process: "admin", URL: "http://admin.bun.lvh.me:3113"},
		},
		Processes: []supervisor.ProcessSnapshot{
			{Name: "admin", Type: "admin", State: supervisor.Running, Port: 3101, PID: 4242, StartedAt: started, MemoryBytes: 31 << 20},
			{Name: "web.1", Type: "web", State: supervisor.Running, Port: 3103, PID: 4243, StartedAt: started, MemoryBytes: 58 << 20},
			{Name: "web.2", Type: "web", State: supervisor.Running, Port: 3104, PID: 4244, StartedAt: started, MemoryBytes: 57 << 20},
			{Name: "job", Type: "job", State: supervisor.Stopped, Port: 3110},
		},
	}}
	if err := c.printHuman(ops.ActionList, apps); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"NAME", "PID", "bun/admin", "bun/web.1", "bun/web.2", "bun/job", "http://admin.bun.lvh.me:3113", "http://bun.lvh.me:3113", "2h 0m", "31.0M", "4244"} {
		if !strings.Contains(text, want) {
			t.Errorf("ls output missing %q:\n%s", want, text)
		}
	}
	if got := strings.Count(text, "2min ago"); got != 1 {
		t.Errorf("last activity should appear once per app, got %d:\n%s", got, text)
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "bun/job") && strings.Contains(line, "http") {
			t.Errorf("a worker should have no URL: %q", line)
		}
	}
}

func TestPubsubDataNormalizesPayloads(t *testing.T) {
	cases := []struct {
		value string
		input io.Reader
		want  string
	}{
		{"", nil, "null"},
		{"   ", nil, "null"},
		{`{"a":1}`, nil, `{"a":1}`},
		{"plain", nil, `"plain"`},
		{"-", strings.NewReader("42"), "42"},
	}
	for _, item := range cases {
		got, err := pubsubData(item.value, item.input)
		if err != nil {
			t.Fatalf("pubsubData(%q): %v", item.value, err)
		}
		if string(got) != item.want {
			t.Fatalf("pubsubData(%q) = %s, want %s", item.value, got, item.want)
		}
	}
}

func TestParseSubcommandFlagsReadsFlagsAfterTheOperand(t *testing.T) {
	// The order the help prints: operand first, flags after. flag.Parse alone stops at the operand.
	set := flag.NewFlagSet("pg drop", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	confirm := set.String("confirm", "", "")
	operands, err := parseSubcommandFlags(set, []string{"pr222_erpx", "--confirm", "pr222_erpx"})
	if err != nil {
		t.Fatal(err)
	}
	if len(operands) != 1 || operands[0] != "pr222_erpx" || *confirm != "pr222_erpx" {
		t.Fatalf("operands=%v confirm=%q", operands, *confirm)
	}

	// A bool flag between two operands must not swallow the one after it.
	set = flag.NewFlagSet("example", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	target := set.String("target", "", "")
	force := set.Bool("force", false, "")
	operands, err = parseSubcommandFlags(set, []string{"backup-7", "--force", "--target", "scratch"})
	if err != nil {
		t.Fatal(err)
	}
	if len(operands) != 1 || operands[0] != "backup-7" || !*force || *target != "scratch" {
		t.Fatalf("operands=%v force=%t target=%q", operands, *force, *target)
	}

	set = flag.NewFlagSet("pg drop", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.String("confirm", "", "")
	if _, err := parseSubcommandFlags(set, []string{"db", "--nope"}); err == nil {
		t.Fatal("an unknown flag should still be an error")
	}
}

func TestParseEvents(t *testing.T) {
	c := CLI{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
	parse := func(args ...string) (ops.Request, error) {
		opts, err := commonArgs(args)
		if err != nil {
			t.Fatal(err)
		}
		return c.parseRemote("events", opts, &workdir{})
	}
	if request, err := parse("demo", "--filter", "plan:pro", "--since", "7d"); err != nil || request.Method != ops.ActionEvents || request.App != "demo" || request.Query != "plan:pro since=7d" {
		t.Fatalf("summary = %+v, %v", request, err)
	}
	if request, err := parse("demo", "--tail", "20"); err != nil || request.Method != ops.ActionEventsLatest || request.Lines != 20 {
		t.Fatalf("tail = %+v, %v", request, err)
	}
	if request, err := parse("demo", "--facets", "tags"); err != nil || request.Method != ops.ActionEventsFacets || request.Key != "" {
		t.Fatalf("facets = %+v, %v", request, err)
	}
	if request, err := parse("demo", "--sql", "select 1"); err != nil || request.Method != ops.ActionEventsQuery || request.SQL != "select 1" {
		t.Fatalf("sql = %+v, %v", request, err)
	}
	if request, err := parse("funnel", "demo", "checkout", "--since", "30d"); err != nil || request.Method != ops.ActionEventsFunnel || request.App != "demo" || request.Name != "checkout" || request.Query != "since=30d" {
		t.Fatalf("funnel = %+v, %v", request, err)
	}
	if request, err := parse("views", "demo"); err != nil || request.Method != ops.ActionEventsViews || request.App != "demo" {
		t.Fatalf("views = %+v, %v", request, err)
	}
	if _, err := parse("demo", "--tail", "5", "--sql", "select 1"); err == nil {
		t.Fatal("two modes must fail")
	}
}

func TestPrintEventsQuery(t *testing.T) {
	var out bytes.Buffer
	c := CLI{Out: &out, Err: &out}
	result := events.QueryResult{Columns: []string{"event", "n"}, Rows: [][]any{{"checkout", 3}, {nil, map[string]any{"a": 1}}}, RowCount: 2}
	if err := c.printHuman(ops.ActionEventsQuery, result); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "EVENT") || !strings.Contains(out.String(), "NULL") || !strings.Contains(out.String(), `{"a":1}`) || !strings.Contains(out.String(), "2 rows") {
		t.Fatalf("output = %s", out.String())
	}
}

func TestParsePR(t *testing.T) {
	c := CLI{In: strings.NewReader(""), Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
	dir := filepath.Join(t.TempDir(), "shop")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	appFile := filepath.Join(dir, config.FileName)
	if err := os.WriteFile(appFile, []byte("procfile:\n  web: ./server\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	parse := func(args ...string) (ops.Request, error) {
		opts, err := commonArgs(args)
		if err != nil {
			t.Fatal(err)
		}
		return c.parseRemote("pr", opts, &workdir{explicit: appFile})
	}
	for name, tc := range map[string]struct {
		args []string
		want ops.Request
	}{
		"deploy from the folder": {[]string{"deploy", "12"}, ops.Request{Method: ops.ActionPRDeploy, App: "shop", Ref: "12"}},
		"deploy flags after":     {[]string{"deploy", "1a2b3c4", "--app", "store", "--force"}, ops.Request{Method: ops.ActionPRDeploy, App: "store", Ref: "1a2b3c4", Force: true}},
		"close":                  {[]string{"close", "--app", "store", "12"}, ops.Request{Method: ops.ActionPRClose, App: "store", Ref: "12"}},
		"ls every app":           {[]string{"ls"}, ops.Request{Method: ops.ActionPRList}},
		"ls one app":             {[]string{"ls", "--app", "store"}, ops.Request{Method: ops.ActionPRList, App: "store"}},
	} {
		got, err := parse(tc.args...)
		if err != nil || got.Method != tc.want.Method || got.App != tc.want.App || got.Ref != tc.want.Ref || got.Force != tc.want.Force {
			t.Errorf("%s = %+v, %v", name, got, err)
		}
	}
	for name, args := range map[string][]string{
		"no command":      nil,
		"unknown command": {"open", "12"},
		"deploy no ref":   {"deploy"},
		"two refs":        {"deploy", "12", "13"},
		"force on close":  {"close", "12", "--force"},
		"ref on ls":       {"ls", "12"},
	} {
		if _, err := parse(args...); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
