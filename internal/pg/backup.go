package pg

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"dboss/internal/fault"
	"dboss/internal/humanize"
	"dboss/internal/logx"
	"dboss/internal/notify"
	"dboss/internal/s3"

	"github.com/jackc/pgx/v5"
)

// Backups always land under <config dir>/pg_backup/<database>/ and follow one daily schedule; only
// the per-database rotation window is configurable.
const (
	backupDirName = "pg_backup"
	backupAt      = "04:00"
	backupTimeout = time.Hour
)

// upload sends a finished dump to its bucket; a variable so tests can stand in for the bucket.
var upload = s3.Put

// Backups lists every recorded dump, newest first.
func (s *Service) Backups() []Backup { return s.catalog.list() }

// BackupFile returns a recorded dump and its path on disk, for the console download. The archive
// is handed out exactly as it was written.
func (s *Service) BackupFile(id string) (Backup, string, error) {
	entry, ok := s.catalog.get(id)
	if !ok {
		return Backup{}, "", fault.Invalidf("unknown backup %q", id)
	}
	if entry.Status != "ok" {
		return Backup{}, "", fmt.Errorf("backup %q did not complete", id)
	}
	path, err := fetch(entry)
	if err != nil {
		return Backup{}, "", err
	}
	return entry, path, nil
}

// fetch returns the dump's path on disk, or an error when the file is gone.
func fetch(entry Backup) (string, error) {
	if entry.LocalPath == "" {
		return "", fmt.Errorf("backup %q has no local file", entry.ID)
	}
	if _, err := os.Stat(entry.LocalPath); err != nil {
		return "", fmt.Errorf("backup %q is missing from %s", entry.ID, entry.LocalPath)
	}
	return entry.LocalPath, nil
}

// DeleteBackup removes one recorded dump from disk and the catalog.
func (s *Service) DeleteBackup(id string) error {
	entry, ok := s.catalog.get(id)
	if !ok {
		return fault.Invalidf("unknown backup %q", id)
	}
	if entry.LocalPath != "" {
		if err := os.Remove(entry.LocalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return s.catalog.forget(map[string]bool{id: true})
}

// BackupAll dumps every selected database: the apps' db.pg databases with backup on and the host's
// postgres.backups. It returns the first error but always attempts every database, so one failure
// does not skip the rest.
func (s *Service) BackupAll(ctx context.Context) error {
	s.mu.RLock()
	enabled := s.opts.postgres.Enabled
	s.mu.RUnlock()
	if !enabled {
		return errors.New("postgres is disabled")
	}
	if _, err := s.connection(ctx); err != nil {
		return err
	}
	plans := s.plans()
	if len(plans) == 0 {
		return fault.Invalidf("no databases are selected for backup")
	}
	var firstErr error
	for _, database := range sortedDatabases(plans) {
		if _, err := s.BackupDatabase(ctx, database, false); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	s.prune()
	return firstErr
}

// BackupDatabase dumps one database as a zip of a plain-SQL pg_dump. manual marks the entry as
// exempt from rotation. A second call for a database already running is refused.
func (s *Service) BackupDatabase(ctx context.Context, database string, manual bool) (Backup, error) {
	s.mu.Lock()
	if s.running[database] {
		s.mu.Unlock()
		return Backup{}, fault.Invalidf("%s: a backup is already running", database)
	}
	s.running[database] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, database)
		s.mu.Unlock()
	}()

	connConfig, err := s.connection(ctx)
	if err != nil {
		return Backup{}, err
	}
	s.mu.RLock()
	opts := s.opts
	s.mu.RUnlock()
	return s.runDump(ctx, connConfig, opts, database, manual, s.planFor(database))
}

// runDump is the shared path: dump plain SQL to a temp file, zip it into place, checksum the
// archive, upload it to the plan's bucket and record the result. A failed upload keeps the dump on
// the box and is recorded and notified on its own.
func (s *Service) runDump(ctx context.Context, connConfig *pgx.ConnConfig, opts options, database string, manual bool, target plan) (Backup, error) {
	started := time.Now()
	entry := Backup{Database: database, Time: started.UTC().Format(time.RFC3339), Status: "ok", Manual: manual}

	dir, err := s.dumpDir(opts, database)
	if err != nil {
		return s.failed(entry, started, err)
	}
	name, finalPath := uniqueDump(dir, started)
	entry.ID = name
	temp, err := os.CreateTemp(dir, ".dump-*.sql")
	if err != nil {
		return s.failed(entry, started, err)
	}
	sqlPath := temp.Name()
	_ = temp.Close()
	defer func() { _ = os.Remove(sqlPath) }()

	if err := execDump(ctx, connConfig, database, sqlPath); err != nil {
		return s.failed(entry, started, err)
	}
	if err := zipSQL(sqlPath, finalPath); err != nil {
		return s.failed(entry, started, err)
	}
	size, err := fileSize(finalPath)
	if err != nil {
		return s.failed(entry, started, err)
	}
	sum, err := fileSHA256(finalPath)
	if err != nil {
		return s.failed(entry, started, err)
	}
	entry.Bytes, entry.SHA256, entry.LocalPath = size, sum, finalPath
	if target.s3.Configured() {
		key := objectKey(target.s3.Prefix, rotationFolder(target.rotation, manual), hostName(), database, name)
		if err := upload(ctx, target.s3, key, finalPath, sum, size); err != nil {
			entry.RemoteError = err.Error()
			logx.Warnf("postgres backup: %s: %v", database, err)
			s.sink.Send(notify.Event{Type: notify.BackupFailed, App: database, Error: "upload: " + err.Error(), Time: time.Now()})
		} else {
			entry.Remote = "s3://" + target.s3.Bucket + "/" + key
		}
	}
	entry.DurationMS = time.Since(started).Milliseconds()
	if err := s.catalog.record(entry); err != nil {
		return entry, err
	}
	logx.Infof("postgres backup: %s %s %s", database, humanize.Bytes(size), started.UTC().Format(time.RFC3339))
	return entry, nil
}

// dumpDir is the per-database directory the dump lives in: <config dir>/pg_backup/<database>.
func (s *Service) dumpDir(opts options, database string) (string, error) {
	dir := filepath.Join(opts.dir, backupDirName, database)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	return dir, nil
}

// execDump runs pg_dump as plain SQL into path. The dump keeps schema, data, functions, triggers
// and core objects, without the ownership, ACLs, comments, tablespace or replication metadata that
// would not load on another box. The connection password travels in the environment, never argv.
func execDump(ctx context.Context, connConfig *pgx.ConnConfig, database, path string) error {
	ctx, cancel := context.WithTimeout(ctx, backupTimeout)
	defer cancel()
	return runClient(ctx, connConfig, "pg_dump",
		"--format=plain",
		"--no-owner", "--no-privileges",
		"--no-comments", "--no-tablespaces", "--no-security-labels",
		"--no-publications", "--no-subscriptions", "--no-table-access-method",
		"--file="+path,
		"--dbname="+databaseConnString(connConfig, database),
	)
}

// runClient runs pg_dump against the server. The password travels in the environment, never
// argv, and a failure reports the tool's first output line.
func runClient(ctx context.Context, connConfig *pgx.ConnConfig, name string, args ...string) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Env = processEnv(connConfig)
	output, err := command.CombinedOutput()
	if err != nil {
		message := firstLine(string(output))
		if message == "" {
			message = err.Error()
		}
		return fmt.Errorf("%s: %s", name, message)
	}
	return nil
}

