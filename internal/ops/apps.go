package ops

import (
	"fmt"
	"strings"
	"time"

	"dboss/internal/config"
	"dboss/internal/diskusage"
	"dboss/internal/fault"
	"dboss/internal/logstore"
	"dboss/internal/supervisor"
)

// Apps returns every app snapshot with its request rates and disk usage filled in.
func (s *Service) Apps() []supervisor.Snapshot {
	snapshots := s.runtime.Snapshots()
	for i := range snapshots {
		s.decorate(&snapshots[i])
	}
	return snapshots
}

func (s *Service) app(name string) (supervisor.Snapshot, error) {
	snapshot, err := s.runtime.Snapshot(name)
	if err != nil {
		return snapshot, err
	}
	s.decorate(&snapshot)
	return snapshot, nil
}

// AppDir is the on-disk folder of one app. The interactive log viewer reads an app's log files
// from it, so it returns the raw snapshot directory without the decorate pass.
func (s *Service) AppDir(name string) (string, error) {
	snapshot, err := s.runtime.Snapshot(name)
	if err != nil {
		return "", err
	}
	if snapshot.Dir == "" {
		return "", fault.Invalidf("unknown app")
	}
	return snapshot.Dir, nil
}

// DiskRefresh measures one app on demand. It only reads the filesystem, so it writes no audit row.
func (s *Service) DiskRefresh(name string) (supervisor.DiskUsage, error) {
	if s.disk == nil {
		return supervisor.DiskUsage{}, fault.Invalidf("disk usage is not enabled")
	}
	usage, err := s.disk.Refresh(name)
	if err != nil {
		return supervisor.DiskUsage{}, err
	}
	return diskUsage(usage), nil
}

// start, stop and restart act on the whole app, or on one of its processes when one is named.
func (s *Service) start(name, process string) error {
	if process != "" {
		return s.runtime.StartProcess(name, process)
	}
	return s.runtime.Start(name)
}

func (s *Service) stop(name, process string) error {
	if process != "" {
		return s.runtime.StopProcess(name, process)
	}
	return s.runtime.Stop(name)
}

func (s *Service) restart(name, process string) error {
	if process != "" {
		return s.runtime.RestartProcess(name, process)
	}
	return s.runtime.Restart(name)
}

// destroy removes an app; a parent's PR copies go first, since they are named after it and have no
// use without it.
func (s *Service) destroy(name string) error {
	// Only a destroy that can succeed takes the copies along; the runtime reports the rest.
	if snapshot, err := s.runtime.Snapshot(name); err == nil && snapshot.Deletable {
		cfg := s.runtime.HostConfig()
		for _, pr := range copyNames(cfg, name) {
			lock := s.appLock(pr)
			lock.Lock()
			err := s.removeCopy(cfg, pr)
			lock.Unlock()
			if err != nil {
				return fmt.Errorf("destroy PR copy %s: %w", pr, err)
			}
		}
	}
	if err := s.runtime.Destroy(name); err != nil {
		return err
	}
	if s.pubsub != nil {
		s.pubsub.Reconcile(s.runtime.Snapshots())
	}
	return nil
}

func (s *Service) maintenance(name string, on bool) error {
	return s.runtime.SetMaintenance(name, on)
}

// logs tails each process's output. The live file only holds what ingest has not sealed yet (a
// few seconds), so the tail starts with the newest stdout rows already in the log store.
func (s *Service) logs(name, process string, lines int) (map[string][]string, error) {
	if lines <= 0 {
		lines = supervisor.LogTailLines
	}
	live, err := s.runtime.Logs(name, process, lines)
	if err != nil || s.store == nil {
		return live, err
	}
	for instance, recent := range live {
		rows, err := s.store.SearchLogs(name, logstore.LogFilter{Channel: "stdout:" + instance, Limit: lines})
		if err != nil {
			return nil, err
		}
		var merged []string
		for i := len(rows) - 1; i >= 0; i-- {
			merged = append(merged, strings.Split(rows[i].Raw, "\n")...)
		}
		merged = append(merged, recent...)
		live[instance] = merged[max(0, len(merged)-lines):]
	}
	return live, nil
}

func (s *Service) ports() map[string]int { return s.runtime.Ports() }

// cron lists the scheduled jobs of one app from its live snapshot.
func (s *Service) cron(name string) ([]supervisor.CronSnapshot, error) {
	snapshot, err := s.runtime.Snapshot(name)
	if err != nil {
		return nil, err
	}
	return snapshot.Cron, nil
}

