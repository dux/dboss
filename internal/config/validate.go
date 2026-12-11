package config

import (
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"dboss/internal/events"
	"dboss/internal/notify"
)

func (c Config) Validate() error { return c.validate(c.Dev()) }

func (c Config) validate(hasApp bool) error {
	if c.Apps == "" && !hasApp {
		return &Error{Message: "apps directory or procfile is required"}
	}
	if c.RuntimeDir == "" {
		return keyErr("dir", "is required")
	}
	if err := validateManagement(c.Management, len(c.Proxy.Listen) > 0, hasApp); err != nil {
		return scoped(err, "management")
	}
	if !validHostname(c.AuthCogRealm) {
		return keyErr("authcog_realm", "invalid hostname %q", c.AuthCogRealm)
	}
	if c.Ports[0] < 1 || c.Ports[1] > 65535 || c.Ports[0] > c.Ports[1] {
		return &Error{Key: "ports", Message: fmt.Sprintf("invalid range %v", c.Ports), Hint: "give [first, last] between 1 and 65535, e.g. [3100, 3990]"}
	}
	if err := validateListen("proxy.listen", c.Proxy.Listen, c.Ports); err != nil {
		return err
	}
	if err := validateListen("management.listen", c.Management.Listen, c.Ports); err != nil {
		return err
	}
	if c.Proxy.Timeout <= 0 {
		return keyErr("proxy.timeout", "must be positive")
	}
	if err := validateProxyTLS(c.Proxy.TLS); err != nil {
		return scoped(err, "proxy.tls")
	}
	if err := validateDefaults(c.Defaults); err != nil {
		return scoped(err, "defaults")
	}
	if _, err := time.Parse("15:04", c.MaintenanceAt); err != nil {
		return &Error{Key: "maintenance_at", Message: fmt.Sprintf("invalid time %q", c.MaintenanceAt), Hint: "use 24h clock HH:MM, e.g. \"04:10\""}
	}
	if c.DiskAlert < 0 || c.DiskAlert > 100 {
		return keyErr("disk_alert", "must be a percent between 0 and 100")
	}
	if c.AuditRetention < 0 {
		return keyErr("audit_retention", "cannot be negative")
	}
	if c.LogLevel != "debug" && c.LogLevel != "info" && c.LogLevel != "warn" && c.LogLevel != "error" {
		return keyErr("log_level", "must be debug, info, warn or error, not %q", c.LogLevel)
	}
	if err := validateNotify(c.Notify); err != nil {
		return scoped(err, "notify")
	}
	if err := validatePostgres(c.Postgres); err != nil {
		return scoped(err, "postgres")
	}
	return nil
}

func validateNotify(n Notify) error {
	for _, event := range n.Events {
		if !slices.Contains(notify.Events, event) {
			return keyErr("events", "unknown event %q", event)
		}
	}
	if n.URL != "" {
		parsed, err := url.Parse(n.URL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return &Error{Key: "url", Message: fmt.Sprintf("invalid URL %q", n.URL), Hint: "use the webhook address, e.g. https://hooks.slack.com/services/..."}
		}
	}
	for name := range n.Headers {
		if name == "" || strings.ContainsAny(name, ": \t") {
			return keyErr("headers", "invalid header name %q", name)
		}
	}
	return nil
}

func validateListen(key string, addresses List, ports [2]int) error {
	listeners := map[string]bool{}
	for _, address := range addresses {
		_, portValue, err := net.SplitHostPort(address)
		if err != nil {
			return &Error{Key: key, Message: fmt.Sprintf("invalid address %q", address), Hint: "use host:port such as \":80\" or 127.0.0.1:8080"}
		}
		port, err := strconv.Atoi(portValue)
		if err != nil || port < 1 || port > 65535 {
			return keyErr(key, "invalid port %q", portValue)
		}
		if port >= ports[0] && port <= ports[1] {
			return keyErr(key, "port %d overlaps ports", port)
		}
		if listeners[address] {
			return keyErr(key, "duplicate entry %q", address)
		}
		listeners[address] = true
	}
	return nil
}

func validateProxyTLS(t ProxyTLS) error {
	if len(t.Certs) > 0 && !t.Enabled() {
		return &Error{Key: "certs", Message: "needs listen", Hint: "set proxy.tls.listen, e.g. \":443\""}
	}
	for _, cert := range t.Certs {
		if cert.Cert == "" || cert.Key == "" {
			return keyErr("certs", "every entry needs cert and key")
		}
		if _, err := cert.Load(); err != nil {
			return keyErr("certs", "%v", err)
		}
	}
	return nil
}

