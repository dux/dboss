# <img src="internal/pages/logo.svg" alt="" width="32" height="32"> dboss

Your own mini-Heroku on one server: a single-binary Kubernetes alternative that runs, routes, logs and monitors all your apps.
At heart it is a reverse proxy, with a supervisor, HTTPS, log store and web console built around it, all in a single file configured by one `dboss.yaml` per app.

Apps run on bare metal as plain processes: no containers, no VM layer and no overlay network between the request and your code, so you get the full speed of the box with Heroku's simplicity.
Under the hood it is a generic procfile runner, so any command can be a service: a Rails server, a Go binary, a worker, or `docker compose up` when you do want Docker.

<table>
  <tr>
    <td width="33%"><a href="assets/screen-1.png"><img src="assets/screen-1.png" alt="Overview" width="100%"></a></td>
    <td width="33%"><a href="assets/screen-2.png"><img src="assets/screen-2.png" alt="Logs" width="100%"></a></td>
    <td width="33%"><a href="assets/screen-3.png"><img src="assets/screen-3.png" alt="Traffic" width="100%"></a></td>
  </tr>
  <tr>
    <td align="center">Overview - apps, processes, jobs, hooks</td>
    <td align="center">Logs - requests and process output, searchable</td>
    <td align="center">Traffic - requests, error rate, latency, top paths</td>
  </tr>
</table>

## Who this is for

You have a handful of apps and one decent server, and you want them online without operating a cluster.

dboss is for you if:

* You do not use Kubernetes, and do not want to learn it to run four apps - Rails, Django, Go or Docker.
* You do not need a swarm of application servers, autoscaling or multi-region failover.
* One box with enough RAM is genuinely enough, and you would rather spend that RAM on your apps than on a control plane.
* You want to see what is running, read the logs and fix the config without stitching together five separate tools.

If you really do need a cluster, use a cluster.
dboss is deliberately a single-host tool, and it is very good at being one.

## What you get

All of it is in the one binary: no sidecars, no agents, no extra database, no YAML you did not write.

* **Routing** - requests reach the right app by hostname, with wildcards, canonical redirects and static files from disk.
* **Process supervision** - procfile per app, workers, several instances, restart backoff, health checks and zero-downtime rolling restarts.
* **Apps that sleep** - an idle app stops on its own and the next request wakes it.
* **HTTPS** - on-demand Let's Encrypt certificates, Cloudflare Origin CA certificate files, or Cloudflare in front.
* **Logs** - every log line and request in a per-app SQLite store with full-text search. All app logs are automaticly stored and rotated.
* **Exceptions** - app exceptions grouped by fingerprint, with counts, resolve and ignore.
* **Traffic** - requests over time, error rate, latency quantiles, top and slowest paths per app.
* **Events** - JSON event lines stored as Parquet, with filters, saved views, funnels and DuckDB SQL.
* **Deploys** - `dboss deploy sync` over ssh, `dboss deploy git`, or a signed GitHub/GitLab webhook.
* **Scheduled jobs** - per-app cron that runs even while the app is stopped.
* **Access control** - basic auth, a shared password page, IP allowlists or SSO sign-in in front of any app, no app code changes.
* **Web console** - live state, start/stop, log search, config editing with history, and an audit row for every action.
* **PostgreSQL** - a database and login role per app, created before it starts, plus inspection, scheduled backups with rotation, S3 upload and download.
* **PubSub** - realtime channels over WebSocket or SSE.
* **Vibe** - an AI panel docked on the app's pages: a chat that edits it, its diffs, Restart, Reset, Commit and Push, and MCP for any agent.
* **HTTP API** - every CLI action as `POST /api/<action>` with a bearer token, a guide at `GET /api` and an OpenAPI export.
* **Metrics and alerts** - Prometheus `/metrics`, `/healthz`, `/readyz`, and webhook alerts on crashes, OOM kills, full disks, error rates and slow responses.
* **Resource limits** - per-process memory and CPU limits on a cgroup v2 host.
* **Sandbox** - confine an app to its own folder and the ports it names, with every other app, socket and secret on the box hidden from it (Linux 6.12+, no root, no containers).

Install is one command and the service runs as an ordinary user, not root.
`dboss start` on your laptop gives you the same thing locally, with no sudo and no setup.

## How it works

Each app is a folder with a `dboss.yaml` naming its processes and hostnames.
dboss reads them, hands every process a fixed `PORT`, proxies HTTP to the right one by hostname, stops idle apps and wakes them on the next request, and ingests every process log and request row into that app's log store.
Daemon features are modules with a common lifecycle, so a new one (an ingestion sink, a security filter) plugs in at one place.

