package pg

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"dboss/internal/fault"
	"dboss/internal/logx"
	"dboss/internal/secret"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// An app's db.pg database and its login role share one name. dboss marks both with a comment
// naming the app, so another app, or another box on a shared server, can never take them over.
const (
	markerPrefix = "dboss:"
	// rolesFile keeps the generated password of every role under the runtime state folder.
	rolesFile  = "pg-roles.json"
	rolesGroup = "roles"
)

func marker(app string) string { return markerPrefix + app }

// Ensure makes sure database exists on the server with a login role of the same name that owns
// it, both marked for app, and that the role can log in with the password dboss keeps for it. It
// returns the app's connection environment. It is idempotent: every start of the app runs it.
func (s *Service) Ensure(ctx context.Context, app, database string) (map[string]string, error) {
	if !s.Enabled() {
		return nil, fault.Invalidf("postgres is turned off in the host config (postgres: false)")
	}
	admin, err := s.connection(ctx)
	if err != nil {
		return nil, err
	}
	store, err := s.roleStore()
	if err != nil {
		return nil, err
	}
	password, err := store.Ensure(rolesGroup, database)
	if err != nil {
		return nil, err
	}
	// One provisioning at a time: two apps naming the same database must see each other's marker.
	s.ensureMu.Lock()
	defer s.ensureMu.Unlock()
	conn, err := connect(ctx, admin)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close(ctx) }()
	if err := ensureRole(ctx, conn, app, database, password); err != nil {
		return nil, err
	}
	if err := ensureDatabase(ctx, conn, app, database); err != nil {
		return nil, err
	}
	target := appTarget(admin, database, password)
	if err := target.verify(ctx); err != nil {
		if !isAuthFailure(err) {
			return nil, fmt.Errorf("connect as %s: %w", database, err)
		}
		// The role is ours but its password drifted, e.g. the app moved here from another box
		// that shares the server: the password this box keeps wins.
		if err := setPassword(ctx, conn, database, password); err != nil {
			return nil, err
		}
		if err := target.verify(ctx); err != nil {
			return nil, fmt.Errorf("connect as %s: %w", database, err)
		}
	}
	return target.env(), nil
}

// Env is the connection environment of a database Ensure has set up, from the server already
// resolved and the stored password. It never touches the network, so the supervisor can call it
// for a cron job or a hook on its own goroutine.
func (s *Service) Env(database string) (map[string]string, error) {
	s.mu.RLock()
	enabled, admin := s.opts.postgres.Enabled, s.connConfig
	s.mu.RUnlock()
	if !enabled {
		return nil, fault.Invalidf("postgres is turned off in the host config (postgres: false)")
	}
	if admin == nil {
		return nil, errNoServer
	}
	store, err := s.roleStore()
	if err != nil {
		return nil, err
	}
	password := store.Get(rolesGroup, database)
	if password == "" {
		return nil, fault.Invalidf("database %s is not set up yet: start the app once", database)
	}
	return appTarget(admin, database, password).env(), nil
}

// roleStore opens the password store once; state_dir only changes with a daemon restart.
func (s *Service) roleStore() (*secret.Store, error) {
	s.rolesOnce.Do(func() {
		s.mu.RLock()
		stateDir := s.opts.stateDir
		s.mu.RUnlock()
		s.roles, s.rolesErr = secret.Open(filepath.Join(stateDir, rolesFile))
	})
	return s.roles, s.rolesErr
}