func validateManagement(management Management, proxyEnabled, dev bool) error {
	// The password is the only way into a listen address, and only a listen address takes it.
	if len(management.Listen) > 0 && management.Password == "" {
		return keyErr("password", "is required when listen is set")
	}
	if management.Password != "" && len(management.Listen) == 0 {
		return keyErr("password", "is only used on listen addresses; set listen too")
	}
	if !management.Enabled() {
		if len(management.Admins) > 0 {
			return keyErr("host", "is required when management is configured")
		}
		return nil
	}
	if !proxyEnabled {
		return keyErr("host", "needs proxy.listen because the console is served by the proxy listener")
	}
	hosts := map[string]bool{}
	for _, host := range management.Host {
		if !validHostname(host) {
			return keyErr("host", "invalid hostname %q", host)
		}
		if hosts[strings.ToLower(host)] {
			return keyErr("host", "duplicate entry %q", host)
		}
		hosts[strings.ToLower(host)] = true
	}
	// A dev session signs a loopback request in by itself, so the admin list is optional there:
	// it only ever governs AuthCog, which nobody reaches on a local run.
	if len(management.Admins) == 0 && !dev {
		return keyErr("admins", "must contain at least one email")
	}
	emails := map[string]bool{}
	for _, email := range management.Admins {
		address, err := mail.ParseAddress(email)
		if err != nil || !strings.EqualFold(address.Address, email) {
			return keyErr("admins", "invalid entry %q", email)
		}
		normalized := strings.ToLower(address.Address)
		if emails[normalized] {
			return keyErr("admins", "duplicate entry %q", email)
		}
		emails[normalized] = true
	}
	return nil
}

// validHostPattern accepts a hostname, optionally led by "*." (subdomains) or "." (apex and
// subdomains), or one label followed by ".*" (that label on any domain, e.g. mail.*).
func validHostPattern(pattern string) bool {
	pattern = NormalizePattern(pattern)
	if label, ok := strings.CutSuffix(pattern, ".*"); ok {
		return label != "" && !strings.Contains(label, ".") && validHostname(label)
	}
	if rest, ok := strings.CutPrefix(pattern, "*."); ok {
		pattern = rest
	} else {
		pattern = strings.TrimPrefix(pattern, ".")
	}
	return validHostname(pattern)
}

// validSubdomain accepts "@" (the bare domain), "*" (any subdomain), a label or dotted labels, or
// a "*."-led pattern, that is prepended to the app's domain. Examples: @, www, api, *.staging.
func validSubdomain(subdomain string) bool {
	subdomain = NormalizePattern(subdomain)
	if subdomain == "" {
		return false
	}
	if subdomain == "*" || subdomain == ApexSubdomain {
		return true
	}
	if rest, ok := strings.CutPrefix(subdomain, "*."); ok {
		subdomain = rest
	}
	return validHostname(subdomain)
}

func validHostname(value string) bool {
	if value == "" || len(value) > 253 || strings.ContainsAny(value, "/: ") {
		return false
	}
	if net.ParseIP(value) != nil {
		return true
	}
	for _, label := range strings.Split(value, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, character := range label {
			if !(character == '-' || character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9') {
				return false
			}
		}
	}
	return true
}

func resolvePath(baseDir, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Clean(filepath.Join(baseDir, path))
}

func validateDefaults(d Defaults) error {
	if err := validateProcess(d.Process); err != nil {
		return err
	}
	return validateWeb(d.Web)
}

func validateProcess(d Process) error {
	if d.Restart != "on-failure" && d.Restart != "always" && d.Restart != "never" {
		return keyErr("restart", "must be on-failure, always or never, not %q", d.Restart)
	}
	validSignals := map[string]bool{"TERM": true, "INT": true, "QUIT": true, "USR1": true, "USR2": true}
	if !validSignals[d.StopSignal] {
		return keyErr("stop_signal", "must be TERM, INT, QUIT, USR1 or USR2, not %q", d.StopSignal)
	}
	for key, value := range map[string]int{"max_restarts": d.MaxRestarts, "unhealthy_threshold": d.UnhealthyThreshold} {
		if value < 0 {
			return keyErr(key, "cannot be negative")
		}
	}
	for key, value := range map[string]Duration{"liveness_interval": d.LivenessInterval, "health_timeout": d.HealthTimeout} {
		if value <= 0 {
			return keyErr(key, "must be positive")
		}
	}
	for key, value := range map[string]Duration{"stop_timeout": d.StopTimeout, "idle_stop": d.IdleStop, "log_retention": d.LogRetention, "stdout_retention": d.StdoutRetention, "tmp_clean": d.TmpClean} {
		if value < 0 {
			return keyErr(key, "cannot be negative")
		}
	}
	return validateSandbox(d.Sandbox)
}

