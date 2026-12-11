package config

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Database is the app's own PostgreSQL database. Before the app's processes start, dboss creates
// a login role and a database named PG on the host server (postgres.dsn), owned by that role,
// and hands every command of the app the connection as DATABASE_URL and the libpq PG* variables.
type Database struct {
	PG string `yaml:"pg" json:"pg,omitempty"`
}

// roleName is what db.pg accepts: an unquoted, lowercase PostgreSQL identifier, so psql and the
// app spell the database and its role the same way.
var roleName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

func validateDatabase(d Database) error {
	if d.PG == "" {
		return nil
	}
	if !roleName.MatchString(d.PG) {
		return &Error{Key: "db.pg", Message: fmt.Sprintf("invalid database name %q", d.PG), Hint: "lowercase letters, digits and _, starting with a letter or _, e.g. myapp"}
	}
	if strings.HasPrefix(d.PG, "pg_") || d.PG == "postgres" || d.PG == "template0" || d.PG == "template1" {
		return keyErr("db.pg", "%q is reserved by PostgreSQL", d.PG)
	}
	return nil
}

// Backup is how an app's db.pg database is backed up: whether it joins the daily dump, how long
// the dumps stay on the box, and the S3-compatible bucket each dump is uploaded to. Like every
// app key it is set under defaults: on the host and overridden key by key in an app file; the
// databases listed in postgres.backups use the host's own value.
type Backup struct {
	Enabled  bool   `yaml:"enabled" json:"enabled"`
	Rotation string `yaml:"rotation" json:"rotation"`
	S3       S3     `yaml:"s3" json:"s3"`
}

// S3 is an S3-compatible bucket (AWS, Hetzner Object Storage, MinIO, R2). An empty bucket
// uploads nothing. SecretKey never leaves the process as JSON, like basic_auth.
type S3 struct {
	Endpoint  string `yaml:"endpoint" json:"endpoint,omitempty"`
	Region    string `yaml:"region" json:"region,omitempty"`
	Bucket    string `yaml:"bucket" json:"bucket,omitempty"`
	Prefix    string `yaml:"prefix" json:"prefix,omitempty"`
	AccessKey string `yaml:"access_key" json:"access_key,omitempty"`
	SecretKey string `yaml:"secret_key" json:"-"`
}

// Configured reports whether dumps are uploaded: a bucket is set (validation makes sure the
// endpoint and both keys are too).
func (s S3) Configured() bool { return s.Bucket != "" }

// backupFields is Backup without its decoder, so the mapping decodes through the struct tags.
type backupFields Backup

// UnmarshalYAML accepts true, false or the mapping. Decoding onto the current value keeps the
// keys the mapping leaves out, so host defaults keep their own defaults key by key.
func (b *Backup) UnmarshalYAML(node *yaml.Node) error {
	enabled, mapping, err := backupNode(node)
	if err != nil || !mapping {
		b.Enabled = enabled
		return err
	}
	b.Enabled = true
	return node.Decode((*backupFields)(b))
}