// ensureRole creates the login role with its marker in one transaction, so a role without the
// marker was never dboss's. An unmarked role is refused: taking it over would reset a password
// something else may use.
func ensureRole(ctx context.Context, conn *pgx.Conn, app, role, password string) error {
	var comment *string
	err := conn.QueryRow(ctx, `SELECT shobj_description(oid, 'pg_authid') FROM pg_roles WHERE rolname = $1`, role).Scan(&comment)
	if errors.Is(err, pgx.ErrNoRows) {
		verifier, err := scramVerifier(password)
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, "CREATE ROLE "+ident(role)+" LOGIN PASSWORD "+literal(verifier)); err != nil {
			return fmt.Errorf("create role %s: %w", role, err)
		}
		if _, err := tx.Exec(ctx, "COMMENT ON ROLE "+ident(role)+" IS "+literal(marker(app))); err != nil {
			return fmt.Errorf("mark role %s: %w", role, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		logx.Infof("postgres: created role %s for %s", role, app)
		return nil
	}
	if err != nil {
		return err
	}
	return owned("role", role, app, comment, fmt.Sprintf("COMMENT ON ROLE %s IS '%s' (dboss then resets its password)", role, marker(app)))
}

// ensureDatabase creates the database owned by the role and closes it to every other role. An
// existing unmarked database is adopted when the role already owns it, without touching its
// privileges, since something else may connect to it.
func ensureDatabase(ctx context.Context, conn *pgx.Conn, app, database string) error {
	var owner string
	var comment *string
	err := conn.QueryRow(ctx, `SELECT pg_get_userbyid(datdba), shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = $1`, database).Scan(&owner, &comment)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := joinRole(ctx, conn, database); err != nil {
			return err
		}
		// CREATE DATABASE cannot run in a transaction; a crash before the comment leaves an
		// unmarked database the role owns, which the next start adopts.
		if _, err := conn.Exec(ctx, "CREATE DATABASE "+ident(database)+" OWNER "+ident(database)); err != nil {
			return fmt.Errorf("create database %s: %w", database, err)
		}
		if _, err := conn.Exec(ctx, "REVOKE CONNECT, TEMPORARY ON DATABASE "+ident(database)+" FROM PUBLIC"); err != nil {
			return fmt.Errorf("close database %s: %w", database, err)
		}
		if _, err := conn.Exec(ctx, "COMMENT ON DATABASE "+ident(database)+" IS "+literal(marker(app))); err != nil {
			return fmt.Errorf("mark database %s: %w", database, err)
		}
		logx.Infof("postgres: created database %s for %s", database, app)
		return nil
	}
	if err != nil {
		return err
	}
	if (comment == nil || *comment == "") && owner == database {
		if _, err := conn.Exec(ctx, "COMMENT ON DATABASE "+ident(database)+" IS "+literal(marker(app))); err != nil {
			return fmt.Errorf("mark database %s: %w", database, err)
		}
		logx.Infof("postgres: adopted database %s for %s", database, app)
		return nil
	}
	return owned("database", database, app, comment, fmt.Sprintf("ALTER DATABASE %s OWNER TO %s", database, database))
}

// owned accepts an object marked for app and explains every other case.
func owned(kind, name, app string, comment *string, handOver string) error {
	switch {
	case comment != nil && *comment == marker(app):
		return nil
	case comment != nil && strings.HasPrefix(*comment, markerPrefix):
		return fault.Invalidf("%s %s belongs to app %s", kind, name, strings.TrimPrefix(*comment, markerPrefix))
	case comment == nil || *comment == "":
		return fault.Invalidf("%s %s exists and dboss did not create it; hand it to %s with %s", kind, name, app, handOver)
	}
	return fault.Invalidf("%s %s exists with a comment dboss did not write (%q)", kind, name, *comment)
}

// joinRole lets a non-superuser admin act as role, which CREATE DATABASE ... OWNER needs. A
// CREATEROLE account holds ADMIN on the roles it creates but, since PostgreSQL 16, not SET, so
// the grant is made every time; a grant it already holds only raises a notice.
func joinRole(ctx context.Context, conn *pgx.Conn, role string) error {
	var super bool
	if err := conn.QueryRow(ctx, `SELECT rolsuper FROM pg_roles WHERE rolname = current_user`).Scan(&super); err != nil {
		return err
	}
	if super {
		return nil
	}
	if _, err := conn.Exec(ctx, "GRANT "+ident(role)+" TO CURRENT_USER"); err != nil {
		return fmt.Errorf("grant %s to the dboss user: %w", role, err)
	}
	return nil
}