func validateBasicAuth(users map[string]string, key string) error {
	for user, password := range users {
		if user == "" || strings.ContainsAny(user, ": ") {
			return keyErr(key, "invalid user %q", user)
		}
		if password == "" {
			return &Error{Key: key + "." + user, Message: "password is empty"}
		}
	}
	return nil
}

func validateWeb(w Web) error {
	if _, err := parsePrefixes(w.AllowIPs); err != nil {
		return err
	}
	if err := validatePathPatterns("deny", w.Deny); err != nil {
		return err
	}
	if err := validateRateLimit(w.RateLimit); err != nil {
		return err
	}
	if err := validateBasicAuth(w.BasicAuth, "basic_auth"); err != nil {
		return err
	}
	for name := range w.Headers {
		if name == "" || strings.ContainsAny(name, ": \t") {
			return keyErr("headers", "invalid header name %q", name)
		}
	}
	for _, prefix := range w.StaticImmutable {
		if !strings.HasPrefix(prefix, "/") {
			return keyErr("static_immutable", "%q must start with /", prefix)
		}
	}
	for _, extension := range w.StaticExtensions {
		if extension == "" || extension != strings.ToLower(extension) || strings.ContainsAny(extension, "./ ") {
			return keyErr("static_extensions", "%q must be a lowercase extension without the dot", extension)
		}
	}
	if err := validateAlerts(w.Alerts); err != nil {
		return err
	}
	if err := validateEvents(w.Events); err != nil {
		return err
	}
	if err := validateBackup(w.Backup); err != nil {
		return err
	}
	if err := validateAuth(w); err != nil {
		return err
	}
	return validateAuthCog(w)
}

// validatePathPatterns checks deny-style path patterns: *.ext for a suffix, *text* for any path
// containing text, /path for an exact path, /path/* for a path and everything under it, and a
// bare segment (name, or name* for a prefix) matched against every segment of the path, so .env*
// covers /api/.env.local.
func validatePathPatterns(key string, patterns []string) error {
	for _, pattern := range patterns {
		if pattern == "" || strings.ContainsAny(pattern, " \t") {
			return keyErr(key, "invalid pattern %q", pattern)
		}
		if len(pattern) > 2 && strings.HasPrefix(pattern, "*") && strings.HasSuffix(pattern, "*") {
			if inner := pattern[1 : len(pattern)-1]; strings.Contains(inner, "*") || inner == "/" {
				return keyErr(key, "%q must be *text* with no * or a lone / inside", pattern)
			}
			continue
		}
		if suffix, ok := strings.CutPrefix(pattern, "*."); ok {
			if suffix == "" || strings.ContainsAny(suffix, "*/") {
				return keyErr(key, "%q must be a *.extension", pattern)
			}
			continue
		}
		if !strings.HasPrefix(pattern, "/") {
			if segment := strings.TrimSuffix(pattern, "*"); segment == "" || strings.ContainsAny(segment, "*/") {
				return keyErr(key, "%q must be *.ext, *text*, /path, /path/* or a path segment like .env*", pattern)
			}
			continue
		}
		base := strings.TrimSuffix(pattern, "/*")
		if strings.Contains(base, "*") {
			return keyErr(key, "%q may only use a trailing /* wildcard", pattern)
		}
		if base == "" || base == "/" {
			return keyErr(key, "%q is too broad, name a path", pattern)
		}
	}
	return nil
}

func validateAuth(w Web) error {
	if w.SessionTTL <= 0 {
		return keyErr("session_ttl", "must be positive")
	}
	seen := map[string]bool{}
	for _, entry := range w.Auth {
		if entry == "*" {
			// any signed-in AuthCog account
		} else if domain, pattern := strings.CutPrefix(entry, "*@"); pattern {
			if !validHostname(domain) {
				return keyErr("auth", "invalid domain pattern %q", entry)
			}
		} else if address, err := mail.ParseAddress(entry); err != nil || !strings.EqualFold(address.Address, entry) {
			return &Error{Key: "auth", Message: fmt.Sprintf("invalid entry %q", entry), Hint: "use an address like ana@example.com, a whole domain like *@example.com, or * for anyone"}
		}
		if seen[strings.ToLower(entry)] {
			return keyErr("auth", "duplicate entry %q", entry)
		}
		seen[strings.ToLower(entry)] = true
	}
	return nil
}

