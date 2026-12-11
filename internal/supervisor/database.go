package supervisor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"dboss/internal/apps"
	"dboss/internal/logx"
	"dboss/internal/sandbox"
)

// Databases sets up an app's db.pg database and hands out its connection environment.
// pg.Service implements it; a session without one fails every start of an app with db.pg.
type Databases interface {
	// Ensure creates the role and the database when missing, checks the role can log in and
	// returns the environment. It may talk to the server, so it never runs on an app goroutine.
	Ensure(ctx context.Context, app, database string) (map[string]string, error)
	// Env returns the environment of a database Ensure has set up, without the network.
	Env(database string) (map[string]string, error)
}

// databaseTimeout bounds the db step: detecting the server, provisioning and the login check.
const databaseTimeout = time.Minute

var errNoDatabases = errors.New("this session has no PostgreSQL service")

// SetDatabases attaches the db.pg provisioner. Call it before Boot.
func (m *Manager) SetDatabases(databases Databases) {
	m.databasesMu.Lock()
	m.databases = databases
	m.databasesMu.Unlock()
}

// provisioner is the attached provisioner, or nil. It has its own lock because app goroutines
// read it while the manager may hold m.mu waiting on them.
func (m *Manager) provisioner() Databases {
	m.databasesMu.RLock()
	defer m.databasesMu.RUnlock()
	return m.databases
}

// databaseEnv is the db.pg environment for a command run outside an app goroutine (exec, the
// destroy step): nil when the app has no database.
func (m *Manager) databaseEnv(spec *apps.App) (map[string]string, error) {
	if spec.Config.DB.PG == "" {
		return nil, nil
	}
	provider := m.provisioner()
	if provider == nil {
		return nil, errNoDatabases
	}
	return provider.Env(spec.Config.DB.PG)
}

func (a *appRuntime) provisioner() Databases {
	if a.databases == nil {
		return nil
	}
	return a.databases()
}

// ensureDatabase runs the db step off the app goroutine; databaseReady goes on with the start
// once it answers. The start's sequence number travels with the answer, so a stop and a new start
// meanwhile drop it.
func (a *appRuntime) ensureDatabase() {
	seq, app, database, provider := a.startSeq, a.spec.Name, a.spec.Config.DB.PG, a.provisioner()
	go func() {
		env, err := map[string]string(nil), errNoDatabases
		if provider != nil {
			ctx, cancel := context.WithTimeout(a.ctx, databaseTimeout)
			env, err = provider.Ensure(ctx, app, database)
			cancel()
		}
		a.sendEvent(processEvent{kind: "database", seq: seq, database: database, env: env, err: err})
	}()
}

// databaseReady keeps the answer of the db step and moves the start on, or crashes it.
func (a *appRuntime) databaseReady(event processEvent) {
	if a.state != Starting || event.seq != a.startSeq {
		return
	}
	if event.err != nil {
		a.lastErrorProcess = stepName("db")
		_ = a.failStart(fmt.Errorf("db.pg %s: %w", event.database, event.err))
		return
	}
	a.dbName, a.dbEnv = event.database, event.env
	logx.Infof("%s: database %s ready", a.spec.Name, event.database)
	_ = a.continueStart("db")
}

// databaseEnv is the db.pg environment of the app's commands: the db step's answer, else the
// provisioner's (a cron job or a hook that runs before the app's first start).
func (a *appRuntime) databaseEnv() (map[string]string, error) {
	database := a.spec.Config.DB.PG
	if database == "" {
		return nil, nil
	}
	if a.dbName == database && a.dbEnv != nil {
		return a.dbEnv, nil
	}
	provider := a.provisioner()
	if provider == nil {
		return nil, errNoDatabases
	}
	return provider.Env(database)
}

// allowDatabase lets a sandboxed command connect to its database's port.
func allowDatabase(policy *sandbox.Policy, env map[string]string) {
	if policy == nil || env == nil {
		return
	}
	if port, err := strconv.Atoi(env["PGPORT"]); err == nil && !slices.Contains(policy.Connect, port) {
		policy.Connect = append(slices.Clone(policy.Connect), port)
	}
}
