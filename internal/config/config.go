package config

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"time"

	"dboss/internal/notify"
)

// Config is the root config: a host (dboss-server.yaml) that runs the apps found in Apps, or a
// single app (dboss.yaml, App set).
type Config struct {
	SourcePath string `yaml:"-" json:"-"`
	Dir        string `yaml:"-" json:"-"`
	App        *App   `yaml:"-" json:"-"`
	Apps       string `yaml:"apps" json:"apps"`
	// RuntimeDir holds everything dboss writes: StateDir, LogDir and Socket are derived from it.
	RuntimeDir string `yaml:"dir" json:"dir"`
	StateDir   string `yaml:"-" json:"state_dir"`
	LogDir     string `yaml:"-" json:"log_dir"`
	Socket     string `yaml:"-" json:"socket"`
	Ports      [2]int `yaml:"ports" json:"ports"`
	// ConsolePort is the loopback port the console is bound to; daemon.Build sets it.
	ConsolePort int `yaml:"-" json:"-"`
	// Local marks a hand-run terminal session, whose console admits loopback requests without a
	// session. daemon.Build sets it from the terminal signal, so it is never true under systemd.
	Local          bool       `yaml:"-" json:"-"`
	LogLevel       string     `yaml:"log_level" json:"log_level"`
	AuditRetention Duration   `yaml:"audit_retention" json:"audit_retention"`
	MaintenanceAt  string     `yaml:"maintenance_at" json:"maintenance_at"`
	DiskAlert      int        `yaml:"disk_alert" json:"disk_alert"`
	AuthCogRealm   string     `yaml:"authcog_realm" json:"authcog_realm"`
	Tokens         Tokens     `yaml:"tokens" json:"tokens"`
	Proxy          Proxy      `yaml:"proxy" json:"proxy"`
	Management     Management `yaml:"management" json:"management"`
	Defaults       Defaults   `yaml:"defaults" json:"defaults"`
	Notify         Notify     `yaml:"notify" json:"notify"`
	Postgres       Postgres   `yaml:"postgres" json:"postgres"`
	// HostHooks and Pages are the host-level hooks: and pages: of the root file. They share their
	// key with the app file, so Parse copies them out of the embedded appFile.
	HostHooks map[string]Hook `yaml:"-" json:"-"`
	Pages     string          `yaml:"-" json:"pages"`
}

// Tokens are the credentials of the host. Github is outbound: a pull hook and a preview checkout
// use it for a private repository. Dboss is inbound and grants every action; Webhook is the
// lower one hook pings and /metrics present (see WebhookToken).
type Tokens struct {
	Github  string `yaml:"github" json:"-"`
	Dboss   string `yaml:"dboss" json:"-"`
	Webhook string `yaml:"webhook" json:"-"`
}

// WebhookToken is the token hook pings and /metrics present: tokens.webhook when set, else one
// derived from tokens.dboss with HMAC-SHA256. A leaked webhook URL or scrape config then never
// carries the admin token, and the derivation cannot be turned back into it. Empty when neither
// is set.
func (t Tokens) WebhookToken() string {
	if t.Webhook != "" || t.Dboss == "" {
		return t.Webhook
	}
	mac := hmac.New(sha256.New, []byte(t.Dboss))
	mac.Write([]byte("dboss-webhook"))
	return hex.EncodeToString(mac.Sum(nil))
}

// Proxy has one listener per Listen address; every listener serves the same routing.
type Proxy struct {
	Listen List `yaml:"listen" json:"listen"`
	// Cloudflare accepts connections from Cloudflare's published ranges (and loopback) only. The
	// client address of such a connection is CF-Connecting-IP whether or not this is set.
	Cloudflare bool     `yaml:"cloudflare" json:"cloudflare"`
	TLS        ProxyTLS `yaml:"tls" json:"tls"`
	Timeout    Duration `yaml:"timeout" json:"timeout"`
}

// ProxyTLS terminates HTTPS on the box. An empty listen disables it. Certs are certificate files
// served for the hostnames they cover, such as a Cloudflare Origin CA certificate behind Full
// (strict); every other hostname of the current apps and the console gets an ACME certificate on
// demand, cached under state_dir.
type ProxyTLS struct {
	Listen string    `yaml:"listen" json:"listen"`
	Email  string    `yaml:"email" json:"email"`
	Certs  []TLSCert `yaml:"certs" json:"certs"`
}

func (t ProxyTLS) Enabled() bool { return t.Listen != "" }

// TLSCert is one PEM certificate chain and its private key; Parse resolves both paths against
// the config directory.
type TLSCert struct {
	Cert string `yaml:"cert" json:"cert"`
	Key  string `yaml:"key" json:"key"`
}

// Load reads the pair and refuses a certificate that names no hostname or has expired, so
// dboss check and the listener agree on what is served.
func (c TLSCert) Load() (tls.Certificate, error) {
	pair, err := tls.LoadX509KeyPair(c.Cert, c.Key)
	if err != nil {
		return tls.Certificate{}, err
	}
	if len(pair.Leaf.DNSNames) == 0 {
		return tls.Certificate{}, fmt.Errorf("%s names no hostname", c.Cert)
	}
	if time.Now().After(pair.Leaf.NotAfter) {
		return tls.Certificate{}, fmt.Errorf("%s expired on %s", c.Cert, pair.Leaf.NotAfter.Format(time.DateOnly))
	}
	return pair, nil
}

