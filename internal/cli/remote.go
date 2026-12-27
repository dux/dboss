package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"dboss/internal/ctl"
	"dboss/internal/events"
	"dboss/internal/logstore"
	"dboss/internal/ops"
	"dboss/internal/pg"
	"dboss/internal/pubsub"
	"dboss/internal/supervisor"
)

// lifecycleWait is how long the CLI waits on a start or restart over the socket.
const lifecycleWait = time.Hour

// results names the value each action answers with; an action missing here answers only ok.
var results = map[string]func() any{
	ops.ActionList:          func() any { return &[]supervisor.Snapshot{} },
	ops.ActionStatus:        func() any { return &supervisor.Snapshot{} },
	ops.ActionLogs:          func() any { return &map[string][]string{} },
	ops.ActionLogSearch:     func() any { return &[]logstore.LogEntry{} },
	ops.ActionPorts:         func() any { return &map[string]int{} },
	ops.ActionCron:          func() any { return &[]supervisor.CronSnapshot{} },
	ops.ActionHook:          func() any { return &[]supervisor.HookInfo{} },
	ops.ActionAudit:         func() any { return &[]logstore.AuditEntry{} },
	ops.ActionRescan:        func() any { return &ops.RescanResult{} },
	ctl.LoginMethod:         func() any { return &map[string]string{} },
	ops.ActionPG:            func() any { return &pg.Snapshot{} },
	ops.ActionPGBackups:     func() any { return &[]pg.Backup{} },
	ops.ActionPGBackup:      func() any { return &[]pg.Backup{} },
	ops.ActionPGDrop:        func() any { return new(string) },
	ops.ActionPGDeleteDump:  func() any { return new(string) },
	ops.ActionPubsub:        func() any { return &[]pubsub.App{} },
	ops.ActionPubsubSecret:  func() any { return &ops.PubsubSecret{} },
	ops.ActionPubsubRotate:  func() any { return &ops.PubsubSecret{} },
	ops.ActionPubsubPublish: func() any { return &ops.PubsubPublished{} },
	ops.ActionAdd:           func() any { return &supervisor.Snapshot{} },
	ops.ActionPRDeploy:      func() any { return &ops.PRCopy{} },
	ops.ActionPRClose:       func() any { return &ops.PRCopy{} },
	ops.ActionPRList:        func() any { return &[]ops.PRCopy{} },
	ops.ActionEvents:        func() any { return &events.Summary{} },
	ops.ActionEventsLatest:  func() any { return &[]events.Event{} },
	ops.ActionEventsFacets:  func() any { return &[]events.Facet{} },
	ops.ActionEventsViews:   func() any { return &ops.EventViewsResult{} },
	ops.ActionEventsFunnel:  func() any { return &events.QueryResult{} },
	ops.ActionEventsQuery:   func() any { return &events.QueryResult{} },
}

// call sends request and decodes the answer into the action's result type.
func call(client ctl.Client, request ctl.Request) (any, error) {
	newResult, ok := results[request.Method]
	if !ok {
		return map[string]any{"ok": true}, client.Call(request, nil)
	}
	target := newResult()
	if err := client.Call(request, target); err != nil {
		return nil, err
	}
	return reflect.ValueOf(target).Elem().Interface(), nil
}

// remote sends one command to the running host over its control socket. Commands that take an
// app default to the current folder's app when run inside one.
func (c CLI) remote(command string, args []string) error {
	if command == "exec" {
		return c.exec(args)
	}
	opts, err := commonArgs(args)
	if err != nil {
		return err
	}
	here := &workdir{explicit: opts.config}
	socket, err := here.socket(opts.socket)
	if err != nil {
		return err
	}
	client := ctl.Client{Socket: socket}
	request, err := c.parseRemote(command, opts, here)
	if err != nil || request.Method == "" {
		return err
	}
	if command == "stop" {
		if stopped, err := c.stopDevSession(here, socket, request.App, opts.json); stopped || err != nil {
			return err
		}
	}
	// A start or restart waits on lifecycle.start (a build, a migration), which the daemon bounds
	// with the step's own timeout; the default socket deadline would cut it off first. A PR deploy
	// fetches and starts a whole copy.
	if request.Method == ops.ActionStart || request.Method == ops.ActionRestart || request.Method == ops.ActionPRDeploy {
		client.Timeout = lifecycleWait
	}
	if request.Method == ops.ActionLogs && opts.follow {
		return c.follow(client, request)
	}
	data, err := call(client, request)
	if err != nil {
		return err
	}
	if opts.json {
		encoded, _ := json.MarshalIndent(data, "", "  ")
		fmt.Fprintln(c.Out, string(encoded))
		return nil
	}
	if command == "hosts" {
		return c.printHosts(data.([]supervisor.Snapshot), request.App)
	}
	return c.printHuman(request.Method, data)
}