func validateAlerts(a Alerts) error {
	if a.ErrorRate < 0 || a.ErrorRate > 100 {
		return keyErr("alerts.error_rate", "must be a percent between 0 and 100")
	}
	if a.SlowP95 < 0 {
		return keyErr("alerts.slow_p95", "cannot be negative")
	}
	return nil
}

// rateMethods is the set of methods a rate_limit may name.
var rateMethods = map[string]bool{
	http.MethodGet: true, http.MethodHead: true, http.MethodPost: true,
	http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true, http.MethodOptions: true,
}

// MaxRateWindow bounds the sliding window so per-client memory stays small (one uint32 slot per
// second, per tracked client).
const MaxRateWindow = 24 * time.Hour

func validateRateLimit(r RateLimit) error {
	if r.Requests < 0 {
		return keyErr("rate_limit.requests", "cannot be negative")
	}
	if r.Window < 0 {
		return keyErr("rate_limit.window", "cannot be negative")
	}
	if r.Enabled() {
		if r.WindowSeconds() < 1 {
			return keyErr("rate_limit.window", "must be at least 1s")
		}
		if r.Window.Value() > MaxRateWindow {
			return keyErr("rate_limit.window", "must be at most %s", MaxRateWindow)
		}
		if r.Requests > 1_000_000 {
			return keyErr("rate_limit.requests", "must be at most 1000000")
		}
	}
	for _, method := range r.Methods {
		if !rateMethods[strings.ToUpper(method)] {
			return keyErr("rate_limit.methods", "invalid method %q", method)
		}
	}
	return validatePathPatterns("rate_limit.paths", r.Paths)
}

func validateEvents(e Events) error {
	if e.Retention < 0 {
		return keyErr("events.retention", "cannot be negative")
	}
	for name, filter := range e.Views {
		if err := events.ValidateView(events.View{Name: name, Filter: filter}); err != nil {
			return keyErr("events.views."+name, "%v", err)
		}
	}
	for name, funnel := range e.Funnels {
		converted := EventFunnelOf(name, funnel)
		if err := events.ValidateFunnel(&converted); err != nil {
			return keyErr("events.funnels."+name, "%v", err)
		}
	}
	return nil
}

// EventFunnelOf converts a configured funnel to the events package's shape.
func EventFunnelOf(name string, funnel EventFunnel) events.Funnel {
	steps := make([]events.Step, len(funnel.Steps))
	for i, step := range funnel.Steps {
		steps[i] = events.Step{Name: step.Name, Filter: step.Filter}
	}
	return events.Funnel{Name: name, By: funnel.By, Window: funnel.Window.Value(), Breakdown: funnel.Breakdown, Steps: steps, Source: events.SourceYAML}
}

func validatePubsub(p Pubsub, prefix string) error {
	if err := validateURLPath(prefix+".path", p.Path); err != nil {
		return err
	}
	for key, value := range map[string]int{"replay": p.Replay, "max_clients": p.MaxClients} {
		if value < 0 {
			return keyErr(prefix+"."+key, "cannot be negative")
		}
	}
	if p.MaxMessageSize < 0 {
		return keyErr(prefix+".max_message_size", "cannot be negative")
	}
	return nil
}

func validateAuthCog(w Web) error {
	if !w.AuthCog.Enabled() {
		return nil
	}
	if err := validateURLPath("authcog", string(w.AuthCog)); err != nil {
		return err
	}
	if string(w.AuthCog) == PublicHealthPath {
		return keyErr("authcog", "must differ from the health path %q", PublicHealthPath)
	}
	return nil
}

// validateURLPath checks the URL prefix shape shared by the pubsub and authcog paths.
func validateURLPath(key, value string) error {
	if value == "" {
		return nil
	}
	invalid := !strings.HasPrefix(value, "/") || value == "/" || strings.HasSuffix(value, "/") || strings.Contains(value, "//")
	for _, character := range value {
		if !(character == '/' || character == '-' || character == '_' || character == '.' || character == '~' ||
			character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9') {
			invalid = true
		}
	}
	if invalid {
		return &Error{Key: key, Message: fmt.Sprintf("invalid path %q", value), Hint: "use a URL prefix such as /socketio (letters, digits, - _ . ~ and / only)"}
	}
	return nil
}

func parsePrefixes(cidrs []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(cidrs))
	for _, cidr := range cidrs {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return nil, &Error{Key: "allow_ips", Message: fmt.Sprintf("invalid entry %q", cidr), Hint: "entries are CIDRs like 10.0.0.0/8; a single address is 203.0.113.1/32"}
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}
