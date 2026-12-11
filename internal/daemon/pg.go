package daemon

import (
	"dboss/internal/pg"
	"dboss/internal/supervisor"
)

// pgApps hands the PostgreSQL service every app's db.pg database with its resolved backup
// settings, read from the live snapshots so the daily dump follows each rescan.
type pgApps struct {
	snapshots interface{ Snapshots() []supervisor.Snapshot }
}

func (p pgApps) AppDatabases() []pg.AppDatabase {
	var out []pg.AppDatabase
	for _, snapshot := range p.snapshots.Snapshots() {
		if snapshot.Database != "" {
			out = append(out, pg.AppDatabase{App: snapshot.Name, Database: snapshot.Database, Backup: snapshot.Web.Backup})
		}
	}
	return out
}