// stopDevSession ends the dev session of the folder's own app: in a dev session the app is the
// session, so `dboss app stop` stops the whole process (apps included) rather than leaving an empty
// daemon behind. It reports false outside a dev folder, for another app, or for a socket that is
// not the folder's own (a deployed app folder reaches the host session).
func (c CLI) stopDevSession(here *workdir, socket, app string, jsonOutput bool) (bool, error) {
	_, cfg, err := here.load()
	if err != nil || !cfg.Dev() || socket != cfg.Socket || app != filepath.Base(cfg.Dir) {
		return false, nil
	}
	pid, err := ctl.StopOwner(socket, cfg.Defaults.StopTimeout.Value()+10*time.Second)
	if err != nil || pid == 0 {
		return false, err
	}
	if jsonOutput {
		encoded, _ := json.Marshal(map[string]any{"ok": true, "stopped_session": pid})
		fmt.Fprintln(c.Out, string(encoded))
		return true, nil
	}
	fmt.Fprintf(c.Out, "stopped the dev session of %s (pid %d)\n", app, pid)
	return true, nil
}

// parseRemote turns a command line into its control request. An empty Method means the command
// already answered on its own, like `pubsub help`.
func (c CLI) parseRemote(command string, opts *remoteOptions, here *workdir) (ctl.Request, error) {
	request := ctl.Request{Method: command}
	var err error
	switch command {
	case "rescan", "ports", ctl.LoginMethod:
		if len(opts.rest) != 0 {
			return request, fmt.Errorf("usage: dboss %s", command)
		}
	case "ls":
		if len(opts.rest) != 0 {
			return request, errors.New("usage: dboss app ls")
		}
	case "hosts":
		if len(opts.rest) > 1 {
			return request, errors.New("usage: dboss app hosts [app]")
		}
		request.Method = ops.ActionList
		if len(opts.rest) == 1 {
			request.App = opts.rest[0]
		}
	case "start", "stop", "restart", "destroy", "status":
		if len(opts.rest) > 1 {
			return request, fmt.Errorf("usage: dboss app %s [app]", command)
		}
		if request.App, err = here.app(opts.rest); err != nil {
			return request, fmt.Errorf("usage: dboss app %s <app> (%w)", command, err)
		}
	case "maintenance":
		rest := opts.rest
		if len(rest) == 0 || len(rest) > 2 || (rest[len(rest)-1] != "on" && rest[len(rest)-1] != "off") {
			return request, errors.New("usage: dboss app maintenance [app] on|off")
		}
		request.On = rest[len(rest)-1] == "on"
		if request.App, err = here.app(rest[:len(rest)-1]); err != nil {
			return request, fmt.Errorf("usage: dboss app maintenance <app> on|off (%w)", err)
		}
	case "logs":
		return c.parseLogs(opts, here)
	case "cron":
		return parseJobs(opts.rest, here, "cron", ops.ActionCron, map[string]string{"run": ops.ActionCronRun})
	case "hooks":
		return parseJobs(opts.rest, here, "hooks", ops.ActionHook, map[string]string{"run": ops.ActionHookRun})
	case "audit":
		return c.parseAudit(opts.rest)
	case "pg":
		return c.parsePG(opts.rest)
	case "pubsub":
		return c.parsePubsub(opts.rest, here)
	case "add":
		return c.parseAdd(opts.rest)
	case "pr":
		return c.parsePR(opts.rest, here)
	case "events":
		return c.parseEvents(opts.rest, here)
	}
	return request, nil
}

const eventsUsage = "usage: dboss app events [app] [--filter f] [--since 7d] [--tail n | --facets key | --sql q] | views [app] | funnel [app] <name>"

