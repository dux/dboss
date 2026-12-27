package config

// KeySpec is the hand-written metadata for one configuration key. The path, its nesting, its
// Go type and its default come from the config structs and Default(), so they cannot drift; the
// block, name, description, enum and flags are documented here.
type KeySpec struct {
	Block       string   // block id from schema.go
	Name        string   // short human label
	Description string   // one line
	Enum        []string // allowed values, when the key is a fixed set
	Example     string   // shown when the key has no static default
	Required    bool     // unconditional presence only; conditional rules live in validate()
	Secret      bool     // sensitive: mask it and never ship it to a client
}

// keySpecs documents every key. A key missing here fails keys_test.go, and so does a spec that
// names a path no struct exposes.
var keySpecs = map[string]KeySpec{
	// --- Host ---
	"apps":            {Block: "host", Name: "Apps directory", Description: "directory of app folders, one folder per app", Example: "./apps"},
	"dir":             {Block: "host", Name: "Runtime directory", Description: "everything dboss writes: state/, log/ and the dboss.sock control socket", Example: "/var/lib/dboss"},
	"ports":           {Block: "host", Name: "Port range", Description: "inclusive port range dboss owns; the first port is the console"},
	"log_level":       {Block: "host", Name: "Log level", Description: "dboss's own log level", Enum: []string{"debug", "info", "warn", "error"}},
	"audit_retention": {Block: "host", Name: "Audit retention", Description: "how long operator audit rows are kept; 0 keeps them forever", Example: "30d"},
	"disk_alert":      {Block: "host", Name: "Disk alert", Description: "percent of a filesystem in use that posts disk-low; 0 disables", Example: "85"},
	"maintenance_at":  {Block: "host", Name: "Maintenance time", Description: "local time of the daily log prune, followed by the SQLite VACUUM of databases with enough free pages", Example: "03:30"},
	"authcog_realm":   {Block: "host", Name: "AuthCog realm", Description: "AuthCog host the console and every app sign-in use", Example: "dboss.authcog.com"},

	// --- Tokens ---
	"tokens.github":  {Block: "tokens", Name: "GitHub token", Description: "outbound: personal access token a pull hook, a PR copy and dboss app add use for a private GitHub repo; consumed from the process environment only", Example: "$GITHUB_TOKEN", Secret: true},
	"tokens.dboss":   {Block: "tokens", Name: "Dboss token", Description: "inbound: every /api call presents it and it grants every action; /hooks pings and /metrics accept it too; unset refuses the API", Example: "$DBOSS_TOKEN", Secret: true},
	"tokens.webhook": {Block: "tokens", Name: "Webhook token", Description: "inbound: the token /hooks ping URLs carry and /metrics takes; empty derives it from tokens.dboss (dboss token prints it)", Example: "$DBOSS_WEBHOOK_TOKEN", Secret: true},

	// --- Proxy ---
	"proxy.listen":     {Block: "proxy", Name: "Listen addresses", Description: "one or more addresses to listen on; owns port 80 and routes every request to an app, empty disables the proxy", Example: "127.0.0.1:8080"},
	"proxy.cloudflare": {Block: "proxy", Name: "Behind Cloudflare", Description: "accept connections only from Cloudflare's published ranges (and loopback); leave off when a hostname is DNS-only. A connection from those ranges always takes its client address from CF-Connecting-IP"},
	"proxy.tls.listen": {Block: "proxy", Name: "TLS listener", Description: "address for the built-in HTTPS listener: certs for the hostnames they cover, Let's Encrypt certificates on demand for the rest; empty means TLS terminates elsewhere (Cloudflare)", Example: ":443"},
	"proxy.tls.email":  {Block: "proxy", Name: "ACME email", Description: "contact email registered with the certificate authority", Example: "ops@example.com"},
	"proxy.tls.certs":  {Block: "proxy", Name: "Certificate files", Description: "PEM certificate and key pairs served for the hostnames they cover, such as a Cloudflare Origin CA certificate behind SSL mode Full (strict); paths relative to the config dir", Example: "[{cert: certs/example.com.pem, key: certs/example.com.key}]"},
	"proxy.timeout":    {Block: "proxy", Name: "Upstream timeout", Description: "how long an app may take to start responding", Example: "5m"},

	// --- Management console ---
	"management.host":     {Block: "management", Name: "Console hosts", Description: "one or more hostnames of the management console, served at https://<first host>; omit to disable it", Example: "dboss.example.com"},
	"management.admins":   {Block: "management", Name: "Admins", Description: "email addresses allowed into the console", Example: "[admin@example.com]"},
	"management.listen":   {Block: "management", Name: "Console listen addresses", Description: "addresses that serve the console directly, whatever the Host header; sign-in is management.password", Example: "[\":9000\"]"},
	"management.password": {Block: "management", Name: "Console password", Description: "password asked on management.listen addresses, plain or a bcrypt hash from dboss password; required by listen", Example: "$DBOSS_CONSOLE_PASSWORD", Secret: true},

	// --- Notifications ---
	"notify.url":     {Block: "notify", Name: "Webhook URL", Description: "webhook that receives crash and failure events; Slack, Discord and ntfy URLs get their own payload shape; empty disables notifications", Example: "$ALERT_WEBHOOK_URL"},
	"notify.events":  {Block: "notify", Name: "Events", Description: "events to post: crash, restart-loop, health-timeout, wake-failed, hook-failed, cron-failed, deploy, config-changed, backup-failed, error-rate, slow, oom, disk-low"},
	"notify.headers": {Block: "notify", Name: "Extra headers", Description: "extra headers sent with every webhook request", Example: "{Authorization: \"Bearer $TOKEN\"}"},

	// --- PostgreSQL ---
	"postgres.dsn":     {Block: "postgres", Name: "Connection string", Description: "libpq connection string or URL; empty auto-detects the local socket then 127.0.0.1 using the PG* environment; `postgres: false` turns the feature off", Example: "$DATABASE_URL", Secret: true},
	"postgres.backups": {Block: "postgres", Name: "Backups", Description: "databases dumped by the daily run, each with its rotation: week or month", Example: "{myapp_production: week, reports: month}"},

	// --- App ---
	"procfile":     {Block: "app", Name: "Process commands", Description: "process commands by name; names match [a-z][a-z0-9_-]*. A scalar is a background process; every mapping that adds host (full hostnames) or subdomain (prepended to domain) is a web process (an app may have several, each with its own hosts, pubsub, health and canonical_host); count runs that many copies, balanced by the proxy for a web process; roll: false stops each web copy before its replacement starts, for a process that must never run twice", Example: "{web: {command: bundle exec puma -C config/puma.rb, subdomain: \"@\", health: /up, count: 2}, worker: bundle exec lux jobs:work}", Required: true},
	"domain":       {Block: "app", Name: "Domain", Description: "the app's own domain; each web process's subdomain (a label, \"*\", \"@\" for the domain itself, or a list) is prepended to it. \"@\" without www redirects www to the apex, www without \"@\" redirects the apex to www", Example: "myapp.com"},
	"branch":       {Block: "app", Name: "Git branch", Description: "git branch the app's own checkout must run: a start stashes local changes and checks it out, a pull deploy on any other branch fails; a dev session leaves the checkout alone", Example: "main"},
	"server":       {Block: "app", Name: "Deploy server", Description: "the box the app deploys to, read on your machine by deploy sync (its default target) and cf dns (the address the DNS records point at): an ssh destination, which means <server>:/srv/dboss/apps/<folder name>, or a full user@host:/path", Example: "deb1"},
	"deploy.build": {Block: "app", Name: "Deploy build", Description: "command deploy sync runs in the app folder (sh -c) on your machine before anything ships; a failure stops the deploy", Example: "bin/build && bin/pack tmp/release"},
	"deploy.dir":   {Block: "app", Name: "Deploy folder", Description: "folder inside the app folder whose every file deploy sync ships instead of the files git tracks; a top-level .env, .env.* or *.local.yaml in it is refused", Example: "tmp/release"},
	"autostart":    {Block: "app", Name: "Start policy", Description: "start policy: true with the host, false on run/console/any request, button only on a POST to the wake page", Enum: []string{"true", "false", "button"}},
	"deletable":    {Block: "app", Name: "Allow destroy", Description: "allow operators to permanently remove this app through the console or dboss app destroy"},
	"pages":        {Block: "app", Name: "Pages", Description: "folder of the dboss pages served for the app (<name>.html, else template.html, else the host's, else built in); in the host file the fallback for every app", Example: "./public/errors"},
	"processes":    {Block: "app", Name: "Per-process overrides", Description: "per-process overrides of the process keys, by process name", Example: "{worker: {stop_timeout: 120s}}"},

	// --- Cron ---
	"cron": {Block: "cron", Name: "Scheduled commands", Description: "scheduled one-shot commands by name, run on an every interval or a cron expression", Example: "{cleanup: {schedule: every 6h, command: bundle exec rake cleanup}}"},

	// --- Hooks ---
	"lifecycle": {Block: "lifecycle", Name: "Lifecycle commands", Description: "commands run at a lifecycle step: create once before the first start, start before every start (the processes wait for it), destroy after the app is stopped, before its folder is removed; a command or {command, timeout}, default timeout 3m", Example: "{create: bin/setup-db, start: {command: bin/migrate, timeout: 10m}, destroy: bin/cleanup}"},
	"hooks":     {Block: "hooks", Name: "Deploy hooks", Description: "named one-shot commands triggered by a ping to /hooks/<app>/<hook> signed with tokens.dboss; a bare true pulls the current branch and restarts, and pr: true lets the /hooks/<app>/pr webhook create and close the app's PR copies", Example: "{deploy: true, pr: true}"},

	// --- Database ---
	"db.pg": {Block: "db", Name: "PostgreSQL database", Description: "database and login role dboss creates on the host PostgreSQL server (postgres.dsn) before the app starts, after the branch step and before create; every command gets DATABASE_URL, PGHOST, PGPORT, PGDATABASE, PGUSER and PGPASSWORD; lowercase letters, digits and _", Example: "myapp"},

	// --- Runtime ---
	"idle_stop":           {Block: "runtime", Name: "Idle stop", Description: "stop the app after this long without proxied requests; 0 never", Example: "30m"},
	"liveness_interval":   {Block: "runtime", Name: "Liveness interval", Description: "poll interval of the ongoing check once a web process is ready; a hand-run session uses 5m", Example: "30s"},
	"health_timeout":      {Block: "runtime", Name: "Readiness timeout", Description: "give-up time of the readiness check; counts as a failed restart", Example: "90s"},
	"unhealthy_threshold": {Block: "runtime", Name: "Liveness failures", Description: "consecutive liveness_interval failures of a web process before it is restarted; 0 disables the ongoing checks"},
	"stop_timeout":        {Block: "runtime", Name: "Stop timeout", Description: "grace period between stop_signal and SIGKILL", Example: "30s"},
	"stop_signal":         {Block: "runtime", Name: "Stop signal", Description: "signal sent to the process group on stop", Enum: []string{"TERM", "INT", "QUIT", "USR1", "USR2"}},
	"restart":             {Block: "runtime", Name: "Restart policy", Description: "restart policy on exit", Enum: []string{"on-failure", "always", "never"}},
	"max_restarts":        {Block: "runtime", Name: "Max restarts", Description: "consecutive failures before the app is marked crashed", Example: "10"},
	"log_retention":       {Block: "runtime", Name: "Log retention", Description: "how long request rows and app log files are kept; 0 disables the whole log store for the app", Example: "72h"},
	"stdout_retention":    {Block: "runtime", Name: "Stdout retention", Description: "how long process stdout and the dboss daemon log are kept; 0 disables both"},
	"max_db_size":         {Block: "runtime", Name: "Log database size", Description: "cap on the app's dboss.sqlite; past it the oldest two days of request, log and exception rows are wiped until it fits; 0 no cap", Example: "500m"},
	"tmp_clean":           {Block: "runtime", Name: "Tmp cleanup", Description: "delete files under the app's ./tmp older than this once a day; false or 0 never cleans", Example: "7d"},
	"env":                 {Block: "runtime", Name: "Environment", Description: "extra environment for every process, lowest priority", Example: "{RAILS_ENV: production}"},
	"memory_max":          {Block: "runtime", Name: "Memory limit", Description: "memory limit, cgroup v2 hosts only; 0 unlimited", Example: "512m"},
	"cpu_max":             {Block: "runtime", Name: "CPU limit", Description: "CPU limit in percent of one core, cgroup v2 hosts only; 0 unlimited", Example: "200"},

	// --- Sandbox ---
	"sandbox.enabled": {Block: "sandbox", Name: "Sandbox", Description: "confine every command dboss runs for the app (Linux 6.12+): it reads its own folder and the system, writes ./tmp, ./log and a private /tmp, binds only its PORT and connects to no TCP port unless the keys below allow more; sandbox: true turns it on, writing the block turns it on unless enabled: false", Example: "true"},
	"sandbox.read":    {Block: "sandbox", Name: "Readable paths", Description: "more folders or files the app may read, relative to the app folder", Example: "[/srv/shared/assets]"},
	"sandbox.write":   {Block: "sandbox", Name: "Writable paths", Description: "folders or files the app may write besides ./tmp and ./log, relative to the app folder; a missing one is created as a folder", Example: "[./storage, /var/lib/shop]"},
	"sandbox.deny":    {Block: "sandbox", Name: "Denied paths", Description: "paths the app may not open even inside an allowed folder; deny wins over every allow", Example: "[./.env.production, ./config/master.key]"},
	"sandbox.sockets": {Block: "sandbox", Name: "Unix sockets", Description: "Unix sockets, or the folders holding them, the app may connect to; every other socket under /run, the apps folder and the dboss runtime folder is hidden", Example: "[/run/postgresql]"},
	"sandbox.bind":    {Block: "sandbox", Name: "Bind ports", Description: "TCP ports the app may listen on besides its PORT; a port below net.ipv4.ip_unprivileged_port_start needs that lowered", Example: "[25, 587]"},
	"sandbox.connect": {Block: "sandbox", Name: "Connect ports", Description: "TCP ports the app may connect to, on any host; UDP is not filtered", Example: "[5432, 443]"},

	// --- Web ---
	"static":              {Block: "web", Name: "Static directory", Description: "directory served straight from disk for GET and HEAD on every web process; true means ./public (the default), false disables serving", Example: "./public"},
	"static_immutable":    {Block: "web", Name: "Immutable prefixes", Description: "path prefixes under the static directory cached as immutable for a year", Example: "[/assets/, /packs/]"},
	"static_extensions":   {Block: "web", Name: "Static extensions", Description: "file extensions served from the static directory, without the dot; empty serves any file", Example: "[css, js, png]"},
	"max_body":            {Block: "web", Name: "Max body size", Description: "request body limit; 0 none"},
	"basic_auth":          {Block: "web", Name: "Basic auth users", Description: "HTTP basic auth users to a plain password or a bcrypt hash from dboss password", Example: "{alice: \"$2a$10$...\"}", Secret: true},
	"password":            {Block: "web", Name: "Password", Description: "one shared password asked on a dboss page before the app, a plain password or a bcrypt hash from dboss password; empty leaves the app open", Example: "\"$2a$10$...\"", Secret: true},
	"allow_ips":           {Block: "web", Name: "Allowed IPs", Description: "CIDRs allowed to reach the app; empty allows everyone", Example: "[10.0.0.0/8]"},
	"deny":                {Block: "web", Name: "Denied paths", Description: "path patterns refused with 403 before the app is contacted: *.ext matches a suffix, *text* a substring (*//* any double slash), /path/* a subtree, /path is exact, and a bare segment (.git, or .env* as a prefix) matches any one segment of the path; a blocked request stays out of the request log; empty refuses nothing", Example: "[\"*.php\", /admin/*]"},
	"headers":             {Block: "web", Name: "Response headers", Description: "response headers added to every response; an empty value removes one", Example: "{X-Frame-Options: DENY}"},
	"rate_limit.requests": {Block: "web", Name: "Rate limit", Description: "requests allowed over window per client IP for requests matching paths and methods; 0 disables", Example: "30"},
	"rate_limit.window":   {Block: "web", Name: "Rate window", Description: "sliding window the limit is counted over", Example: "60s"},
	"rate_limit.paths":    {Block: "web", Name: "Rate paths", Description: "path patterns the limit applies to (like deny); empty means every path", Example: "[\"/api/*\"]"},
	"rate_limit.methods":  {Block: "web", Name: "Rate methods", Description: "request methods the limit applies to; empty means every method", Example: "[POST]"},

	// --- Sign-in ---
	"auth":        {Block: "auth", Name: "Allowed emails", Description: "emails and *@domain patterns let in through AuthCog, * for any account; empty leaves the app open", Example: "[ana@example.com, \"*@example.com\"]"},
	"session_ttl": {Block: "auth", Name: "Session lifetime", Description: "how long a sign-in lasts before AuthCog is asked again; the host value also covers the console", Example: "8h"},
	"authcog":     {Block: "auth", Name: "AuthCog login", Description: "run the AuthCog sign-in for the app at this path (true means /authcog) and hand it the profile once as X-Dboss-User", Example: "/login"},

	// --- Vibe ---
	"deepseek_api_key": {Block: "vibe", Name: "DeepSeek API key", Description: "DeepSeek API key of the built-in chat in every vibe harness of the app; empty turns the chat off, MCP and the handover still work", Example: "$DEEPSEEK_API_KEY", Secret: true},

	// --- Alerts ---
	"alerts.error_rate": {Block: "alerts", Name: "Error rate", Description: "percent of 5xx answers over the last 5 minutes that posts error-rate; 0 disables", Example: "5"},
	"alerts.slow_p95":   {Block: "alerts", Name: "Slow p95", Description: "p95 request latency over the last 5 minutes that posts slow; 0 disables", Example: "2s"},

	// --- Events ---
	"events.retention": {Block: "events", Name: "Event retention", Description: "how long raw events from log/*.json.log are kept; daily counts and facets stay; 0 stops ingesting events", Example: "90d"},
	"events.views":     {Block: "events", Name: "Saved views", Description: "named filters, shown in the console and written to events/views.sql as DuckDB views", Example: "{pro_checkouts: \"checkout_completed plan:pro\"}"},
	"events.funnels":   {Block: "events", Name: "Funnels", Description: "named funnels: by (user, anon, tenant), window, breakdown and 2-10 steps of name and filter", Example: "{checkout: {by: user, window: 7d, steps: [...]}}"},

	// --- Backups ---
	"backup.enabled":       {Block: "backup", Name: "Back up", Description: "dump the app's db.pg database in the daily 04:00 run; backup: false turns it off, writing the block turns it on unless enabled: false", Example: "false"},
	"backup.rotation":      {Block: "backup", Name: "Rotation", Description: "how long scheduled dumps stay on the box: week keeps 7 days, month 30; uploaded copies are kept by the bucket's own lifecycle rules", Enum: []string{"week", "month"}},
	"backup.s3.endpoint":   {Block: "backup", Name: "S3 endpoint", Description: "S3-compatible endpoint every dump is uploaded to once it lands on the box (path-style requests)", Example: "https://fsn1.your-objectstorage.com"},
	"backup.s3.region":     {Block: "backup", Name: "S3 region", Description: "signing region; empty means us-east-1", Example: "fsn1"},
	"backup.s3.bucket":     {Block: "backup", Name: "S3 bucket", Description: "bucket the dumps go to; empty uploads nothing, set needs endpoint, access_key and secret_key", Example: "dboss-backups"},
	"backup.s3.prefix":     {Block: "backup", Name: "S3 key prefix", Description: "prefix of every object key: <prefix>/<week|month|manual>/<hostname>/<database>/<dump>.zip, so one bucket lifecycle rule per rotation folder expires the copies", Example: "rudex"},
	"backup.s3.access_key": {Block: "backup", Name: "S3 access key", Description: "access key id; a key that may only upload is enough", Example: "$S3_ACCESS_KEY"},
	"backup.s3.secret_key": {Block: "backup", Name: "S3 secret key", Description: "secret access key; keep it in dboss-server.local.yaml or dboss.local.yaml, or use $NAME", Example: "$S3_SECRET_KEY", Secret: true},
}