dboss itself needs no containers; an app that wants Docker runs it from its procfile (see [Containers](#containers)).
Deploys are two commands, `dboss deploy sync` and `dboss deploy git` (see [Deploying](#deploying)).
The configuration reference ships in the binary: `dboss config --reference`, also embedded from `./internal/config/reference.yaml`.

## Requirements

* Go 1.25 or newer to build.
* Linux for production, macOS for development.
* Nothing else at runtime: the binary embeds the console assets and the configuration reference.
* Optional: the [duckdb](https://duckdb.org) CLI 1.3 or newer on `PATH` for event SQL and funnels. Events are stored, counted and filtered without it.

## Install

One script installs the binary and, with a flag, sets up the host it runs.
It asks GitHub for the latest release, downloads the `linux` or `darwin` build for the machine's architecture (`amd64` or `arm64`), verifies it against the release checksums and installs it as `/usr/local/bin/dboss`.

```sh
curl -fsSL https://raw.githubusercontent.com/dux/dboss/main/install.sh | sh          # binary only
curl -fsSL https://raw.githubusercontent.com/dux/dboss/main/install.sh | sh -s -- --help
```

Set `DBOSS_INSTALL_DIR` to change the target, or `DBOSS_VERSION` (for example `v0.1.0`) to pin a release.

### Development (macOS or Linux)

```sh
curl -fsSL https://raw.githubusercontent.com/dux/dboss/main/install.sh | sh -s -- --dev
cd ./dboss && dboss start
```

`--dev` creates `./dboss/apps` and writes a starter `./dboss/dboss-server.yaml` from `dboss init service`; `--dir` puts it somewhere else.
Nothing is installed as a service and no `sudo` is needed: on a terminal a `proxy.listen` port this session may not bind moves to the first free port of `ports`, and the daemon logs the address it took.
Stop it with Ctrl-C, which stops every app with it.

### Production (Linux)

```sh
curl -fsSL https://raw.githubusercontent.com/dux/dboss/main/install.sh | sudo sh -s -- --server --user deploy
```

`--server` needs root once, to write `/etc/systemd/system/dboss.service`. Everything after that runs unprivileged. It:

* creates `/srv/dboss/apps` and a starter `/srv/dboss/dboss-server.yaml` when they are not there yet (`--dir` moves the host),
* gives the whole directory to `--user`, so the runtime `dir`, the certificate cache and the generated pubsub secrets belong to the service user from the first start,
* runs `dboss check` as the gate, then `dboss systemd --install` to write, reload and enable the unit.

The user must already exist - reuse the account `dboss deploy sync` connects as, so shipped files, app-written files and logs all have one owner and the control socket needs no group setup.
The unit runs the daemon as that user with `CAP_NET_BIND_SERVICE`, so it binds `:80` and `:443` without being root.

Then set `management.host`, `management.admins` and `tokens.dboss` in `/srv/dboss/dboss-server.local.yaml` (server-only, gitignored, never touched by a deploy), restart, and sign in:

```sh
sudo systemctl restart dboss
dboss login
```

Check it came up unprivileged:

```sh
systemctl status dboss
ps -o user= -p $(systemctl show -p MainPID --value dboss)   # the deploy user, not root
dboss doctor
```

### Updating

```sh
dboss update --check        # is there a newer release?
sudo dboss update           # download it, verify it, replace the binary
sudo systemctl restart dboss # only when dboss update says so
```

`dboss update` does what the install script does, without the host setup: it asks GitHub for the latest release, downloads the asset for this platform, verifies its sha256 against the release `checksums.txt` and renames it over the running executable.
A failed download or a checksum mismatch leaves the old binary exactly where it was.
It follows a symlink to the real file, so `~/bin/dboss` updates what it points at, and it stops with a `sudo dboss update` hint rather than elevating itself when the binary directory is not writable.
The running daemon keeps the old binary until it restarts, so after an install `dboss update` prints what to run: `sudo systemctl restart dboss` when the systemd unit exists, a stop-and-start hint when a hand-run daemon answers on the control socket, and nothing when no dboss is running.
`--version <tag>` installs a named release instead of the latest.

The running daemon keeps the old binary in memory until it is restarted, which is why the restart is a separate step.

### Versions

The version lives in `.version`, stamped by `vstamp count --release` during `make release` from the number of commits in `main`: `b` and `c` are the last two digits and `a` is everything before them, so 81 commits is `0.8.1`:

```sh
$ dboss version
v0.8.1
```

The release tag carries the same `v0.8.1`, and `dboss update` compares it with older tags that carry the whole count (`v81`) through that count, so there is no separate major/minor/patch to maintain.
`make build` and `make assets` both inject it; a binary built straight from source with `go build` reports `dev`, and `dboss update` refuses to replace one without `--force`.

Releases are built and published by `make release` from a clean `main` with `vstamp` and an authenticated `gh`; it refuses uncommitted changes, since they would not ship in the tagged commit.
It stamps `.version`, amends it into `HEAD` (or commits it when `HEAD` is already pushed), tags `vX.Y.Z` and pushes `main` and the tag, then rebuilds `./bin/dboss` and one asset per platform plus `checksums.txt`, publishes them on that tag and removes every older release, so `latest` is always the newest build.
Building from source is still the option below and needs Go 1.25+.

## Build and run the demo

```sh
make build            # ./bin/dboss
make release          # from a clean main: stamp, tag and push the version, publish ./dist as the only GitHub release
make demo             # builds, then runs the host session on ./demo/dboss-server.yaml
```

The demo listens on `:80` and hosts four apps, and it needs no `sudo`.
Binding port 80 normally takes root or `CAP_NET_BIND_SERVICE`, but on a terminal a `proxy.listen` port the process may not bind moves to the first free port of `ports` instead of failing.
The startup banner names the address every app ended up on, so when the demo falls back the URLs below need that port, for example `http://bun.lvh.me:3101`.

* http://dboss.lvh.me - management console
* http://sinatra.lvh.me - Ruby app (`autostart: false`, wakes on first request; needs the Ruby from `./demo/apps/sinatra/mise.toml` and `bundle install`): a worker with a file log, events, custom dboss pages, `/raise` for the exception stream and `/boom` and `/slow` for the alerts
* http://bun.lvh.me - Bun app: two copies of `web` (`count: 2`), a second web process on http://admin.bun.lvh.me behind its own `password` (`demo`), static files, cron, a deploy hook, lifecycle steps, events and the AuthCog login at `/authcog`
* http://button.lvh.me - Bun app with `autostart: button`; it serves a start button and only its POST brings it up, so a crawler or favicon request never starts it (stop it in the console to see the page again); behind `auth` with a pubsub chat at `/chat`
* http://scratch.lvh.me - `deletable` throwaway app behind `basic_auth` (`demo` / `demo`) and `allow_ips`; destroy it to see the destroy step, `git checkout demo/apps/scratch` brings it back

The demo host file blocks common scanner targets for every app (`defaults.deny`: `*.php`, `*.asp`, `*.aspx`, `*.jsp`, `*.cgi`, `.git`, `.env*`, `*//*`, `/wp-admin/*`, `/wp-content/*`, `*/wp-includes/*`, `/cgi-bin/*`, `/phpmyadmin`), so `curl -i http://bun.lvh.me/wp-login.php` answers `403`.

`make demo-watch` rebuilds and restarts on source changes through `watchexec`.
`make seed` recreates the demo's SQLite databases and event store from scratch with dummy data - a week of requests and a day of logs per app, Parquet analytics events behind the bun app's 4-step `onboarding` funnel (filter the Events tab by `plan:` or `page:` tags), plus exception groups with per-minute counts on the first app, and audit rows, deny counters and daemon log lines in the host database - so a fresh console's Overview, Traffic, Logs, Exceptions, Events and Audit views are populated. Stop the running demo first; it deletes the databases it seeds (`go run ./internal/demo/seed --dir ./demo/.dboss/log`).
`make kill` stops the demo apps and clears the port range after a crash.

## Two config files

`dboss-server.yaml` describes a host that runs a directory of apps (default `./apps`); `dboss.yaml` describes one app and must have a `procfile`.
The name carries the role: a `dboss.yaml` without `procfile` or a `dboss-server.yaml` with one is refused, and a folder holding both is an error.
`dboss-server.local.yaml` and `dboss.local.yaml` next to their base win when they exist and are meant for server-only overrides (gitignored).
A folder without either file is also searched in its `config/` subfolder, so an app can keep `config/dboss.yaml`; relative paths still resolve against the app folder, and files in both places are an error.
Every command looks for the config as `-c path`, then `$DBOSS_CONFIG`, then `dboss-server.yaml` in the current folder, then `dboss.yaml` (one app run from its own folder).

Every host key has a sane default - `apps: ./apps`, `dir: ./.dboss`, `proxy.listen: ":80"`, `ports: [3100, 3990]`, the AuthCog realm, session lifetime and the daily maintenance time - so a host file only names what deviates. The config has no tuning knobs: timeouts, rotation sizes and check cadences are built in, and a key dboss dropped fails `dboss check` with its replacement. With no config file at all, `dboss start` runs the default host: `:80`, `./apps`, console off.

Host file (`./demo/dboss-server.yaml`):

```yaml
management:
  host: dboss.lvh.me
  admins:
    - you@example.com

ports: [3100, 3199]

tokens:
  github: $GITHUB_TOKEN   # outbound: dboss pulls private repos with it
  dboss: $DBOSS_TOKEN     # inbound admin token for /api; hook pings and /metrics take the webhook token derived from it (dboss token)
```

App file (`./demo/apps/bun/dboss.yaml`):

```yaml
procfile:
  web:
    command: ./start.sh
    host: [bun.lvh.me]
    health: /up
```

The proxy listens on `:80` by default and owns that port for every app; the demo uses the same address, so a hand-run session needs root or `CAP_NET_BIND_SERVICE`.
When it does not have either and stdout is a terminal, the proxy falls back to the first free port of `ports` instead of exiting, so developing against an app needs no sudo; under systemd stdout is a pipe and the bind failure is still fatal.
A dev session (`dboss start` in an app folder) never takes `:80` unless asked: it ignores `proxy.listen` and serves on the next free port, so the app opens as `http://myapp.lvh.me:3110`.
`dboss start --https` listens on `:80` and `:443` instead and fails when either is taken.
A procfile entry gets web traffic from `host` or `subdomain`, checked in that order:

* `host` - the full hostname, or a list, served as written.
* `subdomain` - else each label (or wildcard pattern) is prepended to the app's `domain`; `"@"` is the domain itself and `"*"` every subdomain, never the apex.
* neither - no web traffic, a background process.

```yaml
domain: myapp.com
procfile:
  web:
    command: bundle exec puma
    subdomain: "@"          # myapp.com; www.myapp.com redirects to it
  api:
    command: bin/api
    subdomain: api          # api.myapp.com
  admin:
    command: bin/admin
    host: admin.other.com   # as written, domain ignored
  worker: bin/jobs          # no web traffic
```

An app may have several web processes, each serving its own hostnames. `host` and `subdomain` on one entry is an error, and so is a `domain` no subdomain uses. In a dev session `domain` defaults to `lvh.me`, and an app that declares neither key binds its first process to `<app>.lvh.me`.

dboss pairs the apex with `www` itself.
With `"@"` and no `www` in a process's `subdomain`, `www` answers 301 to the apex; with `www` and no `"@"`, the apex answers 301 to `www`.
That target leads the process's hosts, so the health probe, the banner and links use it.
The redirect hostname is the weakest claim: another process or app that serves or covers it, through `host` or `subdomain` and `"*"` included, takes it, and it goes when its target is taken.
`["@", www]` serves both with no redirect, and `["@", "*"]` is the apex plus every subdomain, with `www` redirected to the apex.

A `host` beats a hostname derived from `subdomain`, in the same app or in another one: a landing app with `host: myapp.com` takes the bare domain from a tenant app with `subdomain: ["@", "*"]`, which keeps `*.myapp.com`.
Two `host` claims, or two `subdomain` claims, of one hostname are still an error (between apps, the one that sorts first wins and the other is refused), and so is a subdomain process left with no hostname or without its `canonical_host`.
A request goes to the most specific match, so `host: api.myapp.com` also beats `*.myapp.com`.
Every key that takes a list also accepts a single value, so `allow_ips: 10.0.0.0/8` equals `allow_ips: [10.0.0.0/8]`.
A leading `*.` in a host matches subdomains only; a leading `.` matches the bare domain and every subdomain, so `host: .myapp.com` covers `myapp.com` and `*.myapp.com`.
A trailing `.*` after one label matches that label on any domain: `host: [mail.myapp.com, "mail.*"]` also serves `mail.acme.com` and `mail.acme.co.uk` (not `mail.com`), for an app that customers point their own `mail.` hostname at.
It is the weakest pattern, so any other app's `*.acme.com` or `mail.acme.com` wins, and with `proxy.tls` every matching hostname may get a certificate on its first visit, so pair it with `proxy.cloudflare: true`.
The web process can also set `canonical_host` (one of its hosts); every other host answers 301 to it, so `www` never serves content.
`proxy.listen` and `management.host` are such lists: several listen addresses each get a listener with the same routing, and several console hostnames are all accepted.
A `$NAME` in a value is replaced with that variable from the daemon's environment at load time, so `url: $ALERT_WEBHOOK_URL` keeps a secret out of the file; only all-uppercase names expand, an unset name stays as written, and `procfile` and cron commands are never expanded because they are runtime shell lines.
Any key can carry a `_dev` or `_prod` suffix: a dev session - one app run from its own folder, `dboss s` where the config file has `procfile` - takes the `_dev` value and drops `_prod`, and every other session (a host, and every app under it) takes the `_prod` value and drops `_dev`, so one committed app file serves both.
A variant with no base key exists only in its session.

```yaml
procfile:
  web: bundle exec puma -e production
  web_dev: bundle exec puma -e development
env:
  API_URL: https://api.example.com
  API_URL_dev: http://lvh.me:4000
headers_prod:
  Strict-Transport-Security: max-age=31536000
```

The suffix works at every depth and inside free-form maps such as `procfile`, `env` and `headers`; the value replaces the base key outright, so a block override names the leaf key it changes (`alerts: {error_rate_dev: 0}`) rather than restating the block. A `<key>_dev` or `<key>_prod` is checked against the schema in both modes, so a typo is caught whichever session reads it.
A `_pr` suffix is a third profile, read only by a PR copy (see [PR copies](#pr-copies)): a copy applies `_pr`, then `_prod`, then the base key, and every normal load drops `_pr` keys.
Every app-level key can be set once under `defaults:` in the host file and repeated at the top level of an app file; the app value wins key by key.
`dboss config --keys [filter]` lists every key grouped by block, with a one-line description, its default and, when useful, an example; the same list is behind the Help button in the console's Configuration view.
`dboss config --reference` prints the long annotated reference, and `dboss config [app] -d` prints a resolved config with every default filled in.
`dboss start --https` adds HTTPS on `:443` to a dev session, so an app that needs a secure origin (secure cookies, service workers, OAuth callbacks) works locally, with certificates from a local certificate authority dboss keeps in your user config directory and shares across projects. Nothing is issued by Let's Encrypt and plain http keeps working. The first `--https` start on a terminal asks whether to trust that root (`[Y/n]`, it may ask for your password) and starts either way; `dboss trust` does the same at any time, adding it to the macOS login keychain or the Debian/Fedora store through `sudo`. Until it is trusted the banner says so and the browser warns.
`dboss init` prints a fully commented starter config, service or app, with every key shown with its default or an example; save it with `dboss init service > dboss-server.yaml` or `dboss init app > dboss.yaml`.

```
$ dboss config --keys tokens
Tokens  (dboss-server.yaml)
  tokens.github   outbound: personal access token a pull hook, a PR copy and dboss app add use for a private GitHub repo; consumed from the process environment only  e.g. $GITHUB_TOKEN
  tokens.dboss    inbound: every /api call presents it and it grants every action; /hooks pings and /metrics accept it too; unset refuses the API                           e.g. $DBOSS_TOKEN
  tokens.webhook  inbound: the token /hooks ping URLs carry and /metrics takes; empty derives it from tokens.dboss (dboss token prints it)                                  e.g. $DBOSS_WEBHOOK_TOKEN
```

## HTTPS

dboss serves HTTPS itself only when `proxy.tls.listen` is set; otherwise TLS ends at Cloudflare.

| Setup | Cloudflare SSL mode | Cloudflare to dboss |
| --- | --- | --- |
| `proxy.listen` only | Flexible | plain http on `:80`, HTTP/1.1 |
| `proxy.tls.listen` (Let's Encrypt) | Full (strict) | https on `:443`, HTTP/2 |
| `proxy.tls.listen` + `proxy.tls.certs` (Origin CA) | Full (strict) | https on `:443`, HTTP/2 |
| `proxy.tls.listen`, DNS-only records | none | visitors reach dboss directly |

With `proxy.tls.listen`, dboss obtains a Let's Encrypt certificate on demand for each hostname of the current apps and the console, caches it under `dir/state/acme` and renews it on its own.
Plain http redirects to https, except a request Cloudflare already received over https (Flexible), which is served.
Cloudflare only talks HTTP/2 to an origin over TLS, so the Flexible setup keeps that hop on HTTP/1.1; apps always receive HTTP/1.1 from dboss.

`proxy.tls.certs` adds certificate files that win over ACME for every hostname they cover, wildcards included.
It is meant for a Cloudflare Origin CA certificate: free, valid up to 15 years, and trusted by Cloudflare only.

1. In the Cloudflare dashboard, open SSL/TLS > Origin Server and create a certificate for `example.com, *.example.com` (one per zone).
2. Save the certificate and the private key on the box, next to the host config; keep the key out of git, since `dboss deploy sync` ships tracked files.
3. Point dboss at them and close the origin to everyone but Cloudflare:

```yaml
proxy:
  cloudflare: true
  tls:
    listen: ":443"
    certs:
      - { cert: certs/example.com.pem, key: certs/example.com.key }
```

4. Set the zone's SSL mode to Full (strict) and restart dboss.

Every hostname an Origin CA certificate covers must stay proxied (orange cloud): a visitor reaching it directly gets a certificate no browser trusts.
Hostnames no file covers still get Let's Encrypt certificates, so another zone or a DNS-only hostname keeps working.
Paths are relative to the config dir and the files are read at start, so a replaced certificate needs a daemon restart.
`dboss check` refuses a missing, mismatched or expired pair, and the startup log names the hostnames the files cover.

## Commands

`dboss start` (or `dboss s`) automatically removes a stale control socket when no service is listening, prints a warning, and continues startup.
In a dev session (an app folder) a start while the folder's session still answers hands over instead: it rescans, restarts the app through that session, prints its banner (the same addresses as on start) and exits, nonzero when the restart failed.
So `dboss start` can be repeated, by hand or by an agent harness, and always leaves the app restarted.
It starts a fresh session instead when `--https` differs from the running one or the rescan names a key only a new session applies.
That fresh start, like a start whose earlier session no longer answers, stops the earlier session of the same folder first: the session records its pid and process start time in `dboss.pid` next to the socket, and a new start sends it SIGTERM (SIGKILL after `stop_timeout` plus 10 seconds) and takes over, so a forgotten terminal or background run never blocks `dboss s`.
A host session never does that and refuses while another one answers, since it would fight the systemd service; an active socket without a matching pid file blocks a dev session too, and permission errors and non-socket files are left untouched.
It also stops every app process, cron job or hook a session killed without cleanup (kill -9, a crash) left running, recorded under `dir/state/children`, and starts fresh copies; `dboss kill` does the same when no daemon answers.

```
dboss <command> [options]
dboss help <command>

Host session
  start         run the host session in the foreground; Ctrl-C stops every app
  systemd       print the systemd unit for this config, or install and enable it
  kill          stop every app and terminate every listener left in ports
  login         print one-time console URLs that sign you in as cli@localhost

Apps
  add           clone a repository with a dboss.yaml into the apps folder and start it
  ls            list every service (app/process) with state, port, URL, uptime, last activity and memory
  run           start an app; rescans first when it is not known yet
  stop          stop an app and keep it stopped until run or the next request
  restart       stop and start an app on the same ports
  destroy       stop and permanently remove an app with deletable: true
  status        full detail for one app: processes, restarts, resources, request rates
  logs          print or follow the process logs of an app
  events        count, list and query the analytics events an app writes to log/*.json.log
  maintenance   answer every request with the maintenance page while the app keeps running
  cron          list an app's scheduled jobs, or run one now
  hooks         list an app's deploy hooks with their ping URL, or run one
  deploy        push an app to a box: sync over ssh, or git pull through the deploy hook
  exec          run a one-off command in the app's environment
  audit         list operator actions: start, stop, restart, destroy, hook runs and config writes

Config
  init          print a fully commented starter config for a service or an app
  config        print a config file, the resolved config, the key reference, or saved revisions
  check         validate the config and every app without starting anything
  pages         list the pages dboss serves and which file renders each, or write them out to edit
  doctor        preflight a box: tools, writable dirs, valid config and a clear port range
  rescan        re-read dboss-server.yaml, the apps directory and every app dboss.yaml
  ports         show the live port table, one fixed port per process slot
  password      print a bcrypt hash for basic_auth
  token         print the webhook token hook pings and /metrics present
  sshkey        list the local SSH public keys, or create a new key

Binary
  version       print the dboss version
  update        download and install the latest dboss release
```

`dboss start` always runs in the foreground; systemd is the daemonizer and `dboss systemd --install` writes and enables the unit.
Every other command talks to the running host over its control socket and accepts `--json`.
Inside an app folder the app argument defaults to that app.

On a terminal, `dboss start` opens with the dboss version and one row per process, then starts the apps:

```
dboss v113 - host /Users/me/dboss:
bun/web       http://bun.lvh.me
button/web    http://button.lvh.me
sinatra/web   http://sinatra.lvh.me
sinatra/job   worker
dboss/console http://127.0.0.1:3100/login?token=...  signed in for an hour
```

`dboss start -w` waits for ENTER after the banner instead, so the console and each URL can be opened before any app starts; a page requested meanwhile gets the waiting page, which reloads itself until the apps are up.
A start without a terminal on stdin never waits.

Each row is keyed by the same colored `app/proc |` prefix that process logs under, so the address and the output that follows it line up:

```
sinatra/web | == Sinatra (v4.1.1) has taken the stage on 3101
sinatra/job | tick
```

Inside an app folder there is only one app, so the key drops to the process name:

```
$ cd ~/apps/sinatra && dboss s
dboss v113 - dev session for sinatra:
web     | http://sinatra.lvh.me:3110
job     | worker
console | http://127.0.0.1:3101  open on this machine
dboss   | press r to restart sinatra, Ctrl-C to stop
web     | == Sinatra (v4.1.1) has taken the stage on 3107
job     | tick
```

Once the app runs, pressing `r` in that terminal restarts it without asking.
It is the same audited restart as `dboss app restart`, so a web process rolls with no downtime.
Typed keys are not echoed while a dev session runs, and Ctrl-C still stops it.

A web process shows the address to open (its `canonical_host`, else its first hostname), a worker says `worker`, and an app in maintenance says so.

Dev sessions in several app folders run side by side.
Each one claims the next free ports for its console, processes and proxy from a per-user registry in the user config directory, so no two sessions share a port and none clears another's listeners.
A folder gets the same ports back on its next start while they are free, so its URLs stay put; its own record is `.dboss/state/ports.json`.
A dev start only clears what an earlier run of the same folder left on those ports, and `dboss kill` inside the folder clears only them.
The first row is the console: a hand-run session prints its plain loopback address, since a request from this machine needs no sign-in.
`dboss login` is only for the systemd service and remote operators, and prints a single-use link that lasts 3 minutes.
Under systemd none of this appears and no link is minted: the banner, like the output echo and the privileged-port fallback, only happens when stdout is a terminal.

A hand-run session also warns once when the runtime folder would be committed:

```
dboss: .dboss holds this host's state, logs and secrets and is not gitignored
       add it: echo .dboss/ >> /Users/me/apps/myapp/.gitignore
```

`dir` defaults to `.dboss` in the config directory and holds `state/`, `log/` and the control socket: the request and log databases, the generated pubsub secrets and the certificate cache.
The check only runs when that directory has a `.gitignore` of its own, and it asks `git check-ignore`, so a rule in a parent directory, in `.git/info/exclude` or in your global excludes counts.
A host whose `dir` lives outside the checkout never sees it.

### Startup and the running list

On start the host clears every listener in `ports`, then starts the apps listed in `dir/state/running.json` that have `autostart: true` (the default).
That file is written on every `dboss app start` and `dboss app stop`, so an app you stopped stays stopped across restarts.
When the file does not exist yet, which is the case on a first start, every discovered app with `autostart: true` is started.
An app with `autostart: false` stays down across host restarts until `dboss app start`, the console, or the first proxied request starts it.
An app with `autostart: button` also stays down, but a request answers a page with a start button and only its POST starts the app, so a crawler or a favicon request never does.
A stopped app is also started by the first proxied request, which gets the `starting` page; it reloads every 5 seconds until the app answers.

## Logs

Every app has one SQLite database at `dir/log/<app>/dboss.sqlite` with these tables:
`requests` (one row per proxied request, written by the proxy), `logs` (one row per log line,
written by the ingestion module), `exceptions` and `exception_logs` (the aggregated exception
stream, see **Exceptions** below) and `tail_offsets` (how far the file tailer has read).
`logs` carries `ts`, `source`, `process`, `stream`, `level`, `message`, `request_id` and `raw`,
and an FTS5 index over `message` and `raw` backs the text search.
`requests` carries `request_id` (the `CF-Ray` when Cloudflare sent one, so a request from the Cloudflare dashboard can be found by pasting its Ray ID into the search) and `country` (the two-character `CF-IPCountry`, empty without it).

Each row belongs to a channel and the console's **Logs** viewer selects one:

* `REQUEST` - the proxy's request rows.
* `STDOUT` - the stdout/stderr of each app process, sealed and parsed by the ingestion module.
* `dboss` - dboss's own daemon log, mirrored into the reserved `dir/log/_dboss` database and
  offered as **Host (dboss)** in the app picker.
* one channel per `*.log` file the app writes under `<app dir>/log`, tailed by byte offset. A `*.exceptions.log` file is the exception stream instead (see
  **Exceptions** below), so it has its own tab rather than a log channel.

Once more than 1m of an app log file (plain, `.exceptions.log` or `.json.log`) is stored, dboss cuts that head off the file in place, so the file stays about 1m instead of growing for the life of the app.
The file is never renamed or recreated: the app keeps writing through its open handle, and on Linux `fallocate(FALLOC_FL_COLLAPSE_RANGE)` removes the head under the same inode lock the app's appends take, so no line is lost.
The app must open its log files for appending, which every logger does; a shell `>` redirect does not.
This needs ext4 or xfs; on another filesystem dboss leaves the file as it is and warns once, and on macOS files are never cut.
A crash between saving the offset and the cut re-reads the cut bytes, so a few rows can repeat, but none are skipped.
An app with `log_retention: 0` is not ingested, so its files are never touched.

`REQUEST` rows and app log files are kept for `log_retention` (default `336h`, two weeks);
`STDOUT` and the dboss daemon log for `stdout_retention` (default `3h`). Both are deleted by the
daily prune; `log_retention: 0` disables the store for the app.
`max_db_size` (default `100m`, `0` no cap) bounds each app database by size on top of retention: every 7 hours a database whose rows use more than the cap loses the oldest two days of request, log and exception minute rows, counted from its oldest row, and again until it fits.
An app that logs more than the cap within two days keeps only what came after the cut.
Exception summaries, the audit and the blocked counters are never trimmed.
The freed pages are reused by later inserts, so the file stops growing, and the next `VACUUM` shrinks it once enough of it is free.
Set it in host `defaults:` for every app or at an app's top level; the host value also caps the reserved `_dboss` database and databases left by removed apps.
The prune runs daily at `maintenance_at` (default `04:10`) and is followed by the `max_db_size` trim and SQLite `VACUUM` on every app database and the host database to reclaim the freed space, including databases left behind by apps removed from the config.
The same trim and `VACUUM` also run every 7 hours between the daily runs.
`VACUUM` rewrites the whole file, so it only runs on a database where at least 16m and a quarter of the file are free pages.
Each pass then truncates the database's write-ahead log (`dboss.sqlite-wal`), so a burst of writes or a vacuum never leaves a large WAL behind.
Process log files rotate at 10m and keep five rotated files.
The supervisor owns the process log file: every 5 seconds it
seals the current segment into `<process>.log.<unix>.sealed` and opens a fresh one, then the
ingestion module parses the sealed segment, commits its rows to the database and only then deletes the file, so a transient database error cannot lose lines.
A segment whose commit failed stays on disk and is picked up again by the next pass.
A JSON line is read for `level`, `message` and `request_id`; any other line keeps its text and a
keyword guess for the level.

One row is one record, not one physical line:

* A line that starts with a space or a tab belongs to the line above it, so a stack trace or an indented dump is a single row.
* A Rails `Started GET "/path" ...` line opens a request row that runs to its `Completed <status>` line; a `5xx` status makes the row `error`, a `4xx` makes it `warn`.
* A leading `[<request id>]` tag (Rails `config.log_tags = [:request_id]`) fills `request_id` and is removed from the message. dboss sends the id as `X-Request-ID`, the same one stored on the `REQUEST` row. Lines only join a row with the same id, so concurrent requests split into more rows instead of mixing.
* Blank lines are dropped and ANSI colors are stripped from the message; the expanded row still shows the lines as written in `raw`.
* A row is capped at 1000 lines or 256 KiB. Its level comes from its first line.

A record that is still being written is not cut: while a log was written to in the last 2 seconds its last open row waits for the next pass.
`dboss app logs` prints each process's newest stdout rows from the store followed by the lines not ingested yet, `dboss app logs -f` tails the live file, and `dboss app logs --search q [--level l] [--channel c] [-n rows]` queries the same store the viewer uses and prints matching rows.

Each app has its own page, `#/app?app=<name>&tab=<tab>`, opened from the app name or the **Logs**, **Traffic** and **Exceptions** buttons on its card on the Overview.
It shows the same card, then the **Logs**, **Traffic**, **Exceptions**, **Events** and **Audit** tabs.
The **Logs** tab filters the app's channels by time range, level or HTTP method/status and free text, highlights matches, expands a row to its raw fields and exports the current query as text.
The tab and its filters live in the hash query, so a view can be bookmarked, shared or reached with Back; switching tabs starts the new tab from a clean query.
dboss's own daemon log is at the bottom of the **Sys** page.

## Exceptions

A `.exceptions.log` file under an app's `log/` folder is an exception stream, not a plain log
channel. The Lux `web_common` plugin's `ExceptionWriter` writes it, one compact JSON object per
line, but any producer may append the same shape:

```json
{"uid":"<sha256>","dump":"<full message>","message":"boom","user":"ana@example.com","ip":"203.0.113.7","tags":["checkout"],"description":"Confirming an order","method":"POST","url":"https://shop.example.com/checkout","headers":{"User-Agent":"Mozilla/5.0 ...","Referer":"https://shop.example.com/cart"},"ts":"2026-09-26T10:00:30.123Z"}
```

* `uid` (required, nonempty) is the fingerprint that groups occurrences; `message` is required. `dump`, `user`, `ip`, `tags`, `description`, `method`, `url` and `headers` (an object of string values) are optional and type-checked; `ts` is RFC3339 UTC and falls back to the time dboss reads the line. A malformed line becomes a `warn` row on the file's channel, like an event.
* The Lux writer fills `user` with the signed-in user's email and `method`, `url` and a fixed set of browser headers (never `Cookie` or `Authorization`) from the current request.
* dboss tails the file every 5 seconds by byte offset, keeps a trailing partial line for the next pass, and cuts the stored head off the file like any app log file.

Two tables hold the stream:

* `exceptions` - one row per `uid`: the first nonempty `dump`, `first_at`/`last_at`, the total `count`, `is_resolved` and `is_ignored`. Summaries and dumps are never pruned.
* `exception_logs` - one row per `uid` per UTC minute: `count`, the `message`/`tags`/`description` and the request (`method`, `url`, `headers` as a JSON object) of the first occurrence in that minute, and the distinct `users` and `ips` seen (each a JSON array, capped at 5). Later occurrences only raise the count and add new users/IPs, so a thousand lines in one minute are a single row.

Timestamps are UTC Unix milliseconds. `log_retention` prunes old `exception_logs` minute rows;
`log_retention: 0` stops ingesting the stream. `dboss check` is not affected; the tables are
created on first write.

The app page's **Exceptions** tab (`#/app?app=<name>&tab=exceptions&range=`) lists the app's groups for
the last hour, 24 hours, 7 days or 30 days, newest first. Clicking a group shows its full dump
the most recent request with its headers, and the last 50 minute rows (counts, request, users, IPs). **Resolve** sets `is_resolved` (audited); the next
occurrence clears it. **Ignore** sets `is_resolved` and `is_ignored`, and a later occurrence leaves
both set. **Reopen** clears both, and **Unignore** clears only `is_ignored`. Listing is read-only
and writes no audit row.
The app card's **Exceptions** button, and the tab on the app page, turn red with the count of
unresolved groups while any remain.

## Events

An app records analytics by appending one JSON object per line to `log/<ns>.json.log` under its folder.
The file name is the namespace: `log/checkout.json.log` is `checkout`, `log/billing/invoice.json.log` is `billing.invoice`.
Every other `*.log` stays a plain log in the SQLite store, so structured application logs (lograge and the like) must not use the `.json.log` suffix.

```json
{"msg": "Checkout completed", "tags": ["beta", "plan:pro"],
 "data": {"event": "checkout_completed", "user_id": "u_42", "tenant_id": "s_7", "value": 49.9, "coupon": "X"}}
```

* `event` is required. A line without one, or one that is not JSON, becomes a `warn` row in the app's log viewer, on the file's channel, with the reason.
* `event`, `ts` (RFC3339 or unix milliseconds, default the time dboss reads the line), `user_id`, `anon_id`, `tenant_id`, `request_id` and `value` move out of `data` (or the top level) into their own columns. What is left of `data` is kept as JSON.
* `msg` is cut to 255 characters. `tags` is one list for labels (`beta`) and key:value pairs (`plan:pro`); up to 32 are kept, trimmed, deduplicated and sorted.
* dboss adds `country` from the proxy's request row of `request_id`, and an `eid` from the line's position in the file.

dboss tails these files like any app log (every 5 seconds, by byte offset, never deleting them) and writes each batch as Parquet under `dir/log/<app>/events/ns=<ns>/date=<YYYY-MM-DD>/`, one directory per namespace and UTC day.
Every process gets that directory as `DBOSS_EVENTS_DIR`.
At `maintenance_at` each closed day is compacted into one file, deduplicated by `eid` (a batch re-read after a crash) and sorted by tenant, event and time, and three small indexes are written next to it: daily counts (`_daily`), tag facets (`_facets`) and the keys found in `data` (`_keys`).
`events.retention` (default `365d`) removes raw days; the indexes stay, so counts and facets outlive the events.
`events.retention: 0` stops ingesting events and keeps what is stored.

**Filters** are one line, used by the console, `dboss app events --filter`, funnel steps and saved views:

```
checkout_completed plan:pro -#internal value>10 data.items>=3 user=u_42 since=7d "timeout"
```

A bare word is the event name (`checkout,signup` for either, `checkout_*` for a prefix); `plan:pro` a tag pair and `plan:` any value of the key; `#beta` a label; `user=`, `anon=`, `tenant=`, `ns=`, `country=` and `req=` the fixed columns; `value>10` the value; `data.key=v` or `data.n>=3` a key left in `data`; `"text"` a search in `msg`; `since=7d`, `from=2026-09-01` and `to=2026-09-30` the time range.
Terms are ANDed and a leading `-` negates one.
Counts, facets and the latest events are read straight from the files; a filter on nothing but events, namespaces and time is answered from the indexes.

**Views and funnels** are named filters and ordered steps, declared in the app's `dboss.yaml` or saved from the console; a `dboss.yaml` entry wins over a console one with the same name.

```yaml
events:
  retention: 90d
  views:
    pro_checkouts: "checkout_completed plan:pro"
  funnels:
    checkout:
      by: user              # user, anon or tenant
      window: 7d            # from the actor's first step
      breakdown: plan       # optional: a field, data.<key> or a tag key
      steps:
        - {name: Pricing, filter: "page_view page:pricing"}
        - {name: Started, filter: "checkout_started"}
        - {name: Paid, filter: "checkout_completed value>0"}
```

A funnel counts the actors that reach each step in order within the window, with the share of the first and the previous step and the median time between steps.
Funnels and SQL run in the `duckdb` CLI, which dboss starts per query with the app's events directory as the only place it may read (`allowed_directories`, external access off, configuration locked), a 30 second timeout and at most 500 rows back; every SQL run is an audited action.
The views are `events`, `events_daily`, `facets`, `data_keys`, every saved view, and `funnel_<name>` for every funnel.
dboss keeps the same statements in `events/views.sql`, so the app or a `duckdb` shell reads the same thing:

```ruby
db = DuckDB::Database.open.connect
db.query(File.read(File.join(ENV["DBOSS_EVENTS_DIR"], "views.sql")))
db.query("SELECT event, count(*) FROM events WHERE date >= current_date - 7 GROUP BY ALL")
```

The Parquet files are written once and replaced whole, so any number of readers can open them next to dboss without a lock.

```
dboss app events [app] [--filter f] [--since 7d]    counts per namespace and event
dboss app events [app] --tail 20                    the newest events
dboss app events [app] --facets plan                values of a tag key; # labels, tags the keys, data. the data keys
dboss app events [app] --sql "SELECT ..."           DuckDB SQL over the views
dboss app events views [app]                        saved views and funnels, the files and views.sql
dboss app events funnel [app] checkout --since 30d  run a funnel
```

## Temporary files

An app's `./tmp` is where caches, uploads, sockets and pids pile up, and nothing ever comes back
for them.
Once a day, and once when the daemon starts, dboss deletes the files under `<app dir>/tmp` that
were last modified longer than `tmp_clean` ago (default `7d`), then the sub-directories the
deletion left empty and the ones that were already empty and as old.
The `tmp` directory itself always stays, an app without one is skipped, and a `tmp` that is a
symlink to a shared directory is followed.

```yaml
tmp_clean: 30d              # or a plain duration: 72h
tmp_clean: false            # never touch ./tmp; 0 means the same
```

The key is valid under host `defaults:` and at an app's top level, like the other runtime keys.
Age is the file's mtime, so anything a long-running process wrote once and still uses is cleaned
like the rest; set `tmp_clean: false` for an app that keeps something there for longer.

## Disk usage

Every app is measured once when the daemon starts and once a day after that: its own directory
plus `dir/log/<app>`, the process logs and the SQLite log store dboss writes for it.
The console card shows the total next to the memory stat, with the split and the measurement time
in its tooltip; clicking the value measures that app again on the spot, which is what to do after
a cleanup rather than waiting for the next pass.
`/metrics` carries the same numbers as `dboss_app_disk_bytes{app,part="app"|"logs"}` plus
`dboss_app_disk_measured_timestamp_seconds`, and an app that has not been measured yet is left out
of both instead of being published as zero.

A walk of an app tree is far too slow for a page load, so the value is always the cached one.
It is apparent size, what `du --apparent-size` prints: two hard links to one file count twice.
A `tmp` or `uploads` symlink out of the app counts as the link, so a shared directory is never
billed to two apps.
In a single-app session `dir/log` sits inside the app folder; the log store is still counted once,
and the rest of `.dboss` (state, config history, certificates) lands in the app half.

## Scheduled jobs

An app declares one-shot commands the daemon runs on a schedule, independent of whether the app itself is running:

```yaml
cron:
  cleanup:
    schedule: every 6h          # or "0 7 * * 1-5"
    command: bundle exec rake cleanup
    timeout: 30m                # optional; a run over it is killed
    overlap: false              # optional; false skips a run while the previous one goes
```

`schedule` is either `every <n><s|m|h|d>` or a standard five-field cron expression.
Jobs run in the app folder with the app environment, log to their own `cron-<job>` channel in the log store, and do not count as activity for idle stop.
A stopped or idle app still fires its jobs, and there is no catch-up after a daemon restart.
`dboss app cron [app]` lists jobs, next run and last result; `dboss app cron run [app] <job>` starts one now; the console card has a **Run** button.

## Adding an app from git

A repository that carries its own `dboss.yaml` (or `config/dboss.yaml`) is a complete app, so a host can install it from its URL: **Add app** on the console's overview, or

```
dboss app add https://github.com/acme/shop [--name shop] [--branch main] [--host shop.box.example.com]
```

The URL may be `https://host/owner/repo`, `ssh://...`, `git@host:owner/repo` or the GitHub shorthand `owner/repo`, which becomes `https://github.com/owner/repo.git`.
A private GitHub repository over https is cloned with `tokens.github`; the credential helper only answers for `https://github.com`, so a remote on another host never sees the token.
An ssh remote uses the service user's own key and never prompts: an unknown host key is accepted once, a missing key fails.
Local paths and other schemes are refused.

The name defaults to the repository name (lowercased, other characters become `-`) and must be a new folder under `apps`; to update an app that is already there, deploy to it.
Without `--branch` the remote's default branch is cloned.
`--host` serves the app on that host instead of the hosts in its `dboss.yaml`: the checkout's file is copied to `dboss.local.yaml` next to it with `host` set on the single web process (and its `subdomain`, `canonical_host` and the app `domain` dropped), so the repository's own domain never goes live on this box.
It needs exactly one web process.

dboss clones, validates the file against the host `defaults`, refuses a host another app already claims the same way (both `host`, or both `subdomain`; a rescan would otherwise hand it to whichever app sorts first), lets a `host` take a hostname a running app only derives from its `subdomain`, rescans and starts the app, so its `lifecycle.create` step runs.
When anything fails after the clone, the folder is removed again and the reason is shown; the action is audited as `add` with the URL.
Secrets are not in the repository: put `.env` or `dboss.local.yaml` in the folder and restart when the first start needs them.
Over the API, `add` also takes `env`, an object of string values that dboss writes to the checkout's `.env.local` (mode 0600) before the first start, where it outranks `.env` and the config `env`.
The file is added to the clone's `.git/info/exclude`, so it is never committed or stashed, the audit row lists the names only, and a repository that commits its own `.env.local` is refused.
The clone has a remote, so it gets the automatic `deploy` hook and `dboss deploy git` updates the app from then on.

## Deploying

Two commands, both run inside the app folder on your machine:

```
dboss deploy sync deploy@box.example.com:/srv/dboss/apps/myapp
dboss deploy git https://dboss.example.com        # token from --token or $DBOSS_TOKEN
```

`sync` ships exactly the files git tracks (`git ls-files`), with their working-tree content, uncommitted edits included.
Untracked and ignored files never leave your machine: `.env`, `.env.local`, `dboss.local.yaml` and scratch files stay local, and a file the box needs is placed there on purpose.
Untracked files that are not ignored are counted in one `skipped N untracked files` line, so a missing `git add` is visible.
rsync (`--files-from`) copies the changed files, then `dboss deploy apply` runs on the box over ssh: it removes the files an earlier sync shipped and this one no longer does, records the list in `.dboss-sync` in the app folder, rescans so a changed `dboss.yaml` applies, and restarts the app.
Files that only exist on the box (logs, uploads, `.env.local`, `dboss.local.yaml`) are never touched, and the first sync removes nothing.
rsync's own `--delete` is not used on purpose: openrsync, the macOS default, removes gitignored files on the receiver with it.
`-n` shows what would be copied and removed without restarting; the app name is the remote folder name unless `--app` says otherwise.
It needs `git`, `rsync` and `ssh` locally, and `rsync` plus `dboss` on the ssh user's `PATH` on the box; ssh in as the service user.

`git` needs no ssh.
It posts to the app's `deploy` hook (automatic for a Git checkout with a remote, else `hooks: {deploy: true}`, see below) with the token from `--token` or `$DBOSS_TOKEN` (the webhook token or `tokens.dboss`) as a bearer token, then polls `GET /hooks/<app>/deploy` until the pull and the restart are done, and prints the hook's output.
A failed pull prints git's answer and exits with its code; an app without the hook gets the line to add.

### The app's server

`server` in `dboss.yaml` names the box the app deploys to, so `dboss deploy sync` needs no target:

```yaml
server: deb1                          # deb1:/srv/dboss/apps/<folder name>
# server: deploy@deb1:/opt/apps/shop  # a full target, taken as written
```

A bare ssh destination (a `~/.ssh/config` alias, host or `user@host`) means `/srv/dboss/apps/<app folder name>` on that box, the layout `install.sh --server` creates.
Only your machine reads the key; the box ignores it.
An explicit target on the command line still wins.

### Building the release here

An app whose release is not its git tree (compiled assets, vendored gems, a binary) names the build and the folder it produces:

```yaml
deploy:
  build: bin/build && bin/pack tmp/release   # runs in the app folder first; a failure stops the sync
  dir: tmp/release                            # ships every file in here instead of git ls-files
```

Both keys are read on your machine only.
`dir` must sit inside the app folder, and a top-level `.env`, `.env.*`, `dboss.local.yaml` or `dboss-server.local.yaml` in it is refused, since those belong to the box.
Apply works as for a git sync: it removes only what an earlier sync shipped, and files that only exist on the box stay.

### DNS on Cloudflare

`dboss cf dns` points every hostname the app answers at its server:

```
export CLOUDFLARE_API_TOKEN=...   # Zone:Read + DNS:Edit on the app's zones
dboss cf dns                      # show each name's current and wanted record
dboss cf dns --set                # create the missing records, update the ones that differ
```

The hostnames come from the shipped `dboss.yaml`, read the way the box reads it: `host`, or `subdomain` and `domain`, the www/apex redirect included.
A hostname is one record, `*.x` a wildcard record, and `.x` both `x` and `*.x`; `mail.*` and IP literals are skipped with a warning.
The address is the box's public IP, asked over ssh with `dboss deploy ip` (the address the console's Sys tab shows), or `--ip` to skip asking.
An IPv4 address makes `A` records, an IPv6 one `AAAA`.
Records are proxied unless `--dns-only`, for a hostname visitors should reach directly; a proxied hostname on a box with `proxy.tls` needs SSL mode Full (strict), see [HTTPS](#https).
Records are only ever created or updated in place, never deleted.
A second record of the same type at a name is a conflict to resolve in Cloudflare, a CNAME is only replaced with `--force`, and records of other types (MX, TXT) are left alone.
A name with a conflict, or in no zone the token can read, is reported and skipped while the rest are set, and `--set` then exits non-zero.

### Host config in a repository

`dboss deploy sync` also ships a host folder, so every box's `dboss-server.yaml` can live in one private repository on your machine, one folder per ssh host:

```
~/dev/servers/deb1/dboss-server.yaml
cd ~/dev/servers/deb1
dboss deploy pull      # once: copy the box's live host file here
dboss deploy sync -n   # what would change
dboss deploy sync      # ship it, validate it on the box, rescan
```

In a host folder the target defaults to `<folder name>:/srv/dboss`, so the folder name is the ssh destination and the user comes from `~/.ssh/config`; pass `user@host:/path` to override it.
The sync ships the tracked files of the folder and refuses one without a tracked `dboss-server.yaml` or with files inside the host's `apps` or runtime `dir`, which belong to the box.
On the box, `dboss deploy apply` validates the shipped `dboss-server.yaml` before anything is removed (an invalid file leaves the daemon on its running config), then rescans: app-level keys and `defaults` apply at once, and changed host keys are listed as restart required (`sudo systemctl restart dboss`).
It never restarts the daemon, since that takes every app down.

`dboss-server.local.yaml` replaces `dboss-server.yaml` entirely, so while the box has one nothing a sync ships applies; every host sync warns about it and lists the keys where the two differ.
Keep secrets in the repository's `dboss-server.yaml` and the repository private.
The console's PostgreSQL selection and config form write the local file, so fold such a change into the repository and remove the local file on the box.
`pull` copies the live file (the local one when the box has it) into `./dboss-server.yaml` with mode 0600, and refuses to overwrite a local file that differs unless `--force`.

## Deploy hooks

An app can declare one-shot commands a signed HTTP ping triggers, so a Git host webhook can start a deploy without any shell access:

```yaml
hooks:
  deploy:
    command: git -C .. pull --ff-only
    timeout: 10m
    restart: true      # restart the app when the command exits 0
    overlap: false      # skip a ping while the previous run is still going
```

A hook can also be written as the bare boolean `deploy: true`, shorthand for `git pull --ff-only` in the app folder plus `restart: true`; `git` must be on the service user's `PATH`, and a non-fast-forward update or a dirty tree fails the hook without restarting. `dboss app hooks [app]` shows the resolved command.
A Git checkout with a remote gets `deploy: true` automatically when the app file declares no `deploy` hook.
A declared `deploy` hook replaces it, including one with `disabled: true`.
A folder without `.git`, such as one shipped by `dboss deploy sync`, gets no automatic hook.

`branch: main` in the app file pins the app's own checkout (a folder holding its own `.git`) to that branch.
Every start outside a dev session first checks it: on any other branch or a detached HEAD, dboss runs `git stash push --include-untracked` (ignored files such as `.env` stay) and `git checkout main`, logged in the `lifecycle-branch` channel.
A failed stash or checkout fails the start.
After a switch dboss rescans, so the rest of the start runs that branch's `dboss.yaml`.
The pull hook, the console's **Update** and `dboss deploy sync` refuse a checkout on any other branch.

For a private repo, set `tokens.github` (a PAT) in the host file; write `$GITHUB_TOKEN` to keep it out of the file. dboss hands it to the pull through the environment only, via a credential helper (git 2.31+), so it never lands in argv, the repo's config or the app's processes; with no token the pull stays anonymous.

The ping URL is `https://<management.host>/hooks/<app>/<hook>`. Every ping presents the webhook token: `tokens.webhook` from the host file, or, when it is empty, a token derived from `tokens.dboss` with HMAC-SHA256 that cannot be turned back into it. `dboss token` prints it and the ping URLs `dboss app hooks` shows carry it, so a Git host never holds the admin token; `tokens.dboss` itself is accepted too.
The derived token is only as strong as `tokens.dboss`: anyone holding it can test guesses of the admin token offline, so make `tokens.dboss` random (`openssl rand -hex 32`), never a word or a short phrase.
Set `tokens.webhook` explicitly to rotate the webhook token on its own; rotating `tokens.dboss` rotates a derived one with it. Paste it into the sender: `?token=<token>` in the URL, `Authorization: Bearer`, `X-Gitlab-Token` (GitLab's Secret token field), or a GitHub `X-Hub-Signature-256` HMAC over the raw body (GitHub's Secret field). Without the token every ping answers `401`. A wrong token makes the next check from that client address wait 3s, stacking up to 30s, after which pings answer `429` at once; a sender with the right token never waits. `X-GitHub-Event: ping` (sent when the webhook is created) is acknowledged without running anything.

`dboss app hooks [app]` lists hooks with their last result and the ready-made ping URL; `dboss app hooks run [app] <hook>` starts one now. To change the token, edit it and run `dboss rescan`; the old URLs stop working. Hooks run in the app folder with the app environment, log to a `hook-<name>` channel, and leave the app alone unless `restart: true`.

`GET /hooks/<app>/<hook>` with the same token answers the hook's last result, whether it is `running` or `restarting` the app, and the tail of its last output; `dboss deploy git` polls it.

`dboss app exec [app] <command> [args...]` runs a one-off command in the same environment and prints its combined output. Options come before the command, so the command's own flags pass through; `--timeout` (default 1m) kills it, and its exit code becomes dboss's exit code.

## Lifecycle steps

An app can name the commands dboss runs at three points of its life, so it sets up and cleans up what it owns, such as its database:

```yaml
lifecycle:
  create: bin/setup-db              # once, before the first start
  start:                            # before every start; processes wait for it
    command: bundle exec rake db:migrate
    timeout: 10m                    # default 3m
  destroy: bin/drop-db              # after dboss app destroy stops the app
```

Each step runs in the app folder with the cron and hook environment (no `PORT`) and logs to a `lifecycle-<step>` channel.

* `create` runs inside the first start, before `start`. The app is recorded in `dir/state/created.json` only when it exits 0, so a failure retries on the next start, and destroy clears the record. An app that already existed runs it once on its next start, so write it to be idempotent.
* `start` runs on every start and restart, including a wake by the proxy. The app stays `starting` meanwhile and its processes spawn only after a clean exit. A process restarted after a crash does not rerun it.
* A failed or timed-out `create` or `start` leaves the app `crashed` with the step's output in the error log and sends the `crash` event. Stopping the app kills a step still running.
* `destroy` runs after `dboss app destroy` has stopped and detached the app, before its folder is removed. It is cleanup: a failure is logged and sends `hook-failed`, and the destroy still completes.
* An app with `db.pg` gets its database between its `branch` step and `create`, so `create`, `start` and `destroy` already see `DATABASE_URL` (see [A database per app](#a-database-per-app)).

## PR copies

A PR copy is a short-lived second instance of an app, built from one pull request or one commit, so every open PR gets its own URL on the box that already runs the app.
A Git host webhook creates, updates and removes it with no runner and no SSH deploy script.

An app opts in with `hooks: {pr: true}` in its own file, which enables the webhook `POST https://<management.host>/hooks/<app>/pr`.
It is signed like every hook (webhook token, `tokens.dboss`, or a GitHub HMAC) and takes no options; a mapping is an error, and it is not a command hook.
A host file that still has `hooks:` fails to load ("was removed from the host file"): move it to `hooks: {pr: true}` in the app and the `_pr` keys below.

`_pr` is a third profile suffix next to `_dev` and `_prod`.
A copy reads its commit's own `dboss.yaml` with `_prod` applied and then `_pr` on top, so `_pr` beats `_prod` beats the base key; every other load drops `_pr` keys.
Like the others, a `_pr` key replaces the base value outright, so a block override names the leaf key.
`$PR_REF` is the only variable: the PR number (`12`) or `c` plus the first 8 hex digits of the commit (`c1a2b3c4d`).
It is expanded in every string value of the copy's file, commands included.

```yaml
domain: example.com
hooks: {pr: true}
procfile:
  web:
    command: ./start.sh
    subdomain: shop
    subdomain_pr: pr-$PR_REF   # pr-12.example.com
idle_stop_pr: 30m
backup_pr: false
db:
  pg: shop
  pg_pr: shop_pr_$PR_REF       # one database per copy
lifecycle:
  destroy: bin/drop-cache $PR_REF
```

The ref is 1-6 digits for a PR number, or 7-40 hex digits for a commit; the length alone decides.
A PR head is read with `git ls-remote <remote> refs/pull/<n>/head`, falling back to `refs/merge-requests/<n>/head` for GitLab, so a fork PR needs no fork URL.
A short hash is resolved by a blobless fetch of every branch and PR ref followed by `rev-parse`; an unknown or ambiguous hash is an error.
The remote is the parent checkout's tracking remote, else `origin`, and `tokens.github` authenticates GitHub over https.

The copy is the folder `dboss_pr_<parent>_<label>` in the apps root, such as `dboss_pr_shop_12` or `dboss_pr_shop_c1a2b3c4d`.
`dboss app add` and the console refuse that prefix, and discovery sorts copies after every other app so a copy never takes a real app's host.

* `pr-deploy` fetches that one commit (depth 1) into a fresh repository on the local branch `pr-<label>`, renders the commit's `dboss.yaml` as above and writes it as a full `dboss.local.yaml` (excluded in `.git/info/exclude`) with `hooks`, `server`, `deploy` and `branch` dropped and `deletable: true` set. It waits for the start.
* A copy has no pull hook. When it exists at another commit, or with `--force`, it is deleted (its `destroy` step runs) and created again; at the same commit it is only started. A new commit therefore runs `destroy` and then `create`, and the URL is down in between. Keep data across pushes by not dropping the database in `destroy`: `db.pg` reuses the database it owns.
* A host that a live app already serves is refused before the rescan, and a failed create removes the folder.
* The parent's server-only files (`.env`, `.env.local`, `dboss.local.yaml`) are not copied; a copy runs only committed files plus its rendered `dboss.local.yaml`.
* `pr-close` stops the copy, runs its `destroy` step and removes the folder; a missing copy is no error. Destroying a deletable parent destroys its copies first.
* Both actions run through `ops` and are audited as `pr-deploy` and `pr-close` on the parent, naming the copy, the result and the commit.

```sh
dboss app pr deploy 12 --app shop        # or a commit hash; --force recreates at the same commit
dboss app pr close 12 --app shop
dboss app pr ls                          # every copy, or --app shop
ssh server dboss app pr deploy 12 --app shop   # from a laptop
```

`--app` defaults to the app of the current folder; `ls` without it lists all copies, each with its parent, ref, commit, state, URLs and a link to the PR (`/pull/N` or `/commit/sha` on GitHub, `/-/merge_requests/N` or `/-/commit/sha` on GitLab).
The API takes the same actions with `Authorization: Bearer $DBOSS_TOKEN`:

```sh
curl -fsS -X POST https://dboss.example/api/pr-deploy -H "Authorization: Bearer $DBOSS_TOKEN" -d '{"app":"shop","ref":"12"}'
```

`/api/pr-close` and `/api/pr-list` work the same way.

The webhook takes a GitHub `pull_request` body (`action`, `number`) or the query params `action` and `ref`.
`closed` runs `pr-close`; `opened`, `reopened`, `synchronize`, `ready_for_review` or no action runs `pr-deploy`; any other action is answered 200 and ignored.
It answers 202 and works in the background, and a GitHub `ping` is acknowledged.

```sh
curl -fsS -X POST "https://dboss.example/hooks/shop/pr?token=$DBOSS_TOKEN&action=synchronize&ref=12"
```

In the console a copy's card shows a "PR #12 of shop" or "commit 1a2b3c4d of shop" badge that links to the parent, and the overview lists copies right after their parent.
The copy is a normal app otherwise, so the request log, metrics and `dboss app ls` all see it.

## PubSub channels

A web process can serve a pub/sub hub on its hosts. Set `pubsub` and dboss answers the path instead of forwarding, so subscribers connect even while the app is stopped and realtime traffic never wakes it. `pubsub: true` uses `/socketio`, `pubsub: /path` sets a custom prefix, and a mapping sets the full options:

```yaml
procfile:
  web:
    command: ./start.sh
    host: [myapp.com]
    pubsub: true            # or /socketio, or a mapping
    # pubsub:
    #   path: /socketio
    #   secret: $PUBSUB_SECRET   # bearer for HTTP publish; empty generates one per web process under dir/state
    #   replay: 10               # messages kept per channel and replayed to a late subscriber
    #   max_clients: 500         # subscriber cap per hub; 0 means unlimited
    #   max_message_size: 64k    # largest publish body; 0 means unlimited
    #   client_events: true      # a WebSocket client may publish to its own channel
    #   test: false              # serve the browser self-test at <path>/_test
```

`pubsub` lives on a web process, because the hub is served on that process's hosts. An app with several web processes may run one hub per process, each with its own path, secret and channels.

**Subscribe.** A `GET <path>/<channel>` upgrades to a WebSocket, or streams SSE when the request carries no `Upgrade` header. Messages are `{"event","data","ts"}`; the last `replay` are replayed to a subscriber that joins late, oldest first. A slow subscriber is dropped rather than blocking the publisher.

The bundled client, served at `GET <path>/client.js`, needs no dependency and picks WebSocket with an SSE fallback. It derives the path from the directory it was served from, so `Pubsub.connect()` needs no arguments:

```html
<script src="/socketio/client.js"></script>
<script>
  const chat = Pubsub.connect().channel('chat');
  chat.on('message', (envelope) => console.log(envelope.event, envelope.data));
  chat.on('open', () => chat.send('typing', { user: 'a' })); // WebSocket only
  chat.on('close', () => {});
  chat.on('error', (err) => {});
</script>
```

**Publish.** A `POST <path>/<channel>` with the app's secret publishes to every subscriber. A body shaped like `{"event","data"}` is sent as written; any other body becomes the data of a `message` event:

```bash
curl -X POST https://myapp.example.com/socketio/chat \
  -H "Authorization: Bearer $PUBSUB_SECRET" \
  -H "Content-Type: application/json" \
  -d '{"event":"message","data":{"text":"hello"}}'
```

The secret is accepted as `?token=`, `Authorization: Bearer` or `X-Pubsub-Token`, and satisfies a publish even when the app sets `basic_auth`. With no `secret` in the config, dboss generates a 64-character one per web process under `dir/state/pubsub-secrets.json` on first use; `dboss app pubsub` prints it, and `dboss app pubsub rotate [app]` replaces it.

**Self-test.** With `test: true`, `GET <path>/_test` serves a page that opens a WebSocket and an SSE connection and reports PASS or FAIL in the browser.

`dboss app pubsub [app]` lists channels and subscriber counts, `dboss app pubsub secret [app] [--process name]` prints the credential and example URLs, `dboss app pubsub publish [app] <channel> [--event name] [--data json|-] [--process name]` sends a message through the control socket, and `dboss app pubsub help` prints the integration guide. Name `--process` only when the app runs several hubs. The console's **PubSub** tab (when any web process sets `pubsub`) shows the same and can publish a test message. Channels are one path segment; `client.js`, `_test` and `_selftest` are reserved. Metrics are `dboss_pubsub_clients`, `dboss_pubsub_channels` and `dboss_pubsub_messages_total`, each labeled by app.

## Vibe: an AI harness on the app

A web process with `vibe: true` gets an AI panel docked on the left of every page it serves.
The panel holds a chat that edits the app, and Restart, Commit, Push and **AI handover**, right next to the live page.
The same tools are served over MCP, so Claude Code, Codex, Cursor or a web chat connector can work on the app too, and what they do shows up live in the chat.

```yaml
deepseek_api_key: $DEEPSEEK_API_KEY   # the built-in chat; or under host defaults: for every app
password: $SHOP_PASSWORD              # the app's gate is the harness's too
procfile:
  web:
    command: ./start.sh
    host: [staging.shop.example.com]
    vibe: true
```

dboss adds one `<script>` tag before `</head>` of every HTML page a browser navigates to; frames, fragments, compressed and non-200 answers pass untouched, and the app's CSP is dropped on the pages that carry the tag.
The app stays the top-level page, so its redirects and sign-ins work as usual; the panel is a same-origin frame under `/_dboss_/vibe`, so the app's CSS and scripts never meet it.
It can be resized and collapsed, and remembers both.
The harness has no gate of its own: whoever passes the app's `password`, `basic_auth` or `auth` gets it.
Outside a dev session one of those gates is required, because the tools run commands on the box; put `vibe` on a dedicated checkout when the app serves real users.

* **Chat** - DeepSeek with a fixed tool set; it reads and edits files, runs commands, restarts the app, reads logs and exceptions and checks pages with `http_get`. A turn stops after 40 tool steps or 5 minutes; one chat per web process lives under `dir/state/<app>/`. Without `deepseek_api_key` the chat is off and everything else works.
* **Changes** - the uncommitted files with their line counts and diffs, and the commits Push would send with theirs.
* **Reset** - throws away every uncommitted change by stashing it, untracked files included and ignored ones never, so `git stash pop` brings it back.
* **Commit** and **Push** - commit everything (the message can be written from the diff) and push to the upstream with `tokens.github`; a pinned `branch` refuses any other. Push and Reset are never agent tools.
* **AI handover** - copies a prompt with the MCP URL, the app's state and the rules, ready to paste into any agent.

The tools are `app_info`, `list_files`, `read_file`, `search`, `write_file`, `edit_file`, `run`, `restart`, `logs`, `exceptions`, `http_get`, `git_status` and `commit`.
Paths stay inside the app folder and never reach `.git` or dboss's runtime folder; every write, command, restart, commit, push and reset leaves an audit row (`vibe:<app>/<process>` from the harness, `mcp:<app>/<process>` from MCP).
MCP is Streamable HTTP at `/_dboss_/vibe/mcp/<token>`; the token sits in the path so clients that cannot set headers connect too, and **Rotate token** in the handover dialog locks out every earlier prompt:

```bash
claude mcp add --transport http shop https://staging.shop.example.com/_dboss_/vibe/mcp/<token>
```

Commit, push and reset are also actions of their own (`git-commit`, `git-push`, `git-reset`) on the HTTP API and the control socket.
Git actions need the app folder to be the root of its own repository, so an app inside a larger checkout never commits or stashes another project's files.
The demo's `vibe` app (`./demo/apps/vibe`, a one-page site that makes itself a repository on its first start) serves it at `http://vibe.lvh.me` behind the password `vibe`.

## Health and metrics

The management host also serves three endpoints:

* `GET /healthz` - `200 ok` while the daemon is up.
* `GET /readyz` - `200` only while every `autostart` app serves (running, or asleep and woken by the next request), else `503` with the apps that are not ready.
* `GET /metrics` - Prometheus text: build info, per-app up/state/uptime/memory/CPU, per-app disk usage by part with the time it was measured, per-process restarts and memory, request rates per window, request duration quantiles (p50/p95/p99 over the last hour), and the last exit of each cron job and hook.

`healthz` and `readyz` are open so an uptime checker or load balancer can reach them. `metrics` requires the webhook token (`dboss token`, or `tokens.dboss`) as `Authorization: Bearer <token>`, so a scrape config never holds the admin token, and answers `404` when no token is set. All three answer on the management host only.

Each app also answers on its own hosts at the built-in `/.well-known/dboss/health`: `200 {"app","state"}` while a visitor would be served, `503` otherwise. An app stopped by `idle_stop` (or `dboss app stop`) still answers `200` with `"state":"stopped"`, because the next request wakes it, so a Cloudflare Health Check or Load Balancer never flags a sleeping app. Draining, maintenance, starting, crashed and a stopped `autostart: button` app answer `503`. It runs before basic auth and never wakes a stopped app, so a Cloudflare health check or uptime monitor can probe the app domain directly. The path is fixed; the readiness path dboss probes on the app is the web process's `health`.

The supervisor also watches each web process for its whole lifetime: the `health` path declared on the web procfile entry (e.g. `/up`, or omitted for a TCP connect) gates startup readiness within `health_timeout`, polled every 500ms, because that decides how long a visitor who woke the app waits on the starting page. Once the process answers, the same check keeps running at the slower `liveness_interval` (default `10s`, and `5m` in a hand-run session, where a developer watching one app does not need it polled every ten seconds and every poll lands in their own request log), so a healthy app is not asked twice a second for its whole life; after `unhealthy_threshold` consecutive failures (default `3`) the process is killed and the normal restart policy, backoff (1s doubling up to 60s) and `max_restarts` apply. Set `unhealthy_threshold: 0` for startup-only readiness. Background workers are not polled.

`dboss doctor` preflights a box before a first start or a deploy: it checks that `lsof` is on `PATH`, that `dir` and its `state` and `log` folders are writable, that the config and every app load, and whether anything still listens in `ports` (a warning, since a start clears it).
It also names any listener in that range bound to a public address (`*:3101`, `0.0.0.0`, a LAN IP) rather than `127.0.0.1`.
An app binds its own port - dboss injects `PORT` and never an interface - and the proxy always dials `127.0.0.1`, so a public bind is a second door into the app that answers without `basic_auth`, `allow_ips`, the `auth` sign-in gate or the `X-Dboss-User` strip.
Bind loopback in the procfile (`puma -b tcp://127.0.0.1:$PORT`, `gunicorn -b 127.0.0.1:$PORT`, `next start -H 127.0.0.1`) or firewall the range.

## HTTP API

The management host serves every action the CLI runs over the control socket as one `POST /api/<action>`, for scripts, CI and agents.

* `GET /api` - the guide, for people and agents alike. A browser (Firefox, Chrome, Edge, Safari) gets it as a rendered page; curl, scripts and agents get the markdown, and `?format=md` forces it. It opens with every GET endpoint on the host as a relative link (`/api`, `/api/openapi.json`, `/healthz`, `/readyz`, `/metrics`, hook status), then covers how to connect, the answer shape, the error codes and every action with its params. It is generated from the action catalog (`./internal/ops/spec.go`), so it never lags the code.
* `GET /api/openapi.json` - the same catalog as OpenAPI 3.1. Import it into Swagger UI, Postman, Insomnia, Bruno or Hoppscotch, or generate a client from it.
* `POST /api/<action>` - runs one action. Send `tokens.dboss` as `Authorization: Bearer <token>` (the webhook token is refused here) and the action's params as a JSON object (no params: an empty body or `{}`).

```sh
curl -s -X POST https://dboss.example.com/api/ls -H "Authorization: Bearer $DBOSS_TOKEN"
curl -s -X POST https://dboss.example.com/api/restart -H "Authorization: Bearer $DBOSS_TOKEN" -d '{"app": "shop"}'
```

Every action is `POST`, reads included; only the guide and the export are `GET`, and both are open.
A success is HTTP `200` `{"ok": true, "data": ...}`, with `data` null when the action returns nothing.
A failure is `{"ok": false, "error": {"code": "...", "message": "..."}}`: HTTP `400` with `api_disabled` (no `tokens.dboss`), `unauthorized`, `rate_limited` (too many wrong tokens from this address, with `Retry-After`), `unknown_action`, `invalid_request` (an unknown param, a missing required one or a wrong type) or `failed` (the action refused: an unknown app, a state, a missing confirmation), and HTTP `500` with `internal` when dboss itself failed (a database, git or disk error).
Audited actions write their audit row with the actor `api`.
Without `tokens.dboss` the API refuses every call.
The token grants everything the CLI can do, `exec` and `destroy` included, so treat it like root on the box.

## Notifications

A host can post runtime events to one operator webhook:

```yaml
notify:
  url: $ALERT_WEBHOOK_URL   # Slack, Discord and ntfy URLs get their own payload, anything else JSON
  events: [crash, restart-loop, health-timeout, wake-failed, hook-failed, cron-failed, deploy, config-changed, backup-failed, error-rate, slow, oom, disk-low]
  headers: {}
```

`crash` is an app entering the crashed state, `restart-loop` a process failing again after a restart, `health-timeout` the readiness check giving up or the web process failing its liveness checks, `wake-failed` a request that could not start a stopped app, `hook-failed` a deploy hook that exited non-zero, `cron-failed` a cron job that exited non-zero, timed out or could not start, `deploy` a `restart: true` hook that succeeded and rolled the app, `config-changed` a config write that changed a host key and needs a restart, `backup-failed` a PostgreSQL dump, or its S3 upload, that failed, `error-rate` an app answering with too many 5xx, `slow` an app whose p95 latency crossed its limit (both from the app's `alerts:` block, checked once a minute over the last 5 minutes once there are 20 requests, default `error_rate: 10` percent and `slow_p95` off), `oom` a process the kernel OOM killer stopped at its `memory_max` (cgroup backend only), and `disk-low` a filesystem holding the config or the runtime folder filled past `disk_alert` percent (default 90, `0` off, checked once a minute). Sends are queued and best-effort, so a slow or dead endpoint never blocks the supervisor, and one event for one app is posted at most once every 5 minutes. The delivered/failed/dropped counts are exported as `dboss_notifications_total`. `url: ""` (the default) disables notifications.

## PostgreSQL

When a PostgreSQL server is reachable, the console gains a **PostgreSQL** tab, apps can ask for a database of their own, and the daemon backs databases up on a daily run.

The server is one host-level block:

```yaml
postgres:
  dsn: $DATABASE_URL            # empty auto-detects the local socket, then 127.0.0.1:5432
  backups:
    myapp_production: week      # keep 7 days; month keeps 30
    reports: month
```

`postgres: false` turns the whole feature off.

The connection resolves in order: `postgres.dsn` when set, then a unix socket (`/var/run/postgresql`, then `/tmp` for Postgres.app), then `127.0.0.1:5432`, with the libpq `PG*` environment merged in. A daemon started with `sudo` runs as `root`, whose matching Postgres role does not exist, so detection impersonates the invoking `SUDO_USER`; set `postgres.dsn` explicitly when the service user has no matching role. The tab shows the server version, uptime, connection count, cache hit ratio, WAL LSN, replication state, live activity including the longest query and lock waits, and every database with its size, owner and last backup.

### A database per app

```yaml
# app dboss.yaml
db:
  pg: shop                      # lowercase letters, digits and _
```

On every start, after the `branch` step and before `create`, dboss makes sure the server has a login role and a database named `shop`, owned by that role, then logs in once as the role and disconnects. The app's processes, cron jobs, hooks, lifecycle steps and `dboss app exec` all get `DATABASE_URL`, `PGHOST`, `PGPORT`, `PGDATABASE`, `PGUSER` and `PGPASSWORD`; they win over `.env` and `env`.

* The password is generated once, kept in `dir/state/pg-roles.json` and sent to the server only as a SCRAM hash, so it never appears in a statement the server may log.
* A server dboss reaches through a Unix socket is handed to the app as `127.0.0.1` on the same port, so the password login works with the stock `pg_hba.conf` (which only lets a socket login in as the OS user of the same name).
* dboss marks the role and the database with the comment `dboss:<app>`. A name another app holds fails the start (`db.pg shop: role shop belongs to app other`). A role dboss did not create is refused until you hand it over with `COMMENT ON ROLE shop IS 'dboss:shop'`, and dboss then resets its password; a database it did not create is adopted when the role of the same name owns it.
* When the role's password differs from the one this box keeps, as after moving the app from another box on a shared server, dboss resets it.
* A missing server, a refused login or any other failure crashes the start with the reason, before `create` runs.
* `postgres.dsn` needs a superuser or a role with `CREATEROLE CREATEDB`; a new database is closed to every other role (`REVOKE CONNECT ... FROM PUBLIC`).
* Changing `db.pg` on a running app restarts it instead of rolling it, so the new database is set up first.

### Backups

Backups are per-database logical dumps (`pg_dump --format=plain`) zipped as `pg_backup/<database>/BACKUP_<timestamp>.zip` next to the apps. One run happens each day at 04:00 local time and dumps every app's `db.pg` database whose `backup` is on, plus every database in `postgres.backups`. Scheduled dumps older than the database's rotation window (7 days for `week`, 30 for `month`) are pruned from disk and the catalog, while a manual **Back up now** is kept. The catalog lives at `dir/state/pg-backups.json`.

How an app's database is backed up is the `backup` block. Like every app key it sits under `defaults:` for every app and is overridden key by key in an app file, down to a single key of `s3`:

```yaml
# dboss-server.yaml
defaults:
  backup:
    rotation: week
    s3:
      endpoint: https://fsn1.your-objectstorage.com
      region: fsn1
      bucket: rudex-backups
      prefix: rudex
      access_key: $S3_ACCESS_KEY
      secret_key: $S3_SECRET_KEY

# app dboss.yaml
backup:
  rotation: month               # the rest is inherited

# a PR copy skips backups
backup_pr: false
```

* With a bucket set, every dump is uploaded once it lands on the box, as `<prefix>/<week|month|manual>/<hostname>/<database>/BACKUP_<timestamp>.zip`, with a path-style request signed with AWS Signature Version 4 (AWS, Hetzner Object Storage, MinIO and R2 take it). A bucket needs `endpoint`, `access_key` and `secret_key`; an empty `region` signs for `us-east-1`.
* dboss only ever uploads, so a key that may only write objects is enough, and a box that is taken over cannot delete its own history. Expire old copies with one bucket lifecycle rule per rotation folder (`week/` after 8 days, `month/` after 31).
* A failed upload keeps the dump on the box, is recorded on the dump and posts `backup-failed`. One upload is one request, so a dump over 5 GB cannot be uploaded to S3.
* Databases in `postgres.backups` take their rotation from that list and the bucket from the host's `defaults.backup`, which also receives a manual dump of a database no app claims.
* Keep `secret_key` out of the repository: `$NAME` from the daemon environment, `dboss-server.local.yaml`, or the app's `dboss.local.yaml` for an app's own bucket. It never leaves the daemon as JSON.

Every recorded dump has **Download**, which serves the stored zip as it is. Where it was uploaded, or why the upload failed, is on the dump's record (`remote`, `remote_error` in `dboss pg backups --json`).

The console writes the `postgres.backups` selection to `dboss-server.local.yaml` (the host override is created from the base when missing) and hot-reloads the daemon, so no restart is needed. A plain edit on disk applies on the next config save or `dboss rescan`. The selection in the tab lists those host databases; an app's own database is backed up through its `backup` block. The per-database panel also has **Drop database**, which needs the database name typed as confirmation.

dboss has no restore: load a dump with `psql` on the box (`unzip -p BACKUP_<timestamp>.zip | psql <database>`).

On the box this feature needs `pg_dump` on the service user's `PATH`, and a role that can read every selected database (`pg_read_all_data` or ownership). The CLI mirrors the tab:

```bash
dboss pg                      # server summary and databases
dboss pg backups              # recorded dumps
dboss pg backup [database]    # dump one or every selected database
dboss pg delete <backup-id>   # remove one recorded dump
dboss pg drop <database> --confirm <database>
```

The metrics endpoint exports `dboss_pg_up`, `dboss_pg_database_size_bytes`, `dboss_pg_backup_last_success_timestamp_seconds` and `dboss_pg_backup_count`.

## Containers

dboss runs plain processes, and a container is one more command in the procfile.
Put `docker compose up` or `docker run` in a procfile entry and dboss starts, stops and restarts it like any other service, with its output in the same log store.

```yaml
procfile:
  web:
    command: docker compose up
    host: [shop.example.com]
```

* Publish the web container on the port dboss hands out, bound to loopback: `ports: ["127.0.0.1:${PORT}:3000"]` in the compose file, or `docker run -p 127.0.0.1:$PORT:3000 ...`. `PORT` is in the command's environment, so compose interpolates it.
* Stop signals go to the whole process group, so `docker compose up` receives `stop_signal` and stops its containers; a detached `docker compose up -d` would exit at once and leave them running outside dboss.
* A container dboss does not run keeps its ports outside `ports`: on start dboss clears every listener in the range and before each spawn frees the app's fixed port.
* Memory and CPU include the containers: a container never runs inside the `docker` process dboss started, so every 10 seconds dboss asks Docker (`docker ps`, `docker inspect`, `docker stats`) and adds each running container to its process.
  A container publishing a process's `PORT` belongs to that process; a container whose compose project folder or a bind mount (`-v ./data:/data`) is inside the app folder belongs to the app's one process that runs the `docker` CLI (directly or from a script), or to the app total when there are several.
  `memory_max` and `cpu_max` do not reach containers; set limits in the compose file.

## Sandbox

`sandbox: true` confines every command dboss runs for an app: its procfile processes, cron jobs, hooks, lifecycle steps and `dboss app exec`.
It needs Linux 6.12+ (Landlock ABI 6) with unprivileged user namespaces, and nothing else: no root, no container runtime, no extra package.

```yaml
sandbox:
  write: [./storage]             # besides ./tmp and ./log
  deny: [./config/master.key]    # hidden even inside the app folder
  sockets: [/run/postgresql]     # the database's Unix socket
  connect: [443]                 # outbound HTTPS, on any host
processes:
  worker:
    sandbox:
      connect: [443, 6379]       # the worker also reaches Redis
```

With nothing else allowed, a sandboxed app may:

* read its own folder, the system (`/usr`, `/etc`, `/proc`, `/sys`, the random devices) and the toolchains on its `PATH` - the install prefix above each `bin` folder, so a mise toolchain works without opening the home folder,
* write `./tmp` and `./log` (created when missing) and a private, empty `/tmp`, `/var/tmp` and `/dev/shm` of its own,
* listen on its `PORT`,
* connect to no TCP port at all.

It never sees the dboss runtime folder (control socket, state, logs), its own `dboss.yaml` and `dboss.local.yaml` (basic_auth, passwords, tokens), the other apps in the apps folder or the Unix sockets under `/run`.
It cannot read another process's environment or memory, signal a process outside its sandbox, or reach an abstract Unix socket.
Its own environment (`.env`, `env`) stays its own, as for any process; inside the sandbox nothing else can read it, and it can read nothing else.

The keys of the block allow more, one path or port at a time:

* `read` and `write` add paths, relative to the app folder; a missing `write` path is created as a folder.
* `deny` hides a path even inside an allowed folder, and wins over every allow: a denied file cannot be opened, a denied folder is empty and closed.
* `sockets` names the Unix sockets the app may reach, or the folders holding them; every other socket under `/run` is hidden, the database's included.
* `bind` adds TCP ports to listen on besides `PORT`. A sandboxed process holds no capability on the host, so a port below 1024 needs `sysctl -w net.ipv4.ip_unprivileged_port_start=<port>` (kept in `/etc/sysctl.d`); the process refuses to start until then and `dboss doctor` names the port.
* `connect` lists the TCP ports the app may dial, on any host. UDP is not filtered, so DNS keeps working. An app with `db.pg` may always dial its database's port.

Like every process key it can be set under `defaults:` for every app, at the top level of an app file and under `processes.<name>`.
A list replaces the inherited one, `sandbox: true` turns it on with nothing extra, writing the block turns it on unless it says `enabled: false`, and `sandbox: false` turns it off for an app or a process.

How it works: dboss starts each command through its own binary (`dboss sandbox-exec`, the running version) in a new user and mount namespace that maps only the service user.
The launcher covers `/run`, the apps folder and the private folders with empty tmpfs mounts, binds back the app folder and every allowed path, covers each denied path and the dboss runtime folder, applies a Landlock ruleset for the paths and TCP ports (plus the signal and abstract-socket scopes), installs a seccomp filter that refuses MPTCP, SCTP, SMC and io_uring sockets (Landlock checks TCP sockets only, and those reach TCP ports around it), drops its capabilities and execs the command.
Everything the command starts inherits all of it, and Landlock forbids undoing the mounts.

* A host that cannot sandbox (another OS, an older kernel, user namespaces restricted, as Ubuntu's AppArmor does by default) refuses to start a sandboxed process, so an app that asked for one never runs without it. A dev session warns and runs it unconfined.
* `dboss doctor` checks the machine and every sandboxed bind port; the console's app card shows a **Sandbox** badge while a process runs in it, and `dboss app status --json` reports `"sandbox": true` per process.
* `dboss app exec` runs in the sandbox too, which makes it the quickest way to try one: `dboss app exec shop cat ../other/.env` fails. To step outside, use a shell on the box.
* `DBOSS_SOCKET` and `DBOSS_EVENTS_DIR` are not set inside it, since both point into the hidden runtime folder; publish to PubSub over HTTP with the hub's secret instead.
* dboss's own commands, the `branch` checkout and the `deploy: true` pull, run outside it, because they rewrite the checkout.
* Only Linux amd64 and arm64 are supported; a 32-bit system call from inside the sandbox kills the process.

## Access control

`basic_auth` puts HTTP basic auth in front of the whole app, static files included.
It maps a user to a plain password or a bcrypt hash printed by `dboss password`; set it under `defaults:` in the host file to protect every app on a staging box with one block.
`password` is the lighter gate: one shared password, plain or a bcrypt hash, asked on a dboss page (the `password` page, replaceable like the others) instead of the browser's basic-auth dialog.
The right password sets a signed, host-only cookie lasting `session_ttl`, changing the password signs everyone out, and a request that does not accept `text/html` gets `401`.
Password checks from one client IP are spaced 3 seconds apart, across every app and kept in memory only; parallel guesses queue, and past 30 seconds of queue the check answers `429` at once.
Both keys are app keys, and a web procfile entry may set its own `basic_auth` or `password` to replace the app's for that web process only; an empty value (`basic_auth: {}`, `password: ""`) turns the gate off there.
`allow_ips` limits the app to a list of CIDRs (address ranges such as `10.0.0.0/8`), matched against the client address.
`deny` refuses paths with `403` before the app is contacted: `*.php` matches any path ending in `.php`, `*text*` any path containing `text` (`*//*` refuses every double slash, `*/wp-includes/*` that folder at any depth), `/admin/*` the path and everything under it, a plain `/path` is exact, and a bare path segment matches anywhere in the path (`.env*` as a prefix covers `/.env`, `/.env.local` and `/api/.env.prod`; `.git` is exact and covers `/.git/config` and `/repo/.git/HEAD`), all case-insensitive.
Each blocked path is counted once in the reserved host database (`log/_dboss/dboss.sqlite`, table `blocked`: `path`, `count`), aggregated across apps and over time, and never written to the app's request log, so scanners stay out of Traffic and Logs.
The Sys page has a **Blocked requests** button that opens the `#/blocked` page, listing those paths with their request count and share of the total (`GET /ui/log/blocked`).
A connection from Cloudflare's published ranges (built in) or the box itself takes its client address from `CF-Connecting-IP`, which nobody else can set there; any other connection uses its own address, so a host with some DNS-only hostnames sees real visitors on both paths.
When every hostname goes through Cloudflare, set `proxy.cloudflare: true` in the host file so only those ranges and the box itself may connect, and the origin cannot be reached around Cloudflare.

```yaml
basic_auth:
  alice: "$2a$10$..."   # dboss password
  bob: secret           # plain password
allow_ips:
  - 10.0.0.0/8
deny:
  - "*.php"
  - /admin/*
  - /server-status
  - .env*               # any path segment starting with .env
```

```yaml
procfile:
  web:
    command: ./start.sh
    host: [myapp.com]            # open
  admin:
    command: ./start.sh
    host: [admin.myapp.com]
    password: $ADMIN_PASSWORD     # only admin asks, on a dboss page
```

`rate_limit` caps requests per client IP over a sliding window, counting only requests that match both `methods` and `paths` (an empty list is a wildcard for that dimension); anything else is untouched. Over the cap the proxy answers `429` with `Retry-After`, and a browser GET gets the `rate_limited` page.

```yaml
rate_limit:
  requests: 30             # per client IP over window; 0 (the default) disables it
  window: 60s              # 1s to 24h
  paths: ["/api/*"]        # deny-style patterns; empty means every path
  methods: [POST]          # empty means every method
```

This is a second layer, not a replacement for Cloudflare, which still owns volumetric DDoS at the edge; it covers path- and method-scoped caps the edge cannot express. Counters live in the proxy process, so a multi-`count` web process shares one limit. Valid at the app top level and under host `defaults:`.

`auth` puts an AuthCog sign-in in front of the app, the way Cloudflare Access does, for people instead of shared passwords.

```yaml
auth: [ana@example.com, "*@example.com"]   # empty leaves the app open
session_ttl: 7d                             # also under defaults:, where it covers the console
```

A visitor without a session is sent to AuthCog (`authcog_realm` in the host file), returns to `/.well-known/dboss/auth` and gets a signed, host-only cookie; `/.well-known/dboss/logout` signs out.
Only the listed emails and `*@domain` patterns get in (`"*"` admits any AuthCog account), and the list is checked on every request, so removing an entry ends that session on the next `dboss rescan`.
The app receives the signed-in email as `X-Dboss-User`; dboss strips that header from every inbound request, so the app can trust it.
A request that does not accept `text/html` gets `401` instead of a redirect.
`basic_auth`, `password` and `auth` are independent: when more than one is set, all must pass.

`authcog` is the app-level login service: dboss runs the whole AuthCog round trip so the app needs no AuthCog code of its own.

```yaml
authcog: true   # or a path; true captures /authcog, which must match the realm's redirect_path
```

The app links to the path. dboss mints the challenge, sends the browser to `https://<authcog_realm>/d:<host>[/p:<port>][/s:http]` (the port only when it is not the scheme's default, the scheme only when the request was not https; it is read from TLS or the edge's `X-Forwarded-Proto`), and on the `?callback=` return exchanges the one-time hash server-side. It then forwards one request to the app's own route at that path with the profile in `X-Dboss-User` (`{"email","name","avatar","provider"}`). The app reads what it needs and creates its own session; dboss keeps no session. `X-Dboss-User` is removed from every inbound request, so only dboss can set it, and it is set only on that post-login request. Any AuthCog account is admitted, and logout is the app's job. `authcog` is independent of `auth`: its login path is never gated by `auth`.

Each request walks the stages in this order: canonical redirect, `allow_ips`, `deny`, health endpoint, `rate_limit`, `authcog` login, `auth` sign-in, `basic_auth`, `password`, maintenance, static files, body buffer, then wake or forward.

* A request with no or wrong credentials gets `401` at the auth stage and never reaches the wake stage, so a crawler or scanner cannot start a protected sleeping app. The first request with valid credentials wakes it.
* With no `basic_auth` or `password` any request wakes a stopped app, except an `autostart: button` app, which only its start button's POST wakes.
* The health endpoint answers before auth, so a Cloudflare health check works on a protected app. It never wakes the app.
* A pubsub publisher presenting the app's publish secret passes without the basic-auth credentials or a sign-in session.
* The same holds for `auth`: no session means no wake, the health endpoint stays open, and static files are protected.

## Static files

Each app serves one folder straight from disk, at the same URL, for GET and HEAD, without waking the app (`static`, relative to the app folder).
It defaults to `./public`, so a `public/foo/bar.png` answers `/foo/bar.png` with nothing declared.
Set `static: /path` for another directory or `static: false` to disable it for the app.
Only the common asset types in `static_extensions` are served: css, js, mjs, map, json, txt, xml, ico, images, fonts, mp4, webm, mp3, pdf, wasm and webmanifest.
A missing file, a directory, or a file with any other extension (an `.html` page, a dotfile, no extension) is a normal request to the app, so a route always wins over a stray file.
A missing `public` folder simply turns static serving off; `static_extensions: []` serves any regular file.
Paths under `static_immutable` (default `/assets/`) are cached as immutable for a year, everything else for an hour.

## Error pages

Every page dboss answers with itself is built in and can be replaced, the server error page included:

| Page | Status | Served when |
|---|---|---|
| `starting` | 503 | the app is waking up; it reloads every 5 seconds |
| `waiting` | 503 | a hand-run `dboss start` still waits for ENTER; it reloads every 5 seconds |
| `stopped` | 503 | an `autostart: button` app is stopped; it carries the start button |
| `crashed` | 503 | the app hit its restart limit |
| `maintenance` | 503 | `dboss app maintenance <app> on` |
| `error` | 502/5xx | the app is unreachable, or answers 5xx (see below) |
| `forbidden` | 403 | `allow_ips` turns the visitor away |
| `blocked` | 403 | the `deny` list covers the path |
| `rate_limited` | 429 | a client exceeds `rate_limit` |
| `password` | 401 | the web process has a `password`; it carries the password form |
| `signed_out` | 200 | after `/.well-known/dboss/logout` |
| `404` | 404 | a host no app owns (host only) |
| `login` | 401 | the console without a session (host only) |

For each page dboss reads, on every request, the first of `<name>.html` in the app's `pages` folder (default `./public/error_pages`), `template.html` there, the same two in the host's `pages` folder, and the built-in template. One `template.html` therefore covers every page. A page fills `{{status}}`, `{{title}}`, `{{message}}`, `{{action}}` (the start button or sign-in link dboss builds), `{{app}}` and `{{dboss_logo}}` (the dboss mark, served at `/.well-known/dboss/logo.svg` on every host) and leaves any other `{{...}}` alone.

```sh
dboss pages shop                  # which file serves each page
dboss pages dump shop             # write template.html to edit
dboss pages dump shop error       # write error.html with its wording
dboss pages dump --all            # the host template and every page
```

Only a GET that accepts `text/html` gets a page; API and non-GET requests get the bare status.
dboss's own errors (`502` when the app is unreachable, timed out or has no port) always render the `error` page.
The app's own `5xx` answers are replaced with it, status kept, only when the app's pages folder has `error.html` or `template.html`, so an app that ships no pages keeps its own error bodies.
An app's own `404`s are never touched.
`./demo/apps/sinatra` ships a `template.html` and links to each case from its front page.

## Restarts, scaling and forwarded headers

`dboss app restart` (and the console button, and a `restart: true` deploy hook) **rolls** a running app with a web process.
Each web copy in turn gets a replacement started in a free port slot next to it; once the replacement passes its health check the proxy's route moves to it, the old copy leaves the route, gets `stop_timeout` for its in-flight requests, then `stop_signal`, then a kill.
A replacement that exits or never passes `health_timeout` is killed, the old copy keeps serving, `health-timeout` is posted and the restart returns the error, so a broken release never takes the app down.
Workers are stopped and started again, never run twice at once, and the `start` lifecycle step runs first.
The app stays `running` throughout; the app card shows a `rolling restart` badge.
Restarting one web process from its app card row rolls just that process or copy.
A stopped or crashed app, or one with no web process, restarts the plain way.

`count: N` on a procfile entry runs N copies (`web.1` .. `web.N` in the console, logs and metrics; one copy keeps the bare name), each with its own `PORT` and `PROC_INSTANCE`.
The proxy sends each request to the ready copy of the matched web process with the fewest requests in flight, and one copy that crashes is restarted on its own while the others keep the app serving.
A web process holds one spare port on top of its copies for the roll, so the port a copy listens on alternates between restarts.
A changed `count` applies on the next restart.

`dboss app stop` (and the console button) first marks the app **draining**: the proxy answers new requests with `503` and `Retry-After`, while requests already in flight finish, bounded by `stop_timeout`. Only then does the supervisor send `stop_signal` to the process group. The app card shows a `draining` badge and `dboss app ls` prints it in the state.

`deletable: true` opts an app into permanent removal through `dboss app destroy <app>` or the console's **Destroy** button; the default is false.
Destroy drains and stops the app, clears its running and maintenance state, removes its entry from the apps directory and drops it from the live host.
The app folder is removed recursively.
Single-app mode cannot destroy itself, and retained logs, audit rows and config history continue through their normal retention.

On the way to an app the proxy adds `X-Forwarded-Proto` and `X-Forwarded-Host` when they are missing; whatever Cloudflare sent is left untouched.
`X-Real-IP` is always set to the client address dboss resolved, replacing any the client sent.
A `CF-Connecting-IP` is passed on only when the connection came from Cloudflare's ranges (or the box itself, e.g. `cloudflared`); otherwise the client wrote it and it is dropped.
`X-Forwarded-For` is appended by the reverse proxy.

Every answer on the edge (apps, static files, dboss pages and the console) is compressed with brotli or gzip, whichever the client's `Accept-Encoding` prefers.
Only text, JSON, XML, JS, SVG, wasm and font types of at least 1 KiB (or of unknown length) are encoded; `text/event-stream`, `206`, `304` and HEAD answers pass through, and an encoded answer gets `Vary: Accept-Encoding` and a weak `ETag`.
An app opts out by compressing its own answers or sending `Cache-Control: no-transform`.
A request Cloudflare forwarded (a `CF-Ray` header on a connection from its ranges or the box itself) is answered plain, since Cloudflare compresses for the visitor; DNS-only hostnames, `proxy.tls` hosts and dev sessions are compressed by dboss.

An app's processes start with the web processes (the ones with `host` or `subdomain`) first, then the rest in name order, so a web process that expects other services to be up still gets that.

## Audit log

Every mutating action records who did what to which app and how it turned out: start, stop, restart, destroy, maintenance, rescan, cron runs, hook runs, `exec`, and config file writes and restores. Console actions carry the signed-in email, a hook ping carries `hook:<app>/<hook>`, control-socket actions are attributed to `cli`, and `/api` calls to `api`.

Rows live in an `audit` table in the reserved `_dboss` database, are kept for `audit_retention` (default `8760h`, `0` keeps them forever), and are pruned with the daily log prune. The console has an **Audit** tab with app, actor and action filters; `dboss audit [--app name] [--actor who] [--action name] [-n rows]` prints the same rows.

## Config history

Every config save first copies the current file to `dir/state/config-history`, keeping the last 50 revisions per file. In the console's Configuration view the **History** button lists them; **View** shows a revision and **Restore** writes it back (revision-checked, then rescanned, and recorded in the audit log). From the CLI:

```
dboss config history [app]
dboss config restore [app] <revision>
```

Both work on the host file (no app) or one app's file. A CLI restore writes the file on disk; the running host applies it on the next `dboss rescan`.

## Management console

The console is served for `management.host` on the proxy listener and again on the first port of `ports` (`3100` in the demo), where `127.0.0.1` and `localhost` are also accepted.
A dev session (one app run from its own folder) always gets a loopback console, with or without a `management:` block, on a free port it claims from `ports`.
`dboss start` prints the loopback address first, and the public address too (`https://` on the first `management.host`):

```
management console: http://127.0.0.1:3100 (run `dboss login` for a one-time sign-in link)
management console: https://dboss.example.com (AuthCog sign-in)
```
`dboss start --login` also prints a one-time loopback sign-in link on stdout (never in the daemon log); `make demo` uses it.
The browser tab reads `<hostname> | dboss`, so consoles of several boxes stay apart.
It shows every app with state, uptime, memory, last activity and request rate, offers start, restart, stop and maintenance controls, and adds a typed-confirmation destroy action when the app sets `deletable: true`.
Next to an app's name a gray `git:<branch>` label names the branch it runs and links to it on the git host: the branch and its tracking remote (or `origin`) of the checkout in its folder.
An app without `.git`, such as one shipped by `dboss deploy sync`, has no label.
Git-connected apps also show **Update** beside Restart, which opens a dialog that freshly fetches the current branch's upstream and shows how many commits the app is behind, the running and latest remote commits with their subjects, and any local commits the remote lacks.
**Update!** runs the app's `deploy` hook immediately and shows progress, the result and the last output; cancelling leaves the app unchanged.
Git checkouts with a remote automatically get a deploy action that pulls the current branch with `git pull --ff-only` and restarts on success; no `hooks` config is required.
The dialog enables **Update!** only after the remote has been read successfully.
A configured `deploy` hook takes precedence over the automatic action, including `disabled: true`.
The button stays disabled without a Git checkout, when explicitly disabled, while a deployment or its restart is running, and while the app is starting, stopping or rolling.
It links to the process logs and edits `dboss-server.yaml` and the app `dboss.yaml` files in place with validation, conflict detection and a "restart required" notice for host keys that only apply on the next start.
The **Config** view has two modes: **YAML** edits the raw file, and **Form** offers a visual editor built from recipes (PubSub channels, Web, Health and runtime for an app; Notifications and the PostgreSQL connection for the host).
Each field shows a friendly label, its key, the description from the key reference and the default as a placeholder; a blank field means "use the default", so the key is removed from the file.
A form save is written to the server-only local override next to the file (`dboss-server.local.yaml` or `dboss.local.yaml`, created from the base when missing), so a deploy never overwrites a value entered here.
The **Events** tab of an app page reads the app's events: a filter bar with the filter language and autocomplete for tag values, labels and data keys, counts per day and event, the newest events with their tags and data, saved views and funnels (the `dboss.yaml` ones read-only, console ones saved, deleted or copied as YAML), a funnel builder and a DuckDB SQL box. SQL and saving or deleting a view are audited.
The **Sys** tab is a read-only inspection of the box: hostname, OS and kernel, public IP, uptime, load, memory and disk use, the dboss runtime, chosen environment variables, and the installed toolchains (Go, Node, npm, Bun, Deno, Yarn, pnpm, Ruby, gem, Bundler, Python, pip, uv, PHP, Composer, Java, SQLite, lsof, rsync, curl, Docker, podman and more) with their paths and versions, each name linked to its project page.
It never starts, stops or changes anything; the `sysinfo` module keeps the snapshot warm and **Re-inspect** re-probes on demand.
The **dboss** field names the running build and **Latest release** the newest tag published on GitHub, linked to its release page and badged `up to date` or `update available`, so a box that needs `sudo dboss update` says so.
**Public IP** is the box's own routable address when it has one, which is the normal case for a server, and otherwise the address an echo service (`api.ipify.org`) sees, so a box behind NAT still reports something DNS can point at; the copy button puts it on the clipboard.
Both facts leave the box, so each is looked up at most once an hour behind a short timeout and left empty when it cannot be reached; the rest of the tab works offline.

### Signing in

A dev session does not sign in at all: a request whose peer is a loopback address is admitted as `cli@localhost`, so `management.admins` is not required and the startup line reads `(open from this machine, no sign-in)`.
The check is the connecting address and never a forwarded-for header, so a request from off-box cannot claim to be local; a reverse proxy on the same host can, which is why nginx, caddy or `cloudflared` does not belong in front of an app run this way.

Production sign-in goes through AuthCog: the console redirects to `authcog_realm`, and only the addresses in `management.admins` are admitted. A console session lasts `defaults.session_ttl`.
AuthCog sends the browser back to the address the sign-in started on, over http or https and on any port.

A box with no hostname, reached by IP and port on a private network, can serve the console on its own address with a shared password instead:

```yaml
management:
  listen: [":9000"]
  password: $DBOSS_CONSOLE_PASSWORD   # plain or a bcrypt hash from `dboss password`
```

Every `listen` address serves the console whatever the Host header, outside the proxy, and never falls back to another port; it must stay outside `ports` and requires `password`.
A request without a session gets the dboss password page, and the right password signs the browser in as `password@console` for `defaults.session_ttl`.
Checks from one client IP are spaced 3s apart, and changing the password signs everyone out.
The password only opens `listen` addresses: `management.host` stays AuthCog, and `listen` works without it.

For local work there is `dboss login`:

```
$ dboss login
local:  http://127.0.0.1:3100/login?token=...
public: https://dboss.example.com/login?token=...
Opens the console as cli@localhost. Valid for 3 minutes, one use.
```

The links are minted by the running host over the control socket, so only someone with access to the socket can create one.
They work once, expire after 3 minutes, and sign the browser in as `cli@localhost` with the same signed session cookie AuthCog logins get.
AuthCog can never vouch for that address, so the two paths do not overlap.
The loopback link and the public link carry the same single-use token, so opening one invalidates the other; run `dboss login` again for a fresh pair.
`dboss login --json` prints `{"url": ..., "public_url": ...}`.

The loopback link uses the console's own listener, the first port of `ports`, so it needs no DNS.
In a host session that listener accepts `127.0.0.1` and `localhost` only for sessions created this way; without one it shows a page telling you to run `dboss login`.
The public link goes through `management.host`, so it signs in from any browser that can reach the edge.
Without a public URL, tunnel the port first: `ssh -L 3100:127.0.0.1:3100 <host>`.

### Frontend

The console is a [fez](https://github.com/dux/fez) application.
Everything lives under `./internal/console/static/` and is embedded in the binary:

* `index.html` - the SVG icon sprite and a single `<db-shell>` tag, plus one `<script fez="...">` tag per shared widget.
* `fez.min.js` - the fez runtime, copied from https://dux.github.io/fez/dist/fez.min.js.
* `app.css` - the whole stylesheet, a light Tabler-style theme; components carry no `<style>` blocks.

Every page is a hash route on `/`, so reload, Back/Forward and a pasted link all reproduce the same view:

* `fez/db-shell.fez` - navbar, the `ROUTES` list that drives it, the route outlet, API calls and the 5 second poll; exposed as `Dboss`.
* `fez/tpl-overview.fez` - `#/overview`: memory and disk (`/ui/sys`), a 24h fleet traffic chart (`/ui/traffic/fleet`), the last audit rows and the service list.
* `fez/tpl-app.fez` - `#/app?app=<name>&tab=logs|traffic|exceptions|events|audit`: one app's card and its tabs; not in the nav, opened from the app cards.
* `fez/tpl-audit.fez` - `#/audit`: operator actions with app, actor and action filters, a thin wrapper around `db-audit-list`.
* `fez/tpl-sys.fez` - `#/sys`: read-only host facts, resource use, installed toolchains with versions and the dboss daemon log.
* `fez/tpl-pg.fez` - `#/pg`: the PostgreSQL databases and their backups; `#/pg?db=<name>` is one database, with a Backup and a SQL tab (`&tab=sql`).
* `fez/tpl-pubsub.fez` - `#/pubsub`: one entry per hub, with its secret and a publish form.
* `fez/tpl-config.fez` - `#/config`: config file list, the YAML/Form mode toggle, the editor and revision history.
* `fez/tpl-help.fez` - `#/help`: a topic list with the operator guide and the live key reference.

The shared widgets are loaded once from `index.html` and used by several pages:

* `fez/db-log-view.fez` - the log viewer itself: left nav of channels (one app with `lock`), time range, filters, search, row detail and export.
* `fez/db-app-traffic.fez` - the app page's Traffic tab: requests over time, error rate, latency quantiles and the top paths, status codes, countries, client IPs and methods from the request log.
* `fez/db-app-exceptions.fez` - the app page's Exceptions tab: one row per fingerprint, opening `#/exception`.
* `fez/db-app-events.fez` - the app page's Events tab; its own Overview/Latest/Views and funnels/SQL strip keeps its choice in `&section=`.
* `fez/db-audit-list.fez` - the audit list behind `#/audit` and the app page's Audit tab (`app` locks it to one app).
* `fez/db-app-card.fez` - one service: status badge, stats datagrid, actions; `detail` drops the tab shortcuts on the app page.
* `fez/db-config-form.fez` - the visual config editor: one form per recipe, driven by `config.Recipes()`.
* `fez/db-config-keys.fez` - searchable key reference, rendered live from the key registry.
* `fez/db-preview-yaml.fez` - highlighted YAML for the examples in the Help pages.
* `fez/ui-tabs.fez` - an in-page tab strip: `tabs="backup:Backup,sql:SQL"`, the active id, and an `onselect` the page handles.
* `fez/db-toast.fez` and `fez/db-drawer.fez` - self-mounting singletons exposed as `Toast` and `Drawer`.

A new page is one `tpl-<name>.fez` plus one `ROUTES` entry; `TestEveryConsoleRouteHasTemplate` fails when a route has no template.

There is no build step: fez compiles the components in the browser.
The console's Content Security Policy allows `'unsafe-inline'` and `'unsafe-eval'` for scripts and `'unsafe-inline'` for styles because fez needs them; every origin other than the console itself stays blocked, so nothing loads from a CDN.

## Layout

```
cmd/dboss/            entry point
internal/cli/         commands, help text, systemd unit, host session wiring
internal/daemon/      one host session: supervisor, modules, proxy, console, control socket
internal/module/      module lifecycle (start in order, close in reverse)
internal/config/      dboss-server.yaml and dboss.yaml model, validation, embedded reference.yaml
internal/apps/        app discovery and the config file store the console edits
internal/secret/      generated pubsub secrets under dir/state
internal/supervisor/  process supervisor, health checks, idle stop, state files, log writer/seal
internal/ports/       fixed port allocation inside ports, listener lookup and clearing (lsof)
internal/proxy/       filter pipeline, host routing, static files, maintenance, wake, request log
internal/pages/       the built-in page template and logo, the page lookup chain and dboss pages dump
internal/authcog/     AuthCog sign-in flow shared by the console and the per-app proxy gate
internal/pubsub/      realtime channel hubs served in front of a web process
internal/schedule/    cron expression parsing and the daily HH:MM timer
internal/preview/     PR copy rendering: the commit's app file with _prod and _pr applied
internal/git/         token-authenticated clone and reset for deploys, plus PR head lookup and commit fetch for PR copies
internal/fsutil/      atomic writes for the daemon's state files
internal/httpx/       request helpers shared by the console, proxy and pubsub
internal/alerts/      error-rate and slow-request checks over the request log
internal/logstore/    per-app SQLite log store: requests, channels, FTS search, tail offsets, prune
internal/ingest/      seals stdout, tails app log files and the dboss daemon log into the store
internal/events/      *.json.log events as Parquet: contract, compaction, indexes, filters, DuckDB runs
internal/tmpclean/    daily sweep of each app's ./tmp (tmp_clean)
internal/diskusage/   daily measurement of what each app occupies on disk
internal/logx/        leveled logger for dboss's own output (log_level)
internal/sysinfo/     read-only host inspection: OS, load, memory, disks and installed toolchains
internal/pg/          PostgreSQL inspection, scheduled dumps and retention
internal/metrics/     Prometheus text rendered from the app snapshots
internal/notify/      debounced operator webhook for crash and failure events
internal/version/     build version: .version, injected at build time
internal/release/     the GitHub release source: the latest tag, its URLs and tag comparison
internal/cloudflare/  the Cloudflare DNS calls behind dboss cf dns: zone lookup, records, plan
internal/console/     management console: auth, JSON API, embedded fez frontend
internal/ctl/         control socket protocol, server and client
internal/ops/         one implementation of every app action, shared by CLI and console
internal/res/         resource backend: process groups or cgroup v2 limits
internal/sandbox/     the app sandbox: namespaces, Landlock, socket filter and the dboss sandbox-exec launcher
demo/                 host config and four sample apps
e2e/                  end-to-end suite: the built binary on a copy of demo/ (build tag e2e)
```

## Validation

```sh
make check                                   # go vet + staticcheck + go test ./... (unit tests)
make e2e                                     # end-to-end suite, about 90s
go test ./internal/console/                  # console API and auth, including dboss login
bun ~/dev/libs/fez/bin/fez compile 'internal/console/static/fez/*.fez'   # component syntax check
```

Unit tests sit next to the package they cover and never start a real process tree.
The end-to-end suite in `./e2e` builds the binary, copies the demo apps into a temp host with its own port window, proxy port and notify sink, starts `dboss start` there and drives the four apps through the proxy, the HTTP API, the console, the hook endpoint and the CLI: routing and instances, static files, deny, basic auth, the sign-in gate, maintenance and error pages, a rolling restart that must not drop a request, crash recovery, idle stop and wake, lifecycle steps and destroy, cron, hooks, log, exception and event ingest, pubsub and audit.
It needs `bun`, `lsof`, `mise` and the sinatra gems (`bundle install` in `./demo/apps/sinatra`); `duckdb` is optional and only adds the funnel and SQL checks.
`E2E_KEEP=1 make e2e` keeps the temp host folder and its `daemon.log`, which a failing run always keeps.