// parseEvents reads `events [app]` with one of its modes, `events views [app]` and
// `events funnel [app] <name>`.
func (c CLI) parseEvents(args []string, here *workdir) (ctl.Request, error) {
	request := ctl.Request{Method: ops.ActionEvents}
	sub := ""
	if len(args) > 0 && (args[0] == "views" || args[0] == "funnel") {
		sub, args = args[0], args[1:]
	}
	set := flag.NewFlagSet("events", flag.ContinueOnError)
	set.SetOutput(c.Err)
	filter := set.String("filter", "", "event filter")
	since := set.String("since", "", "time range, like 24h or 7d")
	tail := set.Int("tail", 0, "newest events")
	facets := set.String("facets", "", "facet key")
	sql := set.String("sql", "", "DuckDB SQL")
	operands, err := parseSubcommandFlags(set, args)
	if err != nil {
		return request, err
	}
	request.Query = strings.TrimSpace(*filter)
	if *since != "" {
		request.Query = strings.TrimSpace(request.Query + " since=" + *since)
	}
	switch sub {
	case "views":
		request.Method = ops.ActionEventsViews
		if len(operands) > 1 {
			return request, errors.New(eventsUsage)
		}
		request.App, err = here.app(operands)
		return request, err
	case "funnel":
		if len(operands) == 0 || len(operands) > 2 {
			return request, errors.New(eventsUsage)
		}
		request.Method = ops.ActionEventsFunnel
		request.Name = operands[len(operands)-1]
		request.App, err = here.app(operands[:len(operands)-1])
		return request, err
	}
	if len(operands) > 1 {
		return request, errors.New(eventsUsage)
	}
	if request.App, err = here.app(operands); err != nil {
		return request, fmt.Errorf("%s (%w)", eventsUsage, err)
	}
	modes := 0
	for _, set := range []bool{*tail > 0, *facets != "", *sql != ""} {
		if set {
			modes++
		}
	}
	if modes > 1 {
		return request, errors.New("pick one of --tail, --facets and --sql")
	}
	switch {
	case *tail > 0:
		request.Method, request.Lines = ops.ActionEventsLatest, *tail
	case *facets != "":
		request.Method, request.Key = ops.ActionEventsFacets, *facets
		if request.Key == "tags" {
			request.Key = ""
		}
	case *sql != "":
		if request.Query != "" {
			return request, errors.New("--sql runs as written; put the conditions in its WHERE")
		}
		request.Method, request.SQL = ops.ActionEventsQuery, *sql
	}
	return request, nil
}

func (c CLI) parseAdd(args []string) (ctl.Request, error) {
	request := ctl.Request{Method: ops.ActionAdd}
	set := flag.NewFlagSet("add", flag.ContinueOnError)
	set.SetOutput(c.Err)
	name := set.String("name", "", "app name")
	branch := set.String("branch", "", "branch to clone")
	host := set.String("host", "", "host that replaces the app's own")
	operands, err := parseSubcommandFlags(set, args)
	if err != nil {
		return request, err
	}
	if len(operands) != 1 {
		return request, errors.New("usage: dboss app add <git-url> [--name name] [--branch branch] [--host host]")
	}
	request.Repo, request.App, request.Branch, request.Host = operands[0], *name, *branch, *host
	return request, nil
}

const prUsage = "usage: dboss app pr deploy <num_or_hash> [--app app] [--force] | close <num_or_hash> [--app app] | ls [--app app]"

