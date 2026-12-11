package pg

import (
	"os"
	"path"
	"sort"
	"strings"

	"dboss/internal/config"
)

// AppDatabase is one app's db.pg database with the backup settings the app resolved, host
// defaults merged with its own keys.
type AppDatabase struct {
	App      string
	Database string
	Backup   config.Backup
}

// AppSource lists the apps' databases. The daemon adapts the supervisor's snapshots to it, so the
// daily dump follows every rescan without a copy of the app configs.
type AppSource interface {
	AppDatabases() []AppDatabase
}

// SetApps attaches the app list. Without one only postgres.backups is dumped.
func (s *Service) SetApps(source AppSource) {
	s.mu.Lock()
	s.apps = source
	s.mu.Unlock()
}

// plan is how one database is backed up: how long its scheduled dumps stay on the box and the
// bucket every dump is uploaded to.
type plan struct {
	rotation string
	s3       config.S3
}

// plans is the daily selection: every app database whose backup is on, with the app's own
// settings, then postgres.backups with the host's, which wins for a database listed in both.
func (s *Service) plans() map[string]plan {
	s.mu.RLock()
	opts, source := s.opts, s.apps
	s.mu.RUnlock()
	plans := map[string]plan{}
	if source != nil {
		for _, app := range source.AppDatabases() {
			if app.Database != "" && app.Backup.Enabled {
				plans[app.Database] = plan{rotation: app.Backup.Rotation, s3: app.Backup.S3}
			}
		}
	}
	for _, database := range opts.postgres.Backups.Selected() {
		plans[database] = plan{rotation: opts.postgres.Backups.Rotation(database), s3: opts.hostBackup.S3}
	}
	return plans
}

// planFor is the plan of one database; a database outside the selection, dumped by hand, still
// goes to the host bucket.
func (s *Service) planFor(database string) plan {
	if found, ok := s.plans()[database]; ok {
		return found
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return plan{rotation: "week", s3: s.opts.hostBackup.S3}
}

func sortedDatabases(plans map[string]plan) []string {
	names := make([]string, 0, len(plans))
	for name := range plans {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// objectKey is where a dump lands in the bucket: <prefix>/<week|month|manual>/<hostname>/
// <database>/<dump>. The rotation folder comes first, so one lifecycle rule per folder expires
// the copies; dboss itself never deletes from the bucket.
func objectKey(prefix, folder, host, database, name string) string {
	return strings.TrimPrefix(path.Join(strings.Trim(prefix, "/"), folder, host, database, name), "/")
}

// rotationFolder names a dump's folder in the bucket.
func rotationFolder(rotation string, manual bool) string {
	if manual {
		return "manual"
	}
	if rotation == "month" {
		return "month"
	}
	return "week"
}

// hostName is the box's name in object keys, so every box can share one bucket.
func hostName() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "host"
	}
	return name
}