// runCron starts one scheduled job now.
func (s *Service) runCron(name, job string) error { return s.runtime.RunCron(name, job) }

// Hooks lists an app's deploy hooks with their effective secrets.
func (s *Service) Hooks(name string) ([]supervisor.HookInfo, error) { return s.runtime.Hooks(name) }

// runHook starts one deploy hook now.
func (s *Service) runHook(name, hook string) error { return s.runtime.RunHook(name, hook) }

// PRHookToken returns the token a ping to an app's pr webhook must present; an app without
// `hooks: {pr: true}` has no such hook.
func (s *Service) PRHookToken(name string) (string, error) {
	snapshot, err := s.runtime.Snapshot(name)
	if err != nil || !snapshot.PRHook {
		return "", fault.Invalidf("unknown hook %q", config.PRHook)
	}
	return s.WebhookToken(), nil
}

// DbossToken is tokens.dboss of the live host config: the admin credential of /api, which hook
// pings and /metrics accept too. Empty refuses the API.
func (s *Service) DbossToken() string { return s.runtime.HostConfig().Tokens.Dboss }

// WebhookToken is the lower token hook pings and /metrics present, read live like DbossToken.
func (s *Service) WebhookToken() string { return s.runtime.HostConfig().Tokens.WebhookToken() }

// HostPages is the host's pages folder from the live host config.
func (s *Service) HostPages() string { return s.runtime.HostConfig().Pages }

// HookToken returns the token a ping to one app hook must present.
func (s *Service) HookToken(name, hook string) (string, error) {
	return s.runtime.HookToken(name, hook)
}

// exec runs one command in the app's environment and returns its combined output.
func (s *Service) exec(name string, argv []string, timeout time.Duration) (supervisor.ExecResult, error) {
	return s.runtime.Exec(name, argv, timeout)
}

// RestartRequired lists the host keys whose value on disk differs from the running session.
func (s *Service) RestartRequired() []string { return s.runtime.RestartRequired() }

// Booted reports whether the apps were started; a hand-run session holds them until ENTER.
func (s *Service) Booted() bool { return s.runtime.Booted() }

// rescan reloads the apps and reports the invalid ones and the host keys waiting for a restart,
// so every transport answers with the same shape.
func (s *Service) rescan() (RescanResult, error) {
	invalid, err := s.runtime.Rescan()
	if s.pg != nil {
		// postgres is a host key that hot-reloads, so a rescan re-applies it like a config save.
		s.pg.Apply(s.runtime.HostConfig())
	}
	if s.pubsub != nil {
		s.pubsub.Reconcile(s.runtime.Snapshots())
	}
	result := RescanResult{Apps: s.Apps(), Invalid: messages(invalid), RestartRequired: s.runtime.RestartRequired()}
	return result, err
}

// decorate adds what the supervisor does not know about an app: how many requests it answered,
// what it occupies on disk and what its Docker containers use. Every source is optional and a
// missing one leaves the zero value.
func (s *Service) decorate(snapshot *supervisor.Snapshot) {
	if s.store != nil {
		s.withRates(snapshot)
		if count, err := s.UnresolvedExceptions(snapshot.Name); err == nil {
			snapshot.Exceptions = count
		}
	}
	if s.disk != nil {
		if usage, ok := s.disk.Usage(snapshot.Name); ok {
			snapshot.Disk = diskUsage(usage)
		}
	}
	if s.containers != nil {
		s.containers.Add(snapshot)
	}
	if s.appScheme != "" {
		for _, web := range snapshot.WebProcesses {
			if url := config.WebURL(s.appScheme, s.appPort, web.CanonicalHost, web.Hosts); url != "" {
				snapshot.URLs = append(snapshot.URLs, supervisor.WebURL{Process: web.Name, URL: url})
			}
		}
	}
}

func (s *Service) withRates(snapshot *supervisor.Snapshot) {
	rates, err := s.store.Rates(snapshot.Name)
	if err != nil {
		return
	}
	snapshot.RequestRates = supervisor.RequestRates{LastMinute: rates.LastMinute, LastHour: rates.LastHour, LastDay: rates.LastDay}
}

func diskUsage(usage diskusage.Usage) supervisor.DiskUsage {
	return supervisor.DiskUsage{AppBytes: usage.AppBytes, LogBytes: usage.LogBytes, TotalBytes: usage.TotalBytes, MeasuredAt: usage.MeasuredAt}
}

func messages(failures []error) []string {
	result := make([]string, len(failures))
	for i, err := range failures {
		result[i] = err.Error()
	}
	return result
}