// zipSQL stores the SQL dump at source in target as a zip archive. The archive holds one entry
// named after the dump file.
func zipSQL(source, target string) error {
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	writer := zip.NewWriter(out)
	entry, err := writer.Create(strings.TrimSuffix(filepath.Base(target), ".zip") + ".sql")
	if err != nil {
		_ = out.Close()
		return err
	}
	src, err := os.Open(source)
	if err != nil {
		_ = out.Close()
		return err
	}
	_, copyErr := io.Copy(entry, src)
	_ = src.Close()
	if copyErr != nil {
		_ = out.Close()
		return copyErr
	}
	if err := writer.Close(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// failed records and notifies about a dump that did not land.
func (s *Service) failed(entry Backup, started time.Time, err error) (Backup, error) {
	entry.Status, entry.Error = "failed", err.Error()
	entry.DurationMS = time.Since(started).Milliseconds()
	_ = s.catalog.record(entry)
	s.sink.Send(notify.Event{Type: notify.BackupFailed, App: entry.Database, Error: err.Error(), Time: time.Now()})
	return entry, err
}

// prune removes scheduled dumps beyond their database's rotation window from disk and the catalog.
// Manual dumps and failed entries are kept for visibility until the catalog cap drops them.
func (s *Service) prune() {
	plans := s.plans()
	now := time.Now()
	entries := s.catalog.list()
	byDatabase := map[string][]Backup{}
	for _, entry := range entries {
		byDatabase[entry.Database] = append(byDatabase[entry.Database], entry)
	}
	keep := map[string]bool{}
	for database, group := range byDatabase {
		window := rotationWindow(plans[database].rotation)
		for id := range keepSet(group, window, now) {
			keep[id] = true
		}
	}
	removed := map[string]bool{}
	for _, entry := range entries {
		if entry.Status != "ok" || keep[entry.ID] {
			continue
		}
		if entry.LocalPath != "" {
			_ = os.Remove(entry.LocalPath)
		}
		removed[entry.ID] = true
	}
	if err := s.catalog.forget(removed); err != nil {
		logx.Warnf("postgres prune: catalog: %v", err)
	}
	if len(removed) > 0 {
		logx.Infof("postgres prune: removed %d old backup(s)", len(removed))
	}
}

func dumpName(at time.Time) string {
	return "BACKUP_" + at.UTC().Format("2006-01-02T15-04-05Z") + ".zip"
}

// uniqueDump names a dump and returns its path. The stamp is second-resolution, so a second dump
// within the same second takes a suffix rather than overwriting the first and stealing its id.
func uniqueDump(dir string, at time.Time) (string, string) {
	name := dumpName(at)
	path := filepath.Join(dir, name)
	for index := 2; ; index++ {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return name, path
		}
		name = fmt.Sprintf("%s_%d.zip", strings.TrimSuffix(dumpName(at), ".zip"), index)
		path = filepath.Join(dir, name)
	}
}

func fileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