// parsePR reads `pr <command> <num_or_hash> [opts]`. deploy and close default to the current
// folder's app; ls without --app lists the copies of every app.
func (c CLI) parsePR(args []string, here *workdir) (ctl.Request, error) {
	request := ctl.Request{}
	if len(args) == 0 {
		return request, errors.New(prUsage)
	}
	sub := args[0]
	request.Method = map[string]string{"deploy": ops.ActionPRDeploy, "close": ops.ActionPRClose, "ls": ops.ActionPRList}[sub]
	if request.Method == "" {
		return request, errors.New(prUsage)
	}
	set := flag.NewFlagSet("pr "+sub, flag.ContinueOnError)
	set.SetOutput(c.Err)
	app := set.String("app", "", "parent app")
	var force *bool
	if sub == "deploy" {
		force = set.Bool("force", false, "recreate the copy on the same commit")
	}
	operands, err := parseSubcommandFlags(set, args[1:])
	if err != nil {
		return request, err
	}
	if sub == "ls" {
		if len(operands) != 0 {
			return request, errors.New(prUsage)
		}
		request.App = *app
		return request, nil
	}
	if len(operands) != 1 {
		return request, errors.New(prUsage)
	}
	request.Ref = operands[0]
	if force != nil {
		request.Force = *force
	}
	if *app != "" {
		request.App = *app
		return request, nil
	}
	if request.App, err = here.app(nil); err != nil {
		return request, fmt.Errorf("%s (%w)", prUsage, err)
	}
	return request, nil
}

func (c CLI) parseLogs(opts *remoteOptions, here *workdir) (ctl.Request, error) {
	request := ctl.Request{Method: ops.ActionLogs}
	set := flag.NewFlagSet("logs", flag.ContinueOnError)
	set.SetOutput(c.Err)
	lines := set.Int("n", 200, "number of lines")
	follow := set.Bool("f", false, "follow")
	processName := set.String("process", "", "process name")
	search := set.String("search", "", "search the log store")
	level := set.String("level", "", "log level filter")
	channel := set.String("channel", "", "log channel filter")
	operands, err := parseSubcommandFlags(set, opts.rest)
	if err != nil {
		return request, err
	}
	if len(operands) > 1 {
		return request, errors.New("usage: dboss app logs [app] [-f] [-n 200] [--process name] [--search q] [--level l] [--channel c]")
	}
	if request.App, err = here.app(operands); err != nil {
		return request, fmt.Errorf("usage: dboss app logs <app> [-f] [-n 200] [--process name] (%w)", err)
	}
	request.Lines, request.Process = *lines, *processName
	if *follow && opts.json {
		return request, errors.New("--json and -f cannot be combined")
	}
	if *search != "" || *level != "" || *channel != "" {
		if *follow {
			return request, errors.New("-f tails the live files; drop it to search the store")
		}
		request.Method = ops.ActionLogSearch
		request.Query, request.Level, request.Channel = *search, *level, *channel
	}
	opts.follow = *follow
	return request, nil
}

// parseJobs reads `cron|hooks [app]` and `cron|hooks <sub> [app] <name>`: list is the method of
// the bare form, subs the method of each subcommand. The name lands in Job or Hook.
func parseJobs(args []string, here *workdir, command, list string, subs map[string]string) (ctl.Request, error) {
	request := ctl.Request{Method: list}
	if len(args) > 0 {
		if method, ok := subs[args[0]]; ok {
			sub, rest := args[0], args[1:]
			if len(rest) == 0 {
				return request, fmt.Errorf("usage: dboss app %s %s [app] <name>", command, sub)
			}
			request.Method = method
			if command == "cron" {
				request.Job = rest[len(rest)-1]
			} else {
				request.Hook = rest[len(rest)-1]
			}
			var err error
			if request.App, err = here.app(rest[:len(rest)-1]); err != nil {
				return request, fmt.Errorf("usage: dboss app %s %s <app> <name> (%w)", command, sub, err)
			}
			return request, nil
		}
	}
	var err error
	if request.App, err = here.app(args); err != nil {
		return request, fmt.Errorf("usage: dboss app %s <app> (%w)", command, err)
	}
	return request, nil
}

func (c CLI) parseAudit(args []string) (ctl.Request, error) {
	request := ctl.Request{Method: ops.ActionAudit}
	set := flag.NewFlagSet("audit", flag.ContinueOnError)
	set.SetOutput(c.Err)
	app := set.String("app", "", "filter by app")
	actor := set.String("actor", "", "filter by actor")
	action := set.String("action", "", "filter by action")
	lines := set.Int("n", 200, "maximum rows")
	if err := set.Parse(args); err != nil {
		return request, err
	}
	request.App, request.ByActor, request.Action, request.Lines = *app, *actor, *action, *lines
	return request, nil
}

