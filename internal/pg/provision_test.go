package pg

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"dboss/internal/config"
)

func TestAppTargetUsesLoopbackForASocketServer(t *testing.T) {
	env := appTarget(connConfig(t, "host=/var/run/postgresql port=5433 user=dboss"), "shop", "pw-1_x").env()
	want := map[string]string{"PGHOST": "127.0.0.1", "PGPORT": "5433", "PGDATABASE": "shop", "PGUSER": "shop", "PGPASSWORD": "pw-1_x", "PGSSLMODE": "disable"}
	for key, value := range want {
		if env[key] != value {
			t.Errorf("%s = %q, want %q", key, env[key], value)
		}
	}
	link, err := url.Parse(env["DATABASE_URL"])
	if err != nil {
		t.Fatal(err)
	}
	password, _ := link.User.Password()
	if link.Host != "127.0.0.1:5433" || link.Path != "/shop" || link.User.Username() != "shop" || password != "pw-1_x" || link.Query().Get("sslmode") != "disable" {
		t.Fatalf("DATABASE_URL = %q", env["DATABASE_URL"])
	}
}

func TestAppTargetKeepsTheServersTLS(t *testing.T) {
	env := appTarget(connConfig(t, "postgres://admin:x@db.internal:5432/postgres?sslmode=require"), "shop", "pw").env()
	if env["PGHOST"] != "db.internal" || env["PGSSLMODE"] != "require" {
		t.Fatalf("env = %v", env)
	}
	if !strings.Contains(env["DATABASE_URL"], "sslmode=require") || strings.Contains(env["DATABASE_URL"], "admin") {
		t.Fatalf("DATABASE_URL = %q", env["DATABASE_URL"])
	}
}

type fakeApps []AppDatabase

func (f fakeApps) AppDatabases() []AppDatabase { return f }

func TestPlansFollowTheAppsAndLetTheHostListWin(t *testing.T) {
	cfg := config.Default()
	cfg.Postgres.Backups = config.PostgresBackups{"reports": "month", "shared": "week"}
	cfg.Defaults.Backup.S3 = config.S3{Bucket: "host"}
	service := New(cfg, nil)
	on := config.Backup{Enabled: true, Rotation: "month", S3: config.S3{Bucket: "shop"}}
	service.SetApps(fakeApps{
		{App: "shop", Database: "shop", Backup: on},
		{App: "preview", Database: "pr12", Backup: config.Backup{Enabled: false, Rotation: "week"}},
		{App: "both", Database: "shared", Backup: on},
	})
	plans := service.plans()
	if got := sortedDatabases(plans); strings.Join(got, ",") != "reports,shared,shop" {
		t.Fatalf("selected = %v", got)
	}
	if plans["shop"].rotation != "month" || plans["shop"].s3.Bucket != "shop" {
		t.Fatalf("shop plan = %+v", plans["shop"])
	}
	if plans["shared"].rotation != "week" || plans["shared"].s3.Bucket != "host" {
		t.Fatalf("a database in postgres.backups must take the host plan: %+v", plans["shared"])
	}
	if manual := service.planFor("adhoc"); manual.s3.Bucket != "host" {
		t.Fatalf("a manual dump of an unselected database = %+v", manual)
	}
}

func TestObjectKeyStartsWithTheRotationFolder(t *testing.T) {
	if got := objectKey("/rudex/", rotationFolder("month", false), "deb1", "shop", "BACKUP_x.zip"); got != "rudex/month/deb1/shop/BACKUP_x.zip" {
		t.Fatalf("key = %q", got)
	}
	if got := objectKey("", rotationFolder("month", true), "deb1", "shop", "BACKUP_x.zip"); got != "manual/deb1/shop/BACKUP_x.zip" {
		t.Fatalf("manual key = %q", got)
	}
}

// TestEnsureAgainstARealServer runs the db step on the server in DBOSS_TEST_POSTGRES (an admin
// DSN). It creates and drops dboss_test_* roles and databases.
func TestEnsureAgainstARealServer(t *testing.T) {
	dsn := os.Getenv("DBOSS_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("DBOSS_TEST_POSTGRES is not set")
	}
	cfg := config.Default()
	cfg.Postgres.DSN = dsn
	cfg.StateDir = t.TempDir()
	service := New(cfg, nil)
	ctx := context.Background()
	admin, err := service.connection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	// Registered first, so it closes after the cleanup below has dropped what the test made.
	t.Cleanup(func() { _ = conn.Close(ctx) })
	cleanup := func() {
		for _, name := range []string{"dboss_test_shop", "dboss_test_legacy"} {
			_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+ident(name)+" WITH (FORCE)")
			_, _ = conn.Exec(ctx, "DROP ROLE IF EXISTS "+ident(name))
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	env, err := service.Ensure(ctx, "shop", "dboss_test_shop")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := service.Ensure(ctx, "shop", "dboss_test_shop"); err != nil || again["PGPASSWORD"] != env["PGPASSWORD"] {
		t.Fatalf("second ensure = %v, %v", again, err)
	}
	if cached, err := service.Env("dboss_test_shop"); err != nil || cached["DATABASE_URL"] != env["DATABASE_URL"] {
		t.Fatalf("Env = %v, %v", cached, err)
	}
	if _, err := service.Ensure(ctx, "other", "dboss_test_shop"); err == nil || !strings.Contains(err.Error(), "belongs to app shop") {
		t.Fatalf("another app took the database: %v", err)
	}
	// A password that drifted, as after a move from another box, is reset.
	if _, err := conn.Exec(ctx, "ALTER ROLE dboss_test_shop PASSWORD 'drifted'"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ensure(ctx, "shop", "dboss_test_shop"); err != nil {
		t.Fatalf("ensure after a password drift: %v", err)
	}
	if _, err := conn.Exec(ctx, "CREATE ROLE dboss_test_legacy LOGIN"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ensure(ctx, "legacy", "dboss_test_legacy"); err == nil || !strings.Contains(err.Error(), "dboss did not create it") {
		t.Fatalf("an unmarked role was taken over: %v", err)
	}
}