// Management is served by the proxy listener; any of the Host names selects the console and
// signs in through AuthCog. Listen addresses serve it directly, whatever the Host header, and
// sign in with Password.
type Management struct {
	Host     List   `yaml:"host" json:"host"`
	Admins   List   `yaml:"admins" json:"admins"`
	Listen   List   `yaml:"listen" json:"listen"`
	Password string `yaml:"password" json:"password"`
}

func (m Management) Enabled() bool { return len(m.Host) > 0 }

// ConsoleEnabled reports whether the console is served at all. A host serves it when it names a
// hostname or a listen address; a dev session always gets it, on its loopback port, with no
// management block.
func (c Config) ConsoleEnabled() bool {
	return c.Management.Enabled() || len(c.Management.Listen) > 0 || c.Dev()
}

// ConsoleURL is the console as something can reach it: the public management URL when one is
// configured, else the loopback port of a dev session once it is bound, else empty. Hook URLs
// are built from it.
func (c Config) ConsoleURL() string {
	if url := c.Management.PublicURL(); url != "" {
		return url
	}
	if !c.Dev() || c.ConsolePort == 0 {
		return ""
	}
	return "http://127.0.0.1:" + strconv.Itoa(c.ConsolePort)
}

// PublicURL is the address operators open and the base of the hook ping URLs: https on the first
// management host.
func (m Management) PublicURL() string {
	if len(m.Host) == 0 {
		return ""
	}
	return "https://" + m.Host[0]
}

// Notify posts runtime events to one operator webhook. An empty URL disables it; the payload
// shape follows the webhook's host.
type Notify struct {
	URL     string            `yaml:"url" json:"url"`
	Events  List              `yaml:"events" json:"events"`
	Headers map[string]string `yaml:"headers" json:"headers"`
}

func Default() Config {
	return Config{
		Apps:           "./apps",
		RuntimeDir:     "./.dboss",
		Ports:          [2]int{3100, 3990},
		LogLevel:       "info",
		AuditRetention: Duration(8760 * time.Hour),
		MaintenanceAt:  "04:10",
		DiskAlert:      90,
		AuthCogRealm:   "auth.authcog.com",
		Proxy:          Proxy{Listen: List{":80"}, Timeout: Duration(60 * time.Second)},
		Defaults:       Defaults{Process: Process{Health: "tcp", LivenessInterval: Duration(10 * time.Second), HealthTimeout: Duration(60 * time.Second), UnhealthyThreshold: 3, StopTimeout: Duration(20 * time.Second), StopSignal: "TERM", Restart: "on-failure", MaxRestarts: 5, LogRetention: Duration(336 * time.Hour), StdoutRetention: Duration(3 * time.Hour), MaxDBSize: Size(100 << 20), TmpClean: Duration(7 * 24 * time.Hour), Env: map[string]string{}}, Web: Web{Static: DefaultStatic, StaticImmutable: List{"/assets/"}, StaticExtensions: List{"css", "js", "mjs", "map", "json", "txt", "xml", "ico", "png", "jpg", "jpeg", "gif", "svg", "webp", "avif", "woff", "woff2", "ttf", "otf", "eot", "mp4", "webm", "mp3", "pdf", "wasm", "webmanifest"}, BasicAuth: map[string]string{}, Headers: map[string]string{}, Alerts: Alerts{ErrorRate: 10}, Events: Events{Retention: Duration(365 * 24 * time.Hour)}, RateLimit: RateLimit{Window: Duration(time.Minute)}, Backup: Backup{Enabled: true, Rotation: "week"}, SessionTTL: Duration(7 * 24 * time.Hour)}},
		Notify:         Notify{Events: List(slices.Clone(notify.Events)), Headers: map[string]string{}},
		Postgres:       Postgres{Enabled: true},
		Pages:          DefaultPages,
	}
}

// RestartRequired lists the host keys that differ between the config a session started with and
// a freshly loaded one. Everything else applies live through rescan.
func RestartRequired(old, current Config) []string {
	var keys []string
	for _, key := range []struct {
		name    string
		changed bool
	}{
		{"apps", old.Apps != current.Apps},
		{"dir", old.RuntimeDir != current.RuntimeDir},
		{"ports", old.Ports != current.Ports},
		{"log_level", old.LogLevel != current.LogLevel},
		{"audit_retention", old.AuditRetention != current.AuditRetention},
		{"maintenance_at", old.MaintenanceAt != current.MaintenanceAt},
		{"authcog_realm", old.AuthCogRealm != current.AuthCogRealm},
		{"proxy", !reflect.DeepEqual(old.Proxy, current.Proxy)},
		{"management", !reflect.DeepEqual(old.Management, current.Management)},
		{"notify", !reflect.DeepEqual(old.Notify, current.Notify)},
	} {
		if key.changed {
			keys = append(keys, key.name)
		}
	}
	return keys
}