func setPassword(ctx context.Context, conn *pgx.Conn, role, password string) error {
	verifier, err := scramVerifier(password)
	if err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, "ALTER ROLE "+ident(role)+" WITH LOGIN PASSWORD "+literal(verifier)); err != nil {
		return fmt.Errorf("reset the password of %s: %w", role, err)
	}
	return nil
}

// scramIterations is PostgreSQL's own default for password_encryption = scram-sha-256.
const scramIterations = 4096

// scramVerifier hashes password the way PostgreSQL stores it, so CREATE ROLE and ALTER ROLE never
// put the password itself in a statement the server may log.
func scramVerifier(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, scramIterations, sha256.Size)
	if err != nil {
		return "", err
	}
	clientKey := hmacSHA256(salted, "Client Key")
	storedKey := sha256.Sum256(clientKey)
	serverKey := hmacSHA256(salted, "Server Key")
	encode := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", scramIterations, encode(salt), encode(storedKey[:]), encode(serverKey)), nil
}

func hmacSHA256(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(message))
	return mac.Sum(nil)
}

func ident(name string) string { return pgx.Identifier{name}.Sanitize() }

func literal(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }

// isAuthFailure reports a refused login: a wrong password, or no pg_hba.conf line for it.
func isAuthFailure(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "28P01" || pgErr.Code == "28000")
}

// target is where the app connects: the admin server with the role's own login. A server the
// admin reaches through a Unix socket is handed to the app as 127.0.0.1 on the same port, since
// the stock pg_hba.conf only lets a socket login in as the OS user of the same name.
type target struct {
	host, port, database, user, password, sslmode, sslrootcert string
}

func appTarget(admin *pgx.ConnConfig, database, password string) target {
	host := admin.Host
	if strings.HasPrefix(host, "/") {
		host = "127.0.0.1"
	}
	sslmode := connSetting(admin.ConnString(), "sslmode")
	if sslmode == "" || strings.HasPrefix(admin.Host, "/") {
		sslmode = "prefer"
		if admin.TLSConfig == nil {
			sslmode = "disable"
		}
	}
	return target{host: host, port: strconv.Itoa(int(admin.Port)), database: database, user: database, password: password, sslmode: sslmode, sslrootcert: connSetting(admin.ConnString(), "sslrootcert")}
}

func (t target) env() map[string]string {
	query := url.Values{"sslmode": {t.sslmode}}
	env := map[string]string{
		"PGHOST":     t.host,
		"PGPORT":     t.port,
		"PGDATABASE": t.database,
		"PGUSER":     t.user,
		"PGPASSWORD": t.password,
		"PGSSLMODE":  t.sslmode,
	}
	if t.sslrootcert != "" {
		query.Set("sslrootcert", t.sslrootcert)
		env["PGSSLROOTCERT"] = t.sslrootcert
	}
	link := url.URL{Scheme: "postgres", User: url.UserPassword(t.user, t.password), Host: net.JoinHostPort(t.host, t.port), Path: "/" + t.database, RawQuery: query.Encode()}
	env["DATABASE_URL"] = link.String()
	return env
}

// verify logs in as the app once and disconnects: the start fails here, with the server's
// reason, instead of in the app's first query.
func (t target) verify(ctx context.Context) error {
	settings := map[string]string{"host": t.host, "port": t.port, "dbname": t.database, "user": t.user, "password": t.password, "sslmode": t.sslmode, "sslrootcert": t.sslrootcert}
	connConfig, err := pgx.ParseConfig(formatConnSettings(settings))
	if err != nil {
		return err
	}
	connConfig.ConnectTimeout = connectTimeout
	conn, err := connect(ctx, connConfig)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "SELECT 1")
	return err
}

// connSetting reads one setting from a postgres:// URL or a keyword/value connection string.
func connSetting(connString, key string) string {
	if parsed, err := url.Parse(connString); err == nil && (parsed.Scheme == "postgres" || parsed.Scheme == "postgresql") {
		return parsed.Query().Get(key)
	}
	return parseConnSettings(connString)[key]
}