// BackupOverrides is the backup block as pointers, so an app can set one key, even one key of
// s3, and inherit the rest from the host defaults.
type BackupOverrides struct {
	Enabled  *bool        `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Rotation *string      `yaml:"rotation,omitempty" json:"rotation,omitempty"`
	S3       *S3Overrides `yaml:"s3,omitempty" json:"s3,omitempty"`
}

// S3Overrides is the s3 block as pointers.
type S3Overrides struct {
	Endpoint  *string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	Region    *string `yaml:"region,omitempty" json:"region,omitempty"`
	Bucket    *string `yaml:"bucket,omitempty" json:"bucket,omitempty"`
	Prefix    *string `yaml:"prefix,omitempty" json:"prefix,omitempty"`
	AccessKey *string `yaml:"access_key,omitempty" json:"access_key,omitempty"`
	SecretKey *string `yaml:"secret_key,omitempty" json:"-"`
}

type backupOverrideFields BackupOverrides

// UnmarshalYAML accepts true, false or the mapping, like Backup.
func (b *BackupOverrides) UnmarshalYAML(node *yaml.Node) error {
	enabled, mapping, err := backupNode(node)
	if err != nil {
		return err
	}
	if !mapping {
		b.Enabled = &enabled
		return nil
	}
	if err := node.Decode((*backupOverrideFields)(b)); err != nil {
		return err
	}
	if b.Enabled == nil {
		b.Enabled = &enabled
	}
	return nil
}

// backupKeys and s3Keys are the keys of the mapping forms, checked here because a type with its
// own decoder is a leaf to the schema walk.
var (
	backupKeys = []string{"enabled", "rotation", "s3"}
	s3Keys     = []string{"endpoint", "region", "bucket", "prefix", "access_key", "secret_key"}
)

// backupNode reads the shorthand: a boolean is the switch itself, a mapping means on unless its
// enabled key says otherwise.
func backupNode(node *yaml.Node) (enabled, mapping bool, err error) {
	switch {
	case node.Kind == yaml.ScalarNode && node.Tag == "!!bool":
		return node.Value == "true", false, nil
	case node.Kind == yaml.ScalarNode && node.Tag == "!!null":
		return true, false, nil
	case node.Kind == yaml.MappingNode:
		if err := mappingKeys(node, "backup", backupKeys); err != nil {
			return false, false, err
		}
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value != "s3" {
				continue
			}
			value := node.Content[i+1]
			if value.Kind != yaml.MappingNode {
				return false, false, &Error{Line: value.Line, Key: "backup.s3", Message: "must be a mapping of bucket settings"}
			}
			if err := mappingKeys(value, "backup.s3", s3Keys); err != nil {
				return false, false, err
			}
		}
		return true, true, nil
	}
	return false, false, &Error{Line: node.Line, Key: "backup", Message: "must be true, false or a mapping of backup settings"}
}

func mappingKeys(node *yaml.Node, key string, valid []string) error {
	for i := 0; i+1 < len(node.Content); i += 2 {
		name := node.Content[i]
		known := false
		for _, candidate := range valid {
			known = known || name.Value == candidate
		}
		if !known {
			return &Error{Line: name.Line, Key: key, Message: fmt.Sprintf("unknown key %q", name.Value), Hint: "valid keys here: " + strings.Join(valid, ", ")}
		}
	}
	return nil
}

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func validateBackup(b Backup) error {
	if b.Rotation != "week" && b.Rotation != "month" {
		return keyErr("backup.rotation", "must be week or month, not %q", b.Rotation)
	}
	s3 := b.S3
	if !s3.Configured() {
		return nil
	}
	if !bucketName.MatchString(s3.Bucket) {
		return keyErr("backup.s3.bucket", "invalid bucket name %q", s3.Bucket)
	}
	var missing []string
	for _, field := range []struct{ name, value string }{{"endpoint", s3.Endpoint}, {"access_key", s3.AccessKey}, {"secret_key", s3.SecretKey}} {
		if strings.TrimSpace(field.value) == "" {
			missing = append(missing, field.name)
		}
	}
	if len(missing) > 0 {
		return keyErr("backup.s3", "bucket %q also needs %s", s3.Bucket, strings.Join(missing, ", "))
	}
	endpoint, err := url.Parse(s3.Endpoint)
	if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" || strings.Trim(endpoint.Path, "/") != "" || endpoint.RawQuery != "" {
		return &Error{Key: "backup.s3.endpoint", Message: fmt.Sprintf("invalid endpoint %q", s3.Endpoint), Hint: "an http(s) URL without a path, e.g. https://fsn1.your-objectstorage.com"}
	}
	for _, segment := range strings.Split(strings.Trim(s3.Prefix, "/"), "/") {
		if segment == "." || segment == ".." || strings.ContainsAny(segment, " \t\\") {
			return keyErr("backup.s3.prefix", "invalid prefix %q", s3.Prefix)
		}
	}
	return nil
}
