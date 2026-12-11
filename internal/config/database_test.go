package config

import (
	"strings"
	"testing"
)

const backupHost = `apps: ./apps
defaults:
  backup:
    s3:
      endpoint: https://fsn1.your-objectstorage.com
      region: fsn1
      bucket: host-backups
      prefix: rudex
      access_key: AKHOST
      secret_key: host-secret
`

func backupDefaults(t *testing.T) Defaults {
	t.Helper()
	cfg, err := Parse([]byte(backupHost), "/srv/dboss-server.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Defaults
}

func TestBackupInheritsHostDefaultsKeyByKey(t *testing.T) {
	defaults := backupDefaults(t)
	if !defaults.Backup.Enabled || defaults.Backup.Rotation != "week" {
		t.Fatalf("host backup = %+v, want enabled with a week rotation", defaults.Backup)
	}
	app, err := ParseApp([]byte("procfile:\n  web: ./server\ndb:\n  pg: shop\nbackup:\n  rotation: month\n  s3:\n    bucket: shop-backups\n"), "app/dboss.yaml", defaults)
	if err != nil {
		t.Fatal(err)
	}
	got := app.Backup
	if !got.Enabled || got.Rotation != "month" || got.S3.Bucket != "shop-backups" {
		t.Fatalf("app backup = %+v", got)
	}
	if got.S3.Endpoint != "https://fsn1.your-objectstorage.com" || got.S3.AccessKey != "AKHOST" || got.S3.SecretKey != "host-secret" || got.S3.Prefix != "rudex" {
		t.Fatalf("app lost the inherited s3 keys: %+v", got.S3)
	}
	if app.DB.PG != "shop" {
		t.Fatalf("db.pg = %q", app.DB.PG)
	}
	if defaults.Backup.S3.Bucket != "host-backups" || defaults.Backup.Rotation != "week" {
		t.Fatalf("host defaults were mutated: %+v", defaults.Backup)
	}
}

func TestBackupFalseTurnsItOffAndKeepsTheBucket(t *testing.T) {
	app, err := ParseApp([]byte("procfile:\n  web: ./server\ndb:\n  pg: preview\nbackup: false\n"), "app/dboss.yaml", backupDefaults(t))
	if err != nil {
		t.Fatal(err)
	}
	if app.Backup.Enabled || app.Backup.S3.Bucket != "host-backups" {
		t.Fatalf("backup: false = %+v", app.Backup)
	}
	host, err := Parse([]byte("apps: ./apps\ndefaults:\n  backup: false\n"), "/srv/dboss-server.yaml")
	if err != nil || host.Defaults.Backup.Enabled {
		t.Fatalf("host backup: false = %+v, %v", host.Defaults.Backup, err)
	}
	on, err := ParseApp([]byte("procfile:\n  web: ./server\nbackup:\n  rotation: month\n"), "app/dboss.yaml", host.Defaults)
	if err != nil || !on.Backup.Enabled {
		t.Fatalf("writing the block must turn it back on: %+v, %v", on.Backup, err)
	}
}

func TestBackupAndDatabaseValidation(t *testing.T) {
	for _, test := range []struct{ name, yaml, want string }{
		{"rotation", "backup:\n  rotation: daily\n", "backup.rotation"},
		{"bucket without keys", "backup:\n  s3:\n    bucket: lonely\n", "also needs endpoint, access_key, secret_key"},
		{"endpoint with a path", "backup:\n  s3:\n    endpoint: https://s3.example.com/bucket\n    bucket: app-backups\n    access_key: a\n    secret_key: b\n", "backup.s3.endpoint"},
		{"bucket name", "backup:\n  s3:\n    endpoint: https://s3.example.com\n    bucket: Bad_Bucket\n    access_key: a\n    secret_key: b\n", "backup.s3.bucket"},
		{"unknown backup key", "backup:\n  keep: 3\n", "unknown key \"keep\""},
		{"unknown s3 key", "backup:\n  s3:\n    token: x\n", "unknown key \"token\""},
		{"database name", "db:\n  pg: My-App\n", "invalid database name"},
		{"reserved database", "db:\n  pg: postgres\n", "reserved"},
		{"unknown db key", "db:\n  mysql: shop\n", "db.mysql"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseApp([]byte("procfile:\n  web: ./server\n"+test.yaml), "app/dboss.yaml", Default().Defaults)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestDatabaseIsAnAppKey(t *testing.T) {
	if _, err := Parse([]byte("apps: ./apps\ndb:\n  pg: shop\n"), "/srv/dboss-server.yaml"); err == nil {
		t.Fatal("db at the top of the host file must be refused")
	}
}
