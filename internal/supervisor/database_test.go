package supervisor

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeDatabases answers the db step without a server and counts the provisioning calls.
type fakeDatabases struct {
	err     error
	ensured []string
}

func (f *fakeDatabases) Ensure(_ context.Context, app, database string) (map[string]string, error) {
	f.ensured = append(f.ensured, app+"/"+database)
	if f.err != nil {
		return nil, f.err
	}
	return f.Env(database)
}

func (f *fakeDatabases) Env(database string) (map[string]string, error) {
	return map[string]string{"PGDATABASE": database, "PGPORT": "5432", "DATABASE_URL": "postgres://" + database}, nil
}

func TestDatabaseStepRunsBeforeCreateAndFeedsItsEnv(t *testing.T) {
	manager, trace, _ := lifecycleManager(t, [2]int{34100, 34120}, "autostart: false\ndb:\n  pg: demo_db\nlifecycle:\n  create: echo create $PGDATABASE >> TRACE\n")
	databases := &fakeDatabases{}
	manager.SetDatabases(databases)
	if err := manager.Start("demo"); err != nil {
		t.Fatal(err)
	}
	waitForSupervisorState(t, manager, Running)
	if got := readTrace(t, trace); got != "create demo_db" {
		t.Fatalf("create saw %q, want the database env", got)
	}
	if len(databases.ensured) != 1 || databases.ensured[0] != "demo/demo_db" {
		t.Fatalf("ensured = %v", databases.ensured)
	}
	result, err := manager.Exec("demo", []string{"sh", "-c", "echo $DATABASE_URL"}, 0)
	if err != nil || strings.TrimSpace(result.Output) != "postgres://demo_db" {
		t.Fatalf("exec env = %q, %v", result.Output, err)
	}
}

func TestFailedDatabaseStepCrashesTheStart(t *testing.T) {
	manager, trace, _ := lifecycleManager(t, [2]int{34120, 34140}, "autostart: false\ndb:\n  pg: demo_db\nlifecycle:\n  create: echo create >> TRACE\n")
	manager.SetDatabases(&fakeDatabases{err: errors.New("role demo_db belongs to app other")})
	if err := manager.Start("demo"); err != nil {
		t.Fatal(err)
	}
	waitForSupervisorState(t, manager, Crashed)
	snapshot, _ := manager.Snapshot("demo")
	if !strings.Contains(snapshot.Error, "db.pg demo_db: role demo_db belongs to app other") {
		t.Fatalf("error = %q", snapshot.Error)
	}
	if got := readTrace(t, trace); got != "" {
		t.Fatalf("create ran after a failed db step: %q", got)
	}
}

func TestDatabaseStepWithoutProvisionerFails(t *testing.T) {
	manager, _, _ := lifecycleManager(t, [2]int{34140, 34160}, "autostart: false\ndb:\n  pg: demo_db\n")
	if err := manager.Start("demo"); err != nil {
		t.Fatal(err)
	}
	waitForSupervisorState(t, manager, Crashed)
	snapshot, _ := manager.Snapshot("demo")
	if !strings.Contains(snapshot.Error, errNoDatabases.Error()) {
		t.Fatalf("error = %q", snapshot.Error)
	}
}
