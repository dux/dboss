package cli

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

type command struct {
	name    string
	aliases []string
	args    string
	group   string
	summary string
	details []string
	options []option
}

// display is the name column: the command plus any aliases, e.g. "start (s)".
func (cmd command) display() string {
	if len(cmd.aliases) == 0 {
		return cmd.name
	}
	return cmd.name + " (" + strings.Join(cmd.aliases, ", ") + ")"
}

type option struct{ flag, help string }

var configOption = option{"-c, --config <path>", "config file (default: $DBOSS_CONFIG, then ./dboss-server(.local).yaml or ./dboss(.local).yaml)"}
var socketOption = option{"--socket <path>", "control socket (default: $DBOSS_SOCKET, the config's socket when it exists, then /run/dboss/dboss.sock)"}
var jsonOption = option{"--json", "machine-readable output"}
var appArgumentNote = "app defaults to the current folder's app when run inside one."

// commands are the top-level commands: they act on the box, the session, the config or the binary.
// With appCommands they are the single source for `dboss`, `dboss help` and `<command> --help`.
var commands = []command{
	{name: "start", aliases: []string{"s"}, args: "[-c path] [--login] [-w] [--https]", group: "Host session", summary: "run the session in the foreground; Ctrl-C stops every app",
		details: []string{"Loads the config, binds the proxy, the management console and the control socket, then starts the apps that were running before.", "A host clears every listener in ports and counts its ports up from the first one. A dev session (run inside an app folder) shares ports with the dev sessions of other folders: it claims the next free ports from a per-user registry, gets the same ones back on the next start while they are free, and only clears what an earlier run of its own folder left behind.", "In a dev session on a terminal, a start while the folder's session still runs stops that session and takes over in the foreground. Without a terminal it only rescans, restarts (or starts) the app through that session, prints its banner and exits (nonzero when that failed), so `dboss start` can be repeated; a changed --https, or a key only a new session applies, takes the session over there too.", "A dev session listens on a free port for plain http; --https listens on :80 and :443 instead, with certificates from the local authority, and fails when either is taken.", "With no config file in the working directory it runs the default host: listen :80, apps in ./apps, state under ./.dboss and the console off.", "On a terminal it first prints the dboss version and one row per process under the key its output is echoed with: the URL to open for a web process, `worker` for the rest, then the console, and starts the apps right away. With -w it waits for ENTER first, so every address can be opened before any app starts; a request that arrives meanwhile gets the waiting page. A start without a terminal never waits.", "Once its app runs, a dev session on a terminal restarts it when you press r, without asking: the same audited restart as `dboss app restart`, so a web process rolls with no downtime. Typed keys are not echoed while the session runs; Ctrl-C still stops it.", "Under systemd only dboss's own log reaches journald; app output stays in dir/log, and no banner or console link is printed.", "On a terminal a host's proxy.listen port that needs root or CAP_NET_BIND_SERVICE falls back to the first free port of ports instead of exiting; under systemd the same bind failure is fatal."},
		options: []option{configOption, {"--login", "print a one-time loopback sign-in link for the console (local development)"}, {"-w", "wait for ENTER after the banner before starting the apps"}, {"--https", "dev session: listen on :80 and :443 with the local certificate authority instead of a free http port"}}},
	{name: "systemd", args: "[-c path] [--user name] [--group name] [--bin path] [--install]", group: "Host session", summary: "print the systemd unit for this config, or install and enable it",
		details: []string{"The unit runs `dboss start -c <absolute config>` as the given user from the config directory with Restart=always and CAP_NET_BIND_SERVICE for port 80, so the daemon never runs as root.", "It puts the user's ~/.local/bin first in PATH, which is where mise lives, and hands that user /sys/fs/cgroup/dboss before the daemon starts; without it a non-root daemon falls back to the procgroup backend and the memory and cpu limits are ignored."},
		options: []option{configOption, {"--user <name>", "service user (default: $SUDO_USER under sudo, else the current user)"}, {"--group <name>", "service group (default: the user's primary group)"}, {"--bin <path>", "dboss binary (default: this executable)"}, {"--install", "write /etc/systemd/system/dboss.service, reload systemd and enable the service"}}},
	{name: "kill", args: "[-c path]", group: "Host session", summary: "stop every app and terminate every listener left in ports",
		details: []string{"Asks the running host to stop each app, then kills whatever still listens in the range. Use it to clean up after a crash or a stray process.", "Inside an app folder it only kills what listens on the ports that folder's dev session claimed, so the dev sessions of other folders keep running."},
		options: []option{configOption, jsonOption}},
	{name: "login", args: "", group: "Host session", summary: "print one-time console URLs that sign you in as cli@localhost",
		details: []string{"The links are valid for 3 minutes and work once. They need management.host to be set in the host config.", "It prints a loopback URL on the console's own port (the first port of ports), which needs no DNS, and the public URL on management.host for a direct browser. Both carry the same token, so opening one invalidates the other. Without a public URL, tunnel the port first: ssh -L 3100:127.0.0.1:3100 <host>."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "audit", args: "[--app name] [--actor who] [--action name] [-n rows]", group: "Host session", summary: "list operator actions: start, stop, restart, destroy, hook runs and config writes",
		details: []string{"Every mutating action records who did what to which app and the result. Console actions carry the signed-in email, hook pings the hook that fired, and control-socket actions are attributed to `cli`.", "Rows are kept for audit_retention (default 8760h, 0 forever) and pruned with the daily log prune."},
		options: []option{{"--app <name>", "only one app"}, {"--actor <who>", "only one actor"}, {"--action <name>", "only one action"}, {"-n <rows>", "maximum rows (default 200)"}, socketOption, configOption, jsonOption}},

	{name: "app", aliases: []string{"a"}, args: "<command> [options]", group: "Apps (dboss app <command>)", summary: "list, start, stop and inspect the apps of the running host or of this folder's dev session"},

	{name: "deploy", args: "sync [user@host:/path] [--app name] [-n] | git <url> [--app name] [--token t] | pull [user@host:/path] [--force] | apply <path> [--app name] [-n] | ip", group: "Deploy", summary: "push an app or a host config to a box: sync over ssh, or git pull through the deploy hook",
		details: []string{"Run inside the app folder, or the host folder, on your machine.", "sync ships exactly the files git tracks (git ls-files), with their working-tree content. Untracked and ignored files never leave the machine: .env, .env.local, dboss.local.yaml and scratch files stay local, and a file the box needs is placed there on purpose. rsync copies the changed files, then `dboss deploy apply` runs on the box over ssh: it removes the files an earlier sync shipped and this one no longer does (listed in .dboss-sync in the app folder), and restarts the app. Files that only exist on the box are never touched. Needs git, rsync and ssh here, and rsync plus dboss on the ssh user's PATH on the box.", "In an app folder the target defaults to its server key: a bare ssh destination means <server>:/srv/dboss/apps/<folder name>, a full user@host:/path is taken as written.", "An app's deploy key builds the release here: deploy.build runs in the app folder first and stops the sync when it fails, and deploy.dir ships every file under that folder instead of the files git tracks. A top-level .env, .env.*, dboss.local.yaml or dboss-server.local.yaml there is refused, since the box owns them.", "In a host folder (dboss-server.yaml) the target defaults to <folder name>:/srv/dboss, so the folder name is the ssh destination. apply validates the shipped dboss-server.yaml, then rescans and lists the host keys that need a daemon restart; it never restarts the daemon. A dboss-server.local.yaml on the box replaces the shipped file entirely, so every host sync warns about it.", "pull copies a box's live host file (dboss-server.local.yaml when it has one, else dboss-server.yaml) into ./dboss-server.yaml; the target defaults like a host sync, and a local file that differs is kept unless --force.", "git needs no ssh: it posts the app's deploy hook (hooks: {deploy: true}, git pull --ff-only plus restart) with tokens.dboss as a bearer token, waits until the pull and the restart are done, and prints the hook's output. A failed pull exits with its exit code.", "apply is the box's half of sync; sync runs it for you. ip is the box's half of `cf dns`: it prints the box's public IP."},
		options: []option{{"--app <name>", "app name on the box (default: the remote folder name for sync, the current folder's app for git)"}, {"-n, --dry-run", "sync: list what would be copied and removed, without restarting"}, {"--token <token>", "git: the box's tokens.dboss (default: $DBOSS_TOKEN)"}, {"--force", "pull: overwrite a local dboss-server.yaml that differs from the box"}, configOption}},
	{name: "cf", args: "dns [--set] [--ip addr] [--dns-only] [--force] [--token t]", group: "Deploy", summary: "point the app's hostnames at its server on Cloudflare",
		details: []string{"Run inside the app folder, on your machine. dns reads every hostname the app's web processes answer from the shipped dboss.yaml (host, or subdomain and domain, the www/apex redirect included), the way the box reads it: a hostname is one record, *.x a wildcard record, .x both x and *.x; mail.* and IP literals are skipped with a warning.",
			"The records point at the app's server (the server key): ssh runs `dboss deploy ip` there, which prints the box's public IP, the one the console's Sys tab shows. An IPv4 address makes A records, an IPv6 one AAAA records.",
			"Without --set it prints each name's current and wanted record and changes nothing. --set creates the missing records and updates the ones that differ, in place; it never deletes a record. A second record of the same type is a conflict to resolve in Cloudflare, and a CNAME is only replaced with --force. Records of other types share the name and are left alone.",
			"The token needs Zone:Read and DNS:Edit on the app's zones. Records are proxied unless --dns-only, which a box that terminates TLS itself (proxy.tls) needs."},
		options: []option{{"--set", "create and update the records (default: show the plan only)"}, {"--ip <addr>", "address the records point at (default: asked from the server over ssh)"}, {"--dns-only", "unproxied records"}, {"--force", "replace a CNAME at an app hostname"}, {"--token <token>", "Cloudflare API token (default: $CLOUDFLARE_API_TOKEN)"}, configOption}},

	{name: "pg", args: "[backups | backup [database] | delete <backup-id> | drop <database> --confirm <database>]", group: "PostgreSQL", summary: "inspect the host PostgreSQL, list backups, run one, delete one, or drop a database",
		details: []string{"With no argument it prints the server version, connection, uptime, activity and every database with its size and backup rotation.", "backup dumps every selected database: each app's db.pg database whose backup is on, and every database in postgres.backups; give a name to dump one. delete removes one recorded dump. drop removes a database and requires its name as --confirm.", "Scheduled backups run daily and are kept on the box for their database's rotation window; a manual backup is kept until you remove it. Dumps live under pg_backup/<database> as a zip of a plain-SQL dump and are uploaded to the backup.s3 bucket when one is set; --json shows where (remote) or why not (remote_error). The server is reached through postgres.dsn, or a local socket and 127.0.0.1 using the PG* environment when it is empty."},
		options: []option{{"--confirm <name>", "repeat the database name to drop it"}, socketOption, configOption, jsonOption}},

	{name: "init", args: "[service|app]", group: "Config", summary: "print a fully commented starter config for a service or an app",
		details: []string{"Every key is printed commented out with its default, or an example when it has none, so you uncomment only what you need. With no argument it asks with an up/down menu; pipe input or pass the type to skip it.", "Save it with `dboss init > dboss-server.yaml` at the host root, or `dboss init app > dboss.yaml` inside an app folder."}},
	{name: "config", args: "[app] [-d] | --keys [filter] | --reference | history [app] | restore [app] <revision>", group: "Config", summary: "validate and print a config file, the resolved config, or the key reference",
		details: []string{"Validates first: an unknown key, a bad value or a syntax error is reported with file, line, key and a hint.", "Without -d the file is printed as written, comments included. With -d every default is filled in: the host config, or with an app that app's effective config after the host defaults and its own overrides are merged.", "--keys lists every key with a one-line description and its default, or an example when it has none; a filter narrows by key name. --reference prints the long annotated reference, shipped inside the binary.", "history lists the last 50 saved revisions of the host file or one app's file under dir/state/config-history; restore writes one back. The running host applies it on the next rescan."},
		options: []option{{"-d, --defaults", "print the resolved config with defaults instead of the file as written"}, {"--keys [filter]", "list every configuration key with description and default"}, {"--reference", "print the annotated configuration reference"}, configOption, jsonOption}},
	{name: "pages", args: "[app] | dump [app] [name...] [--all] [--force]", group: "Config", summary: "list the pages dboss serves and which file renders each, or write them out to edit",
		details: []string{"dboss answers some requests itself: starting, waiting, stopped, crashed, maintenance, error, forbidden, blocked, signed_out, and on the host 404 and login. Each is <name>.html in the pages folder (pages:, default ./public/error_pages), else template.html there, else the host's, else the built-in template.", "dump writes template.html, or the named pages with their wording written in, into the app's pages folder (or the host's without an app). --all writes the template and every page. An existing file is kept unless --force.", "Pages fill {{status}}, {{title}}, {{message}}, {{action}}, {{app}} and {{dboss_logo}}; any other {{...}} is left alone."},
		options: []option{{"--all", "dump the template and every page"}, {"--force", "overwrite existing files"}, configOption, jsonOption}},
	{name: "check", args: "[-c path]", group: "Config", summary: "validate the config and every app without starting anything",
		details: []string{"Exits 1 and lists each invalid app when something is wrong. Good as a pre-deploy step."},
		options: []option{configOption, jsonOption}},
	{name: "doctor", args: "[-c path]", group: "Config", summary: "preflight a box: tools, writable directories, valid config and a clear port range",
		details: []string{"Checks that lsof is on PATH, that dir and its state and log folders are writable, that the config and every app load, and whether anything still listens in ports. Warns on listeners a start would clear; fails on anything that would stop the session.", "When an app turns on its sandbox it also checks that this machine can run one (Linux 6.12+ with Landlock and unprivileged user namespaces) and that every sandboxed bind port is allowed without a capability."},
		options: []option{configOption, jsonOption}},
	{name: "rescan", args: "", group: "Config", summary: "re-read dboss-server.yaml, the apps directory and every app dboss.yaml",
		details: []string{"App-level changes apply right away. Host keys that changed (proxy, ports, apps, ...) are listed as restart required."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "ports", args: "", group: "Config", summary: "show the live port table, one fixed port per app process",
		options: []option{socketOption, configOption, jsonOption}},
	{name: "password", args: "", group: "Config", summary: "print a bcrypt hash for basic_auth",
		details: []string{"Prompts without echo on a terminal; reads one line from stdin otherwise, so `printf secret | dboss password` works in scripts."}},
	{name: "token", args: "[-c path]", group: "Config", summary: "print the webhook token hook pings and /metrics present",
		details: []string{"Prints tokens.webhook from the host config, or the token derived from tokens.dboss when it is empty, so a Prometheus scrape config or a Git host webhook never holds the admin token. It reads the config file only; no daemon is needed."},
		options: []option{configOption}},
	{name: "trust", args: "", group: "Config", summary: "trust the local certificate authority behind a dev session's HTTPS",
		details: []string{"A dev session started with --https (`dboss start --https` in an app folder) serves HTTPS on :443, with certificates from one local authority per user, kept in the user config directory and shared by every project.", "trust adds that root to the login keychain on macOS (it asks for your password) or to the system store through sudo on Debian and Fedora. Anywhere else it prints the file to import by hand. It does nothing when the root is already trusted."}},
	{name: "sshkey", args: "[list [--dir path] [--json]] | new [name] [-t type] [-b bits] [-C comment] [-f path] [--no-passphrase] [--force]", group: "Config", summary: "list the local SSH public keys, or create a new key",
		details: []string{"list prints every *.pub in ~/.ssh as name plus the public key value, ready to paste into GitHub or GitLab. --json adds the type, bits, fingerprint, comment and whether the private key exists next to it.", "new runs ssh-keygen, ed25519 by default, then prints the public value and the GitHub and GitLab add pages. It refuses to overwrite an existing key without --force."},
		options: []option{{"--dir <path>", "key directory (default ~/.ssh)"}, {"-t <type>", "ed25519 (default), rsa or ecdsa"}, {"-b <bits>", "key bits (default 4096 rsa, 521 ecdsa)"}, {"-C <comment>", "key comment (default user@host)"}, {"-f <path>", "target path (default <dir>/<name>)"}, {"--no-passphrase", "create without a passphrase"}, {"--force", "overwrite an existing key"}, jsonOption}},

	{name: "version", args: "", group: "Binary", summary: "print the dboss version",
		details: []string{"The version comes from .version, which `make release` stamps with vstamp from the number of commits in main: the last two digits are minor and patch, the rest is major, so 143 commits is v1.4.3. The release tag carries the same version.", "A binary built straight from source with `go build` reports dev, since only `make build` and `make assets` inject the version."}},
	{name: "update", args: "[--check] [--version tag] [--force]", group: "Binary", summary: "download and install the latest dboss release",
		details: []string{"Resolves the latest release on GitHub, compares it with this binary, downloads the asset for this platform, verifies its sha256 against the release checksums and replaces the running executable. A failed check leaves the old binary untouched.", "It follows a symlink to the real file, so `~/bin/dboss` updates what it points at. When the binary directory is not writable it stops and asks for `sudo dboss update`; it never elevates itself.", "The running host keeps the old binary in memory until it is restarted. After an install it prints how: sudo systemctl restart dboss when the systemd unit exists, a stop-and-start hint when a hand-run daemon answers on the control socket, and nothing when neither runs."},
		options: []option{{"--check", "report whether a newer release exists, then exit"}, {"--version <tag>", "install a named release instead of the latest"}, {"--force", "install over a from-source build or the same version"}, jsonOption}},
}

// appCommands live under `dboss app`: every command that acts on or lists apps.
var appCommands = []command{
	{name: "add", args: "<git-url> [--name name] [--branch branch] [--host host]", summary: "clone a repository with a dboss.yaml into the apps folder and start it",
		details: []string{"The URL may be https://host/owner/repo, ssh://..., git@host:owner/repo or the GitHub shorthand owner/repo. Private GitHub repositories over https use tokens.github, which is only ever offered to github.com; ssh remotes use the service user's key.", "The name defaults to the repository name and must not exist in the apps folder yet; to update an app that is already there, deploy to it. --branch clones that branch instead of the default one.", "--host replaces the host or subdomain of the app's single web process: the checkout's dboss.yaml is copied to dboss.local.yaml with that host, so the repository's own domain never goes live on this box.", "A host another app already claims the same way (both host, or both subdomain) is refused; a host taking a hostname another app only derives from its subdomain moves it to the new app. When anything fails after the clone, the folder is removed again."},
		options: []option{{"--name <name>", "app folder name (default: the repository name)"}, {"--branch <branch>", "branch to clone (default: the remote's default branch)"}, {"--host <host>", "serve the app on this host instead of the ones in its dboss.yaml"}, socketOption, configOption, jsonOption}},
	{name: "pr", args: "deploy|close <num_or_hash> [--app app] [--force] | ls [--app app]", summary: "run a pull request or a commit of an app as its own app, dboss_pr_<app>_<ref>",
		details: []string{"The ref is a pull request number (1-6 digits) or a commit hash (7-40 hex characters). The copy is fetched from the app's own git remote: a pull request through refs/pull/<n>/head (GitHub) or refs/merge-requests/<n>/head (GitLab), so a pull request from a fork needs no fork URL; a short hash is looked up across every branch and pull request.",
			"deploy creates the copy when it is missing. When it exists at an older commit (the pull request moved), or with --force, it deletes the copy (running its destroy step) and creates it again; at the same commit it only starts it. It waits for the start, so a failed create or start step comes back as an error.",
			"The copy runs the commit's own dboss.yaml with its _prod and then _pr values applied and $PR_REF (the number, or c plus 8 hex of the commit) expanded, written to dboss.local.yaml. Its hooks, server, deploy and branch keys are dropped. A copy that keeps a host of a running app is refused: override host or subdomain with a _pr key.",
			"close stops the copy, runs its destroy step and removes it; no copy is no error. ls lists the copies of --app, or of every app. deploy and close default to the current folder's app."},
		options: []option{{"--app <app>", "parent app (default: the current folder's app; ls: every app)"}, {"--force", "deploy: delete and create the copy again on the same commit"}, socketOption, configOption, jsonOption}},
	{name: "ls", args: "", summary: "list every service with its state, port, URL, uptime, last activity and memory",
		details: []string{"One row per service: NAME is `app/process`, so a `web: count 2` app shows `app/web.1` and `app/web.2`, and a second web process is its own row. Stopped services are listed too.",
			"STATE is the service's own state (stopped, starting, running, stopping or crashed); `maintenance` and `draining` are app-wide and ride the app's first row.",
			"PORT is the service's private loopback port. URL is the proxy address to open, without the port on `:80`/`:443` and `https` in a dev `--https` session; a worker or a wildcard-only host set has no URL.",
			"UPTIME and MEM (APPROX) are per service, and PID is its process id while running (`-` when stopped). LAST ACTIVITY is the app's time since its last request, a relative age like `3min ago`, shown on the app's first row."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "hosts", args: "[app]", summary: "list the hostnames every app web process answers",
		details: []string{"One row per web process: the app, the process and the hostnames it answers, as resolved from host, or subdomain and domain (canonical first, the www/apex redirect last as from -> to). Workers have none and are not listed.",
			"Give an app name to show only that app.", "The hosts come from the running host's live snapshots; a wildcard like `*.foo.com` and a concrete `baz.foo.com` are both listed, and requests for baz.foo.com go to the concrete one."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "start", args: "[app]", summary: "start an app; rescans first when it is not known yet",
		details: []string{appArgumentNote, "An app that is stopped is also started automatically by the first proxied request."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "stop", args: "[app]", summary: "stop an app and keep it stopped until app start or the next request",
		details: []string{appArgumentNote, "Inside an app folder whose dev session runs, it stops that whole session (the app is the session), wherever it was started."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "restart", args: "[app]", summary: "stop and start an app on the same ports",
		details: []string{appArgumentNote},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "destroy", args: "[app]", summary: "stop and permanently remove an app with deletable: true",
		details: []string{appArgumentNote, "Removes the app folder recursively. The app must set deletable: true."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "status", args: "[app]", summary: "full detail for one app: processes, restarts, resources, request rates",
		details: []string{appArgumentNote},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "logs", args: "[app] [-f] [-n lines] [--process name] [--search q] [--level l] [--channel c]", summary: "print or follow the process logs of an app, or search the log store",
		details: []string{appArgumentNote, "Without a search flag it tails the live process log files. With --search, --level or --channel it queries the SQLite log store instead: --search is a prefix text match over the message, --level one level, and --channel a channel id such as stdout, request:web or file:production.log."},
		options: []option{{"-f", "follow: keep printing new lines"}, {"-n <lines>", "rows or lines (default 200)"}, {"--process <name>", "one process only"}, {"--search <text>", "search the log store"}, {"--level <level>", "log level filter in store mode"}, {"--channel <id>", "channel filter in store mode"}, socketOption, configOption, jsonOption}},
	{name: "events", args: "[app] [--filter f] [--since 7d] [--tail n | --facets key | --sql q] | views [app] | funnel [app] <name>", summary: "count, list and query the analytics events an app writes to log/*.json.log",
		details: []string{appArgumentNote,
			"Each line of log/<ns>.json.log is one event: {\"msg\": \"...\", \"tags\": [\"beta\", \"plan:pro\"], \"data\": {\"event\": \"checkout\", \"user_id\": \"u_1\", ...}}. dboss stores them as Parquet under dir/log/<app>/events; the app sees the path as DBOSS_EVENTS_DIR.",
			"Bare, it counts events per namespace and event over the last 30 days. A filter narrows every mode: a bare word is the event (checkout, checkout_*, a,b), plan:pro a tag pair, plan: any value, #beta a label, user= anon= tenant= ns= country= req= the fixed columns, value>10, data.key=v, \"text\" in msg, since=7d from= to=, and a leading - negates a term.",
			"--facets plan lists the values of a tag key, --facets '#' the labels, --facets tags the tag keys and --facets data. the data keys. --sql and funnel need the duckdb CLI on PATH; SQL runs against the views events, events_daily, facets, data_keys and every saved view, inside the app's events directory only.",
			"views lists the saved views and funnels (dboss.yaml and console) and where views.sql is."},
		options: []option{{"--filter <f>", "event filter"}, {"--since <duration>", "shorthand for since= in the filter"}, {"--tail <n>", "the newest n events"}, {"--facets <key>", "values of a tag key, # labels, tags, data."}, {"--sql <query>", "run DuckDB SQL (audited)"}, socketOption, configOption, jsonOption}},
	{name: "maintenance", args: "[app] on|off", summary: "answer every request with the maintenance page while the app keeps running",
		details: []string{appArgumentNote, "HTML GETs get 503 with the maintenance page (see dboss pages); everything else an empty 503 with Retry-After: 30.", "The flag survives a host restart."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "cron", args: "[app] | run [app] <job>", summary: "list an app's scheduled jobs, or run one now",
		details: []string{appArgumentNote, "Jobs are declared under cron: in the app's dboss.yaml, each with a schedule (every 5m, every 2h, every 1d or a 5-field cron expression) and a command. They run in the app folder with the app environment, even while the app is stopped, and their output is written to the log store."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "hooks", args: "[app] | run [app] <hook>", summary: "list an app's deploy hooks with their ping URL, or run one",
		details: []string{appArgumentNote, "Hooks are declared under hooks: in the app's dboss.yaml. A signed HTTP POST to https://<management.host>/hooks/<app>/<hook> starts the hook; a hook with restart: true restarts the app when it exits 0.", "Every ping presents tokens.dboss from dboss-server.yaml: in the URL, as a bearer token, as X-Gitlab-Token, or as the key of GitHub's body signature. Every call prints the ready-made ping URL to paste into a Git host webhook; without tokens.dboss there is none and every ping answers 401."},
		options: []option{socketOption, configOption, jsonOption}},
	{name: "pubsub", args: "[app] | secret [app] | rotate [app] | publish [app] <channel> [--event name] [--data json|-] | help", summary: "list an app's realtime channels, its publish secret, or publish a message",
		details: []string{appArgumentNote, "Realtime channels are served on the app's own hosts under the web process's pubsub path. A subscriber connects to <path>/<channel> over a WebSocket or SSE; a publisher POSTs the same URL with the publish secret. `dboss app pubsub help` prints the browser client and copy-paste examples.", "secret prints the effective publish secret and ready-made URLs; rotate replaces a generated one. A secret set in the config cannot be rotated."},
		options: []option{{"--event <name>", "event name (default message)"}, {"--data <json|->", "JSON payload, or - to read stdin"}, socketOption, configOption, jsonOption}},
	{name: "exec", args: "[options] [app] <command> [args...]", summary: "run a one-off command in the app's environment",
		details: []string{"Runs the command in the app folder with the app environment and prints its combined output. The app argument is optional inside an app folder or when the config there is an app.", "Options must come before the command, so the command's own flags (including -c) pass through untouched. The command is killed after --timeout (default 1m) and its exit code becomes dboss's exit code."},
		options: []option{{"--timeout <duration>", "kill the command after this long (default 1m)"}, socketOption, configOption, jsonOption}},
}

func findCommand(table []command, name string) *command {
	for i := range table {
		if table[i].name == name || slices.Contains(table[i].aliases, name) {
			return &table[i]
		}
	}
	return nil
}

// isApp reports whether name opens the app namespace: `app` or its alias.
func isApp(name string) bool {
	cmd := findCommand(commands, name)
	return cmd != nil && cmd.name == "app"
}

// unknownCommand is the error for a name missing from its table. misplaced is true when the other
// table has it, and the error then names the full command.
func unknownCommand(app bool, name string) (err error, misplaced bool) {
	if app {
		if cmd := findCommand(commands, name); cmd != nil {
			return fmt.Errorf("%q is not an app command: dboss %s", name, cmd.name), true
		}
		return fmt.Errorf("unknown app command %q", name), false
	}
	target := name
	if name == "run" {
		target = "start"
	}
	if cmd := findCommand(appCommands, target); cmd != nil {
		return fmt.Errorf("%q is an app command: dboss app %s", name, cmd.name), true
	}
	return fmt.Errorf("unknown command %q", name), false
}

// wantsHelp reports whether args ask for help of the command they belong to.
func wantsHelp(args []string) bool {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" || arg == "-help" {
			return true
		}
	}
	return false
}

// usage prints the overview: every command grouped, the app commands in their own group, then the
// shared options.
func (c CLI) usage(out io.Writer) {
	style := newStyle(out)
	fmt.Fprintf(out, "%s runs, proxies and supervises the apps on one host.\n\n", style.bold("dboss"))
	fmt.Fprintf(out, "%s\n  dboss <command> [options]\n  dboss app <command> [options]   (short: dboss a)\n  dboss help [app] <command>\n", style.heading("Usage"))
	width := max(nameWidth(commands), nameWidth(appCommands))
	var group string
	for _, cmd := range commands {
		if cmd.group != group {
			group = cmd.group
			fmt.Fprintf(out, "\n%s\n", style.heading(group))
		}
		if cmd.name == "app" {
			writeCommands(out, style, appCommands, width)
			continue
		}
		writeCommands(out, style, []command{cmd}, width)
	}
	writeSharedOptions(out, style)
	fmt.Fprintf(out, "Run %s for details on one command.\n", style.command("dboss help [app] <command>"))
}

// appUsage prints the overview of `dboss app`.
func (c CLI) appUsage(out io.Writer) {
	style := newStyle(out)
	cmd := findCommand(commands, "app")
	fmt.Fprintf(out, "%s\n  dboss %s %s\n\nAlias: %s\n\n", style.heading("Usage"), style.command(cmd.name), cmd.args, strings.Join(cmd.aliases, ", "))
	fmt.Fprintf(out, "%s.\n\n%s\n", capitalize(cmd.summary), style.heading("Commands"))
	writeCommands(out, style, appCommands, nameWidth(appCommands))
	writeSharedOptions(out, style)
	fmt.Fprintf(out, "Run %s for details on one command.\n", style.command("dboss help app <command>"))
}

// help prints the page of one command, named by its path: ("start") or ("app", "logs").
func (c CLI) help(out io.Writer, path ...string) error {
	table, prefix, name, app := commands, "", path[0], isApp(path[0])
	if app {
		if len(path) == 1 {
			c.appUsage(out)
			return nil
		}
		table, prefix, name = appCommands, "app ", path[1]
	}
	cmd := findCommand(table, name)
	if cmd == nil {
		err, _ := unknownCommand(app, name)
		return err
	}
	style := newStyle(out)
	fmt.Fprintf(out, "%s\n  dboss %s %s\n\n", style.heading("Usage"), style.command(prefix+cmd.name), cmd.args)
	if len(cmd.aliases) > 0 {
		fmt.Fprintf(out, "Alias: %s\n\n", strings.Join(cmd.aliases, ", "))
	}
	fmt.Fprintf(out, "%s.\n", capitalize(cmd.summary))
	for _, line := range cmd.details {
		fmt.Fprintf(out, "\n%s\n", wrap(line, 96))
	}
	if len(cmd.options) > 0 {
		fmt.Fprintf(out, "\n%s\n", style.heading("Options"))
		writeOptions(out, style, cmd.options)
	}
	return nil
}

func capitalize(text string) string { return strings.ToUpper(text[:1]) + text[1:] }

func nameWidth(table []command) int {
	width := 0
	for _, cmd := range table {
		width = max(width, len(cmd.display()))
	}
	return width
}

func writeCommands(out io.Writer, style style, table []command, width int) {
	for _, cmd := range table {
		name := cmd.display()
		fmt.Fprintf(out, "  %s%s   %s\n", style.command(name), strings.Repeat(" ", width-len(name)), cmd.summary)
	}
}

func writeSharedOptions(out io.Writer, style style) {
	fmt.Fprintf(out, "\n%s\n", style.heading("Options"))
	writeOptions(out, style, []option{configOption, socketOption, jsonOption})
	fmt.Fprintf(out, "\nRemote commands talk to the running host over its control socket.\n")
}

func writeOptions(out io.Writer, style style, options []option) {
	width := 0
	for _, item := range options {
		width = max(width, len(item.flag))
	}
	for _, item := range options {
		fmt.Fprintf(out, "  %s%s   %s\n", style.command(item.flag), strings.Repeat(" ", width-len(item.flag)), item.help)
	}
}

func wrap(text string, width int) string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && len(line)+1+len(word) > width {
			lines = append(lines, line)
			line = word
			continue
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	return strings.Join(append(lines, line), "\n")
}

// style adds ANSI bold and colour only when the writer is a terminal.
type style struct{ enabled bool }

func newStyle(out io.Writer) style {
	file, ok := out.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" {
		return style{}
	}
	info, err := file.Stat()
	return style{enabled: err == nil && info.Mode()&os.ModeCharDevice != 0}
}

func (s style) bold(text string) string    { return s.wrap("1", text) }
func (s style) heading(text string) string { return s.wrap("1;36", text) }
func (s style) command(text string) string { return s.wrap("36", text) }
func (s style) wrap(code, text string) string {
	if !s.enabled {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}