func (c CLI) parsePG(args []string) (ctl.Request, error) {
	var request ctl.Request
	switch {
	case len(args) == 0:
		request.Method = ops.ActionPG
	case args[0] == "backups":
		if len(args) != 1 {
			return request, errors.New("usage: dboss pg backups")
		}
		request.Method = ops.ActionPGBackups
	case args[0] == "backup":
		if len(args) > 2 {
			return request, errors.New("usage: dboss pg backup [database]")
		}
		request.Method = ops.ActionPGBackup
		if len(args) == 2 {
			request.Database = args[1]
		}
	case args[0] == "delete":
		if len(args) != 2 {
			return request, errors.New("usage: dboss pg delete <backup-id>")
		}
		request.Method = ops.ActionPGDeleteDump
		request.BackupID = args[1]
	case args[0] == "drop":
		set := flag.NewFlagSet("pg drop", flag.ContinueOnError)
		set.SetOutput(c.Err)
		confirm := set.String("confirm", "", "repeat the database name to confirm")
		operands, err := parseSubcommandFlags(set, args[1:])
		if err != nil {
			return request, err
		}
		if len(operands) != 1 || *confirm == "" {
			return request, errors.New("usage: dboss pg drop <database> --confirm <database>")
		}
		request.Method = ops.ActionPGDrop
		request.Database, request.Confirm = operands[0], *confirm
	default:
		return request, errors.New("usage: dboss pg [backups | backup [database] | delete <backup-id> | drop <database>]")
	}
	return request, nil
}

func (c CLI) parsePubsub(args []string, here *workdir) (ctl.Request, error) {
	request := ctl.Request{Method: ops.ActionPubsub}
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "help":
		fmt.Fprintln(c.Out, pubsub.Help)
		return ctl.Request{}, nil
	case "rotate", "secret", "publish":
		request.Method = map[string]string{"rotate": ops.ActionPubsubRotate, "secret": ops.ActionPubsubSecret, "publish": ops.ActionPubsubPublish}[sub]
		set := flag.NewFlagSet("pubsub "+sub, flag.ContinueOnError)
		set.SetOutput(c.Err)
		process := set.String("process", "", "web process name when the app serves several hubs")
		var event, data *string
		if sub == "publish" {
			event = set.String("event", "message", "event name")
			data = set.String("data", "", `JSON payload, or - to read stdin`)
		}
		operands, err := parseSubcommandFlags(set, args[1:])
		if err != nil {
			return request, err
		}
		request.Process = *process
		if sub == "publish" {
			if len(operands) == 0 {
				return request, errors.New("usage: dboss app pubsub publish [app] <channel> [--event name] [--data json|-] [--process name]")
			}
			request.Channel, operands = operands[len(operands)-1], operands[:len(operands)-1]
			request.Event = *event
			if request.Data, err = pubsubData(*data, c.In); err != nil {
				return request, err
			}
		}
		if request.App, err = here.app(operands); err != nil {
			return request, fmt.Errorf("usage: dboss app pubsub %s [app] [--process name] (%w)", sub, err)
		}
	default:
		if len(args) > 0 {
			var err error
			if request.App, err = here.app(args); err != nil {
				return request, fmt.Errorf("usage: dboss app pubsub [app] (%w)", err)
			}
		}
	}
	return request, nil
}

// parseSubcommandFlags parses a subcommand's flags wherever they appear among its operands. Go's
// flag package stops at the first operand, so `pg drop db --confirm db` would leave --confirm
// unset even though that is the order the help prints. Operands come back in the order given.
func parseSubcommandFlags(set *flag.FlagSet, args []string) ([]string, error) {
	var operands []string
	for {
		if err := set.Parse(args); err != nil {
			return nil, err
		}
		rest := set.Args()
		if len(rest) == 0 {
			return operands, nil
		}
		operands = append(operands, rest[0])
		args = rest[1:]
	}
}

// pubsubData turns the --data flag into a JSON payload. "-" reads stdin, valid JSON passes
// through, and anything else becomes a JSON string.
func pubsubData(value string, in io.Reader) (json.RawMessage, error) {
	if value == "-" {
		data, err := io.ReadAll(in)
		if err != nil {
			return nil, err
		}
		value = string(data)
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return json.RawMessage("null"), nil
	}
	if json.Valid([]byte(value)) {
		return json.RawMessage(value), nil
	}
	return json.Marshal(value)
}
