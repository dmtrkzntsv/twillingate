package config

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// load runs FromEnv against a var map. DATABASE_DSN defaults to an unused
// sqlite DSN so callers that only care about other fields can omit it.
func load(t *testing.T, vars map[string]string) (*Config, error) {
	t.Helper()
	m := map[string]string{"DATABASE_DSN": "sqlite:///tmp/a.db"}
	for k, v := range vars {
		m[k] = v
	}
	return FromEnv(func(k string) (string, bool) { v, ok := m[k]; return v, ok })
}

func TestDefaultsApplied(t *testing.T) {
	c, err := load(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.IngestAddr != "127.0.0.1:8080" {
		t.Errorf("IngestAddr = %q", c.IngestAddr)
	}
	if c.Geo != "cloudflare://" {
		t.Errorf("Geo = %q", c.Geo)
	}
	if c.Log.Level != "info" || c.Log.Format != "json" {
		t.Errorf("Log = %+v", c.Log)
	}
	if c.Buffer.FlushMaxEvents != 1000 || c.Buffer.FlushInterval != 5*time.Second || c.Buffer.Capacity != 10000 {
		t.Errorf("Buffer = %+v", c.Buffer)
	}
	if c.Ignored != nil || c.IgnoredWarning() != "" {
		t.Errorf("Ignored = %v, want none", c.Ignored)
	}
	if c.IngestLateDays != 1 {
		t.Errorf("IngestLateDays = %d, want 1", c.IngestLateDays)
	}
	if c.Retention.ArchivedDays != 30 {
		t.Errorf("Retention.ArchivedDays = %d, want 30", c.Retention.ArchivedDays)
	}
	if c.Retention.Days != 400 {
		t.Errorf("Retention.Days = %d, want 400", c.Retention.Days)
	}
	if c.Forms.DraftDays != DefaultFormDraftDays || DefaultFormDraftDays != 7 {
		t.Errorf("Forms.DraftDays = %d (default %d), want 7", c.Forms.DraftDays, DefaultFormDraftDays)
	}
	if c.Reporting.CacheAge != 900*time.Second || c.Reporting.RefreshAge != 60*time.Second {
		t.Errorf("Reporting = %+v", c.Reporting)
	}
	if c.IngestDisabled {
		t.Error("IngestDisabled is on by default")
	}
}

// INGEST_DISABLED takes Go's boolean spellings (1, t, true, TRUE, True and
// their 0/f/false counterparts); anything else refuses the boot, naming
// the variable, rather than guessing which way a typo was meant.
func TestIngestDisabled(t *testing.T) {
	for v, want := range map[string]bool{"1": true, "true": true, "TRUE": true, "t": true,
		"0": false, "false": false, "False": false, "": false} {
		c, err := load(t, map[string]string{"INGEST_DISABLED": v})
		if err != nil {
			t.Errorf("INGEST_DISABLED=%q: %v", v, err)
			continue
		}
		if c.IngestDisabled != want {
			t.Errorf("INGEST_DISABLED=%q: IngestDisabled = %v, want %v", v, c.IngestDisabled, want)
		}
	}
	for _, v := range []string{"yes", "on", "2"} {
		if _, err := load(t, map[string]string{"INGEST_DISABLED": v}); err == nil || !strings.Contains(err.Error(), "INGEST_DISABLED") {
			t.Errorf("INGEST_DISABLED=%q: err = %v, want a refusal naming the variable", v, err)
		}
	}
}

func TestEnvOverrides(t *testing.T) {
	c, err := load(t, map[string]string{
		"DATABASE_DSN":               "sqlite:///tmp/a.db",
		"INGEST_ADDR":                "0.0.0.0:9999",
		"GEO_DSN":                    "none://",
		"LOG_LEVEL":                  "debug",
		"LOG_FORMAT":                 "text",
		"LOG_FILE":                   "/tmp/a.log",
		"BUFFER_FLUSH_MAX_EVENTS":    "5",
		"BUFFER_FLUSH_INTERVAL":      "250ms",
		"BUFFER_CAPACITY":            "42",
		"RETENTION_ARCHIVED_DAYS":    "7",
		"REPORTING_CACHE_MAX_AGE":    "2m",
		"REPORTING_REFRESH_MAX_AGE":  "30s",
		"RETENTION_FORMS_DRAFT_DAYS": "14",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.IngestAddr != "0.0.0.0:9999" || c.Geo != "none://" {
		t.Errorf("IngestAddr/Geo = %q/%q", c.IngestAddr, c.Geo)
	}
	if c.Log.Level != "debug" || c.Log.Format != "text" || c.Log.File != "/tmp/a.log" {
		t.Errorf("Log = %+v", c.Log)
	}
	if c.Buffer.FlushMaxEvents != 5 || c.Buffer.FlushInterval != 250*time.Millisecond || c.Buffer.Capacity != 42 {
		t.Errorf("Buffer = %+v", c.Buffer)
	}
	if c.Retention.ArchivedDays != 7 {
		t.Errorf("Retention.ArchivedDays = %d, want 7", c.Retention.ArchivedDays)
	}
	if c.Forms.DraftDays != 14 {
		t.Errorf("Forms.DraftDays = %d, want 14", c.Forms.DraftDays)
	}
	if c.Reporting.CacheAge != 120*time.Second || c.Reporting.RefreshAge != 30*time.Second {
		t.Errorf("Reporting = %+v", c.Reporting)
	}
}

func TestRetentionSpamDaysDefault(t *testing.T) {
	c, err := load(t, nil)
	if err != nil || c.Retention.SpamDays != 30 || DefaultSpamDays != 30 {
		t.Fatalf("SpamDays = %d, %v; want 30", c.Retention.SpamDays, err)
	}
	if c, err = load(t, map[string]string{"RETENTION_SPAM_DAYS": "0"}); err != nil || c.Retention.SpamDays != 0 {
		t.Fatalf("SpamDays = %d, %v; want 0 (forever)", c.Retention.SpamDays, err)
	}
}

func TestRetentionSpamDaysNegative(t *testing.T) {
	_, err := load(t, map[string]string{"RETENTION_SPAM_DAYS": "-1"})
	if err == nil || !strings.Contains(err.Error(), "RETENTION_SPAM_DAYS") {
		t.Fatalf("err = %v, want one naming RETENTION_SPAM_DAYS", err)
	}
}

func TestValidationErrors(t *testing.T) {
	base := func(over map[string]string) map[string]string {
		vars := map[string]string{"DATABASE_DSN": "sqlite:///tmp/a.db"}
		for k, v := range over {
			vars[k] = v
		}
		return vars
	}
	cases := map[string]map[string]string{
		"no database":                     {"DATABASE_DSN": ""},
		"bad geo scheme":                  base(map[string]string{"GEO_DSN": "???"}),
		"zero retention days":             base(map[string]string{"RETENTION_DAYS": "0"}),
		"late days exceed retention":      base(map[string]string{"RETENTION_DAYS": "30", "INGEST_LATE_DAYS": "45"}),
		"zero late days":                  base(map[string]string{"INGEST_LATE_DAYS": "0"}),
		"negative late days":              base(map[string]string{"INGEST_LATE_DAYS": "-1"}),
		"negative archived_days":          base(map[string]string{"RETENTION_ARCHIVED_DAYS": "-1"}),
		"zero form draft days":            base(map[string]string{"RETENTION_FORMS_DRAFT_DAYS": "0"}),
		"negative form draft days":        base(map[string]string{"RETENTION_FORMS_DRAFT_DAYS": "-3"}),
		"zero attribution days":           base(map[string]string{"ATTRIBUTION_DAYS": "0"}),
		"attribution days past retention": base(map[string]string{"RETENTION_DAYS": "30", "ATTRIBUTION_DAYS": "31"}),
		"bad integer":                     base(map[string]string{"BUFFER_CAPACITY": "many"}),
		"invalid duration":                base(map[string]string{"BUFFER_FLUSH_INTERVAL": "fast"}),
		"negative cache age":              base(map[string]string{"REPORTING_CACHE_MAX_AGE": "-1s"}),
		"negative refresh age":            base(map[string]string{"REPORTING_REFRESH_MAX_AGE": "-1s"}),
		"cache age without a unit":        base(map[string]string{"REPORTING_CACHE_MAX_AGE": "900"}),
		"refresh exceeds cache": base(map[string]string{
			"REPORTING_CACHE_MAX_AGE": "1m", "REPORTING_REFRESH_MAX_AGE": "2m"}),
		"console database not sqlite": base(map[string]string{"CONSOLE_DATABASE_DSN": "/tmp/x.db"}),
	}
	for name, vars := range cases {
		if _, err := FromEnv(func(k string) (string, bool) { v, ok := vars[k]; return v, ok }); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

// TestEventsDir: the event files sit in data/ beside the database unless
// DATA_DIR moves them; a relative path is made absolute, so it names
// the same directory whatever the working directory.
func TestEventsDir(t *testing.T) {
	db := t.TempDir()
	c, err := load(t, map[string]string{"DATABASE_DSN": "sqlite://" + db + "/a.db"})
	if err != nil || c.EventsDir != filepath.Join(db, "data") {
		t.Fatalf("default EventsDir = %v, %v; want data/ beside a.db", c, err)
	}
	c, err = load(t, map[string]string{"DATA_DIR": "/srv/events"})
	if err != nil || c.EventsDir != "/srv/events" {
		t.Fatalf("EventsDir = %v, %v; want /srv/events", c, err)
	}
	c, err = load(t, map[string]string{"DATABASE_DSN": "sqlite://" + db + "/a.db", "EVENTS_DIR": "/srv/events"})
	if err != nil || c.EventsDir != filepath.Join(db, "data") {
		t.Fatalf("with the retired EVENTS_DIR = %v, %v; want the default data/", c, err)
	}
	wd, _ := os.Getwd()
	c, err = load(t, map[string]string{"DATA_DIR": "events"})
	if err != nil || c.EventsDir != filepath.Join(wd, "events") {
		t.Fatalf("relative EventsDir = %v, %v; want %s", c, err, filepath.Join(wd, "events"))
	}
}

// TestEventsDirMustNotHoldTheDatabase: the SQL engine reads all of
// DATA_DIR, so a database inside it would be within reach of widget and
// query SQL (raw-first spec D8).
func TestEventsDirMustNotHoldTheDatabase(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"the database's directory": {"DATA_DIR": "/tmp"},
		"a parent of it":           {"DATA_DIR": "/"},
		"the console's database's": {"DATA_DIR": "/srv/x", "CONSOLE_DATABASE_DSN": "sqlite:///srv/x/replica.db"},
	} {
		if _, err := load(t, vars); err == nil || !strings.Contains(err.Error(), "DATA_DIR") {
			t.Errorf("%s: err = %v, want a refusal naming DATA_DIR", name, err)
		}
	}
	if _, err := load(t, map[string]string{"DATA_DIR": "/tmp/rawer"}); err != nil {
		t.Errorf("a sibling directory: %v", err)
	}
}

func TestRetentionDaysFromEnv(t *testing.T) {
	c, err := load(t, map[string]string{"RETENTION_DAYS": "1095"})
	if err != nil || c.Retention.Days != 1095 {
		t.Fatalf("Retention.Days = %v, %v; want 1095", c, err)
	}
}

func TestFormsAttributionDaysDefault(t *testing.T) {
	c, err := load(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Forms.AttributionDays != 7 {
		t.Errorf("AttributionDays = %d, want 7", c.Forms.AttributionDays)
	}
}

// Unset, ATTRIBUTION_DAYS follows a RETENTION_DAYS below its default, so
// such an install still boots; set explicitly past RETENTION_DAYS, it is
// refused.
func TestAttributionDaysWithinShortRetention(t *testing.T) {
	c, err := load(t, map[string]string{"RETENTION_DAYS": "3"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Forms.AttributionDays != 3 {
		t.Errorf("AttributionDays = %d, want 3", c.Forms.AttributionDays)
	}
	if _, err := load(t, map[string]string{"RETENTION_DAYS": "3", "ATTRIBUTION_DAYS": "5"}); err == nil {
		t.Error("ATTRIBUTION_DAYS=5 past RETENTION_DAYS=3 was accepted")
	}
}

// A draft needs a window of at least a day: 0 would archive every new
// form on the next pass, so it is refused, naming the variable.
func TestFormDraftDaysMessage(t *testing.T) {
	_, err := load(t, map[string]string{"RETENTION_FORMS_DRAFT_DAYS": "0"})
	if err == nil || !strings.Contains(err.Error(), "RETENTION_FORMS_DRAFT_DAYS") {
		t.Errorf("err = %v, want a refusal naming RETENTION_FORMS_DRAFT_DAYS", err)
	}
}

// TestRefreshExceedsCacheMessage pins the refusal's exact text, which
// names both variables and their values so a person can fix the .env
// without hunting for which one to change.
func TestRefreshExceedsCacheMessage(t *testing.T) {
	_, err := load(t, map[string]string{"REPORTING_CACHE_MAX_AGE": "1m", "REPORTING_REFRESH_MAX_AGE": "2m"})
	if err == nil || err.Error() != "config: REPORTING_REFRESH_MAX_AGE (2m0s) exceeds REPORTING_CACHE_MAX_AGE (1m0s)" {
		t.Errorf("err = %v", err)
	}
}

// TestReportingCacheZeroAllowsAnyRefresh: a cache age of 0 disables the
// cache outright (every request recomputes), so a refresh age longer
// than it is meaningless to refuse.
func TestReportingCacheZeroAllowsAnyRefresh(t *testing.T) {
	c, err := load(t, map[string]string{"REPORTING_CACHE_MAX_AGE": "0", "REPORTING_REFRESH_MAX_AGE": "2m"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Reporting.CacheAge != 0 || c.Reporting.RefreshAge != 120*time.Second {
		t.Errorf("Reporting = %+v", c.Reporting)
	}
}

// Load reads the real process environment; cover the wrapper itself.
func TestLoadFromProcessEnv(t *testing.T) {
	t.Setenv("DATABASE_DSN", "sqlite:///tmp/a.db")
	t.Setenv("LOG_LEVEL", "warn")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Log.Level != "warn" {
		t.Errorf("Load() = %+v", c)
	}
}

// mapLookup is the FromEnv* seam: a lookup backed by a plain map.
func mapLookup(vars map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
}

// load is package config's own FromEnv wrapper (above); configtest cannot be
// imported here without an import cycle (it imports this package).
func TestMaxEventAgeDefault(t *testing.T) {
	c, err := load(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.MaxEventAge(); got != 24*time.Hour {
		t.Fatalf("MaxEventAge = %v, want the 1-day late window", got)
	}
}

// The per-family names are gone, with no refusal: a leftover one is ignored.
func TestOldRetentionNamesHaveNoEffect(t *testing.T) {
	c, err := load(t, map[string]string{
		"RETENTION_VIEWS_RAW_DAYS": "3", "RETENTION_VIEWS_AGGREGATE_DAYS": "4",
		"RETENTION_PRODUCT_RAW_DAYS": "5", "RETENTION_PRODUCT_AGGREGATE_DAYS": "6",
		"RETENTION_WEB_RAW_DAYS": "7", "RETENTION_APP_AGGREGATE_DAYS": "8"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Retention.Days != 400 {
		t.Fatalf("old names changed retention: %+v", c.Retention)
	}
}

func TestLoadDoesNotRequireProjectsFile(t *testing.T) {
	cfg, err := FromEnv(func(k string) (string, bool) {
		if k == "DATABASE_DSN" {
			return "sqlite:///tmp/x.db", true
		}
		return "", false // PROJECTS_FILE unset, no file anywhere
	})
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if cfg.Database != "sqlite:///tmp/x.db" {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func mcpEnv(over map[string]string) func(string) (string, bool) {
	base := map[string]string{
		"DATABASE_DSN":     "sqlite:///tmp/x.db",
		"CONSOLE_AUTH_DSN": "token://ar_x",
	}
	for k, v := range over {
		if v == "" {
			delete(base, k)
		} else {
			base[k] = v
		}
	}
	return func(k string) (string, bool) { v, ok := base[k]; return v, ok }
}

func TestValidateConsole(t *testing.T) {
	cases := []struct {
		name string
		over map[string]string
		ok   bool
	}{
		{"token ok", nil, true},
		{"no dsn", map[string]string{"CONSOLE_AUTH_DSN": ""}, false},
		{"not a dsn", map[string]string{"CONSOLE_AUTH_DSN": "token"}, false},
		{"unknown scheme", map[string]string{"CONSOLE_AUTH_DSN": "basic://x"}, false},
		{"empty token", map[string]string{"CONSOLE_AUTH_DSN": "token://"}, false},
		{"oauth ok", map[string]string{
			"CONSOLE_AUTH_DSN": "oauth://idp.example.com?resource=https://twillingate.example.com"}, true},
		{"oauth resource from INGEST_URL", map[string]string{
			"CONSOLE_AUTH_DSN": "oauth://idp.example.com",
			"INGEST_URL":       "https://twillingate.example.com"}, true},
		{"oauth no resource and no INGEST_URL", map[string]string{
			"CONSOLE_AUTH_DSN": "oauth://idp.example.com"}, false},
		{"oauth empty issuer", map[string]string{
			"CONSOLE_AUTH_DSN": "oauth://?resource=https://twillingate.example.com"}, false},
		{"cloudflare removed", map[string]string{
			"CONSOLE_AUTH_DSN": "cloudflare://team.cloudflareaccess.com?aud=aud123"}, false},
		{"token login ok", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=https://claude.ai/api/mcp/auth_callback&resource=https://mcp.example.com"}, true},
		{"token login resource from INGEST_URL", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=https://claude.ai/api/mcp/auth_callback",
			"INGEST_URL":       "https://mcp.example.com"}, true},
		{"token login one-character password", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=a&redirect=http://localhost/callback&resource=https://mcp.example.com"}, true},
		{"token login http loopback redirect", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=http://127.0.0.1/callback&resource=https://mcp.example.com"}, true},
		{"token login no resource and no INGEST_URL", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=https://claude.ai/cb"}, false},
		{"token login no password", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?redirect=https://claude.ai/cb&resource=https://mcp.example.com"}, false},
		{"token login empty password", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=&redirect=https://claude.ai/cb&resource=https://mcp.example.com"}, false},
		{"token login password only", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&resource=https://mcp.example.com"}, true},
		{"token resource without password", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?resource=https://mcp.example.com"}, false},
		{"token unknown parameter", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirects=https://claude.ai/cb&resource=https://mcp.example.com"}, false},
		{"token malformed query", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=%zz"}, false},
		{"token empty token with query", map[string]string{
			"CONSOLE_AUTH_DSN": "token://?password=pw&redirect=https://claude.ai/cb"}, false},
		{"token redirect http on public host", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=http://claude.ai/cb&resource=https://mcp.example.com"}, false},
		{"token redirect relative", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=/callback&resource=https://mcp.example.com"}, false},
		{"token redirect custom scheme", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=myapp://callback&resource=https://mcp.example.com"}, false},
		{"token redirect with fragment", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=https://claude.ai/cb%23frag&resource=https://mcp.example.com"}, false},
		{"token redirect unparseable", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=https://%25zz/cb&resource=https://mcp.example.com"}, false},
		{"token redirect host", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=app.example.com&resource=https://mcp.example.com"}, true},
		{"token redirect IPv6 loopback host", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=[::1]&resource=https://mcp.example.com"}, true},
		{"token redirect host with path", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=app.example.com/cb&resource=https://mcp.example.com"}, false},
		{"token redirect host with port", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=app.example.com:8443&resource=https://mcp.example.com"}, false},
		{"token redirect empty", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=&resource=https://mcp.example.com"}, false},
		{"token resource http on public host", map[string]string{
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&redirect=https://claude.ai/cb&resource=http://mcp.example.com"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := FromEnv(mcpEnv(tc.over))
			if err != nil {
				t.Fatal(err)
			}
			err = cfg.ValidateConsole()
			if (err == nil) != tc.ok {
				t.Fatalf("ValidateConsole = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestMCPAuthDSNParsing(t *testing.T) {
	t.Run("token", func(t *testing.T) {
		cfg, err := FromEnv(mcpEnv(nil))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Console.AuthMode != "token" || cfg.Console.Token != "ar_x" {
			t.Errorf("mode = %q token = %q", cfg.Console.AuthMode, cfg.Console.Token)
		}
	})
	t.Run("oauth issuer keeps path, resource explicit", func(t *testing.T) {
		cfg, err := FromEnv(mcpEnv(map[string]string{
			"CONSOLE_AUTH_DSN": "oauth://idp.example.com/tenant1?resource=https://t.example.com&audience=aud9"}))
		if err != nil {
			t.Fatal(err)
		}
		m := cfg.Console
		if m.AuthMode != "oauth" || m.Issuer != "https://idp.example.com/tenant1" {
			t.Errorf("mode = %q issuer = %q", m.AuthMode, m.Issuer)
		}
		if m.ResourceURL != "https://t.example.com" || m.Audience != "aud9" {
			t.Errorf("resource = %q audience = %q", m.ResourceURL, m.Audience)
		}
	})
	t.Run("oauth defaults resource to INGEST_URL and audience to resource", func(t *testing.T) {
		cfg, err := FromEnv(mcpEnv(map[string]string{
			"CONSOLE_AUTH_DSN": "oauth://idp.example.com",
			"INGEST_URL":       "https://twillingate.example.com"}))
		if err != nil {
			t.Fatal(err)
		}
		m := cfg.Console
		if m.ResourceURL != "https://twillingate.example.com" {
			t.Errorf("resource = %q", m.ResourceURL)
		}
		if m.Audience != m.ResourceURL {
			t.Errorf("audience = %q, want the resource URL", m.Audience)
		}
	})
	t.Run("oauth+insecure issuer is http for local IdPs", func(t *testing.T) {
		cfg, err := FromEnv(mcpEnv(map[string]string{
			"CONSOLE_AUTH_DSN": "oauth+insecure://127.0.0.1:9999?resource=https://t.example.com"}))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Console.AuthMode != "oauth" || cfg.Console.Issuer != "http://127.0.0.1:9999" {
			t.Errorf("mode = %q issuer = %q", cfg.Console.AuthMode, cfg.Console.Issuer)
		}
	})
	t.Run("malformed DSN does not fail FromEnv, only ValidateConsole", func(t *testing.T) {
		cfg, err := FromEnv(mcpEnv(map[string]string{"CONSOLE_AUTH_DSN": "basic://x"}))
		if err != nil {
			t.Fatalf("FromEnv must stay lenient for bare `serve`: %v", err)
		}
		if err := cfg.ValidateConsole(); err == nil {
			t.Error("ValidateConsole accepted an unknown scheme")
		}
	})
}

func TestMCPDefaults(t *testing.T) {
	cfg, err := FromEnv(mcpEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Console.Addr != cfg.IngestAddr {
		t.Errorf("Addr = %q, want Listen %q", cfg.Console.Addr, cfg.IngestAddr)
	}
	if cfg.Console.DBPath != "/tmp/x.db" {
		t.Errorf("DBPath = %q", cfg.Console.DBPath)
	}
	if cfg.Console.QueryTimeout != 30*time.Second || cfg.Console.QueryMaxRows != 1000 {
		t.Errorf("guards = %v %d", cfg.Console.QueryTimeout, cfg.Console.QueryMaxRows)
	}
}

func TestMCPAudienceDefaultsToResource(t *testing.T) {
	cfg, err := FromEnv(mcpEnv(map[string]string{
		"CONSOLE_AUTH_DSN": "oauth://idp.example.com?resource=https://twillingate.example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Console.Audience != "https://twillingate.example.com" {
		t.Errorf("Audience = %q", cfg.Console.Audience)
	}
}

func TestTokenLoginDSNParsing(t *testing.T) {
	cfg, err := FromEnv(mcpEnv(map[string]string{
		"CONSOLE_AUTH_DSN": "token://ar_x?redirect=https://claude.ai/api/mcp/auth_callback&password=a%2Bb%26c&redirect=App.Example.com",
		"INGEST_URL":       "https://mcp.example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateConsole(); err != nil {
		t.Fatal(err)
	}
	m := cfg.Console
	if m.AuthMode != "token" || m.Token != "ar_x" {
		t.Errorf("mode = %q token = %q; the query must not leak into the token", m.AuthMode, m.Token)
	}
	if m.Password != "a+b&c" {
		t.Errorf("password = %q, want percent-decoded %q", m.Password, "a+b&c")
	}
	// A full URL counts as its host, so DSNs written for exact callbacks keep working.
	want := []string{"claude.ai", "app.example.com"}
	if !slices.Equal(m.RedirectHosts, want) {
		t.Errorf("redirect hosts = %v, want %v in DSN order", m.RedirectHosts, want)
	}
	if m.ResourceURL != "https://mcp.example.com" {
		t.Errorf("resource = %q, want INGEST_URL", m.ResourceURL)
	}

	plain, err := FromEnv(mcpEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(plain.Console.RedirectHosts) != 0 || plain.Console.Password != "" || plain.Console.ResourceURL != "" {
		t.Errorf("plain token:// grew login settings: %+v", plain.Console)
	}
	if !m.LoginEnabled() || plain.Console.LoginEnabled() {
		t.Errorf("LoginEnabled: with password %v, plain %v; want true, false", m.LoginEnabled(), plain.Console.LoginEnabled())
	}
	oauth := ConsoleConfig{AuthMode: "oauth", Password: "ignored"}
	if oauth.LoginEnabled() {
		t.Error("LoginEnabled true outside token mode")
	}
}

// insecure=1 lets the console origin be plain http on any host (a tailnet
// encrypts the link itself); without it only loopback may. It widens the
// origin only: a redirect= URL stays https-only, and the value must be 1.
func TestTokenLoginInsecure(t *testing.T) {
	load := func(dsn, ingestURL string) (ConsoleConfig, error) {
		cfg, err := FromEnv(mcpEnv(map[string]string{"CONSOLE_AUTH_DSN": dsn, "INGEST_URL": ingestURL}))
		if err != nil {
			return ConsoleConfig{}, err
		}
		return cfg.Console, cfg.ValidateConsole()
	}
	for _, tc := range []struct {
		name, dsn, ingestURL string
		wantErr              string // substring; "" accepts
		wantResource         string
	}{
		{"http without insecure", "token://ar_x?password=p&resource=http://homelab:8290", "", "insecure=1", ""},
		{"http INGEST_URL without insecure", "token://ar_x?password=p", "http://homelab:8290", "insecure=1", ""},
		{"http with insecure", "token://ar_x?password=p&resource=http://homelab:8290&insecure=1", "", "", "http://homelab:8290"},
		{"http INGEST_URL with insecure", "token://ar_x?password=p&insecure=1", "http://Homelab:8290", "", "http://homelab:8290"},
		{"https with insecure", "token://ar_x?password=p&insecure=1", "https://console.example.com", "", "https://console.example.com"},
		{"insecure=0", "token://ar_x?password=p&resource=http://homelab:8290&insecure=0", "", `insecure="0" must be 1`, ""},
		{"insecure=true", "token://ar_x?password=p&resource=http://homelab:8290&insecure=true", "", `insecure="true" must be 1`, ""},
		{"insecure twice", "token://ar_x?password=p&insecure=1&insecure=1", "http://homelab:8290", "must be 1", ""},
		{"http redirect stays refused", "token://ar_x?password=p&insecure=1&redirect=http://app.example.com/cb", "http://homelab:8290", "may only use http", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := load(tc.dsn, tc.ingestURL)
			switch {
			case tc.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
				}
			case err != nil:
				t.Fatal(err)
			case !m.Insecure || m.ResourceURL != tc.wantResource:
				t.Errorf("insecure = %v resource = %q, want true and %q", m.Insecure, m.ResourceURL, tc.wantResource)
			}
		})
	}
	if m, err := load("token://ar_x?password=p", "https://console.example.com"); err != nil || m.Insecure {
		t.Errorf("without insecure=: insecure = %v, err = %v", m.Insecure, err)
	}
}

func TestRenamedVariablesRefuse(t *testing.T) {
	for old, repl := range map[string]string{
		"LISTEN_ADDR":               "INGEST_ADDR",
		"PUBLIC_URL":                "INGEST_URL",
		"API_ADDR":                  "CONSOLE_ADDR",
		"API_URL":                   "CONSOLE_URL",
		"API_AUTH_DSN":              "CONSOLE_AUTH_DSN",
		"API_DB_PATH":               "CONSOLE_DATABASE_DSN (sqlite://<path>)",
		"CONSOLE_DB_PATH":           "CONSOLE_DATABASE_DSN (sqlite://<path>)",
		"API_QUERY_TIMEOUT":         "CONSOLE_QUERY_TIMEOUT",
		"API_QUERY_MAX_ROWS":        "CONSOLE_QUERY_ROWS_MAX",
		"CONSOLE_QUERY_MAX_ROWS":    "CONSOLE_QUERY_ROWS_MAX",
		"FORMS_DRAFT_DAYS":          "RETENTION_FORMS_DRAFT_DAYS",
		"REPORTING_CACHE_SECONDS":   "REPORTING_CACHE_MAX_AGE (a duration: 900 is 15m)",
		"REPORTING_REFRESH_SECONDS": "REPORTING_REFRESH_MAX_AGE (a duration: 60 is 1m)",
	} {
		env := map[string]string{"DATABASE_DSN": "sqlite:///tmp/x.db", old: "x"}
		_, err := FromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		want := "config: " + old + " was renamed to " + repl
		if err == nil || err.Error() != want {
			t.Errorf("%s set: err = %v, want %q", old, err, want)
		}
	}
}

// CONSOLE_DATABASE_DSN names the database the console reads in the
// DATABASE_DSN form; the read handles open its path.
func TestConsoleDatabaseDSN(t *testing.T) {
	c, err := load(t, map[string]string{"CONSOLE_DATABASE_DSN": "sqlite:///var/lib/replica.db"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Console.Database != "sqlite:///var/lib/replica.db" || c.Console.DBPath != "/var/lib/replica.db" {
		t.Errorf("Database/DBPath = %q/%q", c.Console.Database, c.Console.DBPath)
	}
	if _, err := load(t, map[string]string{"CONSOLE_DATABASE_DSN": "/var/lib/replica.db"}); err == nil ||
		!strings.Contains(err.Error(), "CONSOLE_DATABASE_DSN must be sqlite://<path>") {
		t.Errorf("bare path: err = %v", err)
	}
}

func TestConsoleDefaults(t *testing.T) {
	env := map[string]string{"DATABASE_DSN": "sqlite:///tmp/x.db", "INGEST_ADDR": "127.0.0.1:9"}
	c, err := FromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if c.IngestAddr != "127.0.0.1:9" || c.Console.Addr != "127.0.0.1:9" || c.Console.DBPath != "/tmp/x.db" ||
		c.Console.QueryTimeout != 30*time.Second || c.Console.QueryMaxRows != 1000 {
		t.Errorf("defaults = %+v / %+v", c.IngestAddr, c.Console)
	}
	if err := c.ValidateConsole(); err == nil || !strings.Contains(err.Error(), "CONSOLE_AUTH_DSN") {
		t.Errorf("ValidateConsole without DSN = %v", err)
	}
}

func TestResourceIsTheAPIOrigin(t *testing.T) {
	load := func(env map[string]string) (*Config, error) {
		env["DATABASE_DSN"] = "sqlite:///tmp/x.db"
		c, err := FromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil {
			return nil, err
		}
		return c, c.ValidateConsole()
	}
	c, err := load(map[string]string{"INGEST_URL": "https://t.example.com/", "CONSOLE_AUTH_DSN": "token://ar_x?password=pw"})
	if err != nil || c.Console.ResourceURL != "https://t.example.com" {
		t.Errorf("token login default resource = %q, %v", c.Console.ResourceURL, err)
	}
	c, err = load(map[string]string{"INGEST_URL": "https://t.example.com", "CONSOLE_AUTH_DSN": "oauth://idp.example.com"})
	if err != nil || c.Console.ResourceURL != "https://t.example.com" || c.Console.Audience != "https://t.example.com" {
		t.Errorf("oauth default resource/audience = %q/%q, %v", c.Console.ResourceURL, c.Console.Audience, err)
	}
	for _, dsn := range []string{
		"token://ar_x?password=pw&resource=https://api.example.com/mcp",
		"oauth://idp.example.com?resource=https://api.example.com/api",
		"token://ar_x?password=pw&resource=https://api.example.com?x=1",
		"token://ar_x?password=pw&resource=https://user@api.example.com",
		"oauth://idp.example.com?resource=api.example.com",
	} {
		if _, err := load(map[string]string{"CONSOLE_AUTH_DSN": dsn}); err == nil || !strings.Contains(err.Error(), "origin") {
			t.Errorf("%s: err = %v, want an origin-only refusal", dsn, err)
		}
	}
	for _, dsn := range []string{"token://ar_x?password=pw", "oauth://idp.example.com"} {
		if _, err := load(map[string]string{"INGEST_URL": "https://t.example.com/analytics", "CONSOLE_AUTH_DSN": dsn}); err == nil || !strings.Contains(err.Error(), "origin") {
			t.Errorf("%s with a INGEST_URL path: err = %v, want an origin-only refusal", dsn, err)
		}
	}
	if c, err := load(map[string]string{"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&resource=https://api.example.com/"}); err != nil || c.Console.ResourceURL != "https://api.example.com" {
		t.Errorf("trailing slash origin = %q, %v", c.Console.ResourceURL, err)
	}
	// The resource must name the same origin a client actually connects
	// to: uppercase host and an explicit default port are just spellings
	// of the same origin, not a different one.
	if c, err := load(map[string]string{"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&resource=https://API.example.com:443"}); err != nil || c.Console.ResourceURL != "https://api.example.com" {
		t.Errorf("uppercase host + default port origin = %q, %v, want https://api.example.com", c.Console.ResourceURL, err)
	}
	if c, err := load(map[string]string{"CONSOLE_AUTH_DSN": "oauth://idp.example.com?resource=http://api.example.com:80"}); err != nil || c.Console.ResourceURL != "http://api.example.com" {
		t.Errorf("http default port origin = %q, %v, want http://api.example.com", c.Console.ResourceURL, err)
	}
	// A non-default port must survive: it is part of the origin.
	if c, err := load(map[string]string{"CONSOLE_AUTH_DSN": "token://ar_x?password=pw&resource=https://api.example.com:8443"}); err != nil || c.Console.ResourceURL != "https://api.example.com:8443" {
		t.Errorf("non-default port origin = %q, %v, want https://api.example.com:8443", c.Console.ResourceURL, err)
	}
}

func TestAudienceGivenOnlyWhenExplicit(t *testing.T) {
	for dsn, want := range map[string]bool{
		"oauth://idp.example.com?resource=https://t.example.com":                                false,
		"oauth://idp.example.com?resource=https://t.example.com&audience=https://t.example.com": true,
		"token://ar_x?password=pw&resource=https://t.example.com":                               false,
	} {
		cfg, err := FromEnv(mcpEnv(map[string]string{"CONSOLE_AUTH_DSN": dsn}))
		if err != nil || cfg.ValidateConsole() != nil {
			t.Fatalf("%s: %v %v", dsn, err, cfg.ValidateConsole())
		}
		if got := cfg.Console.AudienceGiven(); got != want {
			t.Errorf("%s: AudienceGiven = %v, want %v", dsn, got, want)
		}
	}
}

// TestIngestURLDefaultsToConsoleURL: either address alone is enough, so a
// server with one hostname sets one variable and its snippets still name it.
func TestIngestURLDefaultsToConsoleURL(t *testing.T) {
	cases := []struct {
		name        string
		env         map[string]string
		ingest, con string
	}{
		{"both", map[string]string{"INGEST_URL": "https://t.example.com/", "CONSOLE_URL": "https://c.example.com/"}, "https://t.example.com", "https://c.example.com"},
		{"CONSOLE_URL alone", map[string]string{"CONSOLE_URL": "https://c.example.com/"}, "https://c.example.com", "https://c.example.com"},
		{"INGEST_URL alone", map[string]string{"INGEST_URL": "https://t.example.com/"}, "https://t.example.com", "https://t.example.com"},
		{"neither", map[string]string{}, "", ""},
		// A console on its own listener serves no script or /ingest/*: its address
		// would give snippets that load nothing, so they keep the placeholder.
		{"CONSOLE_URL alone on its own listener", map[string]string{"CONSOLE_URL": "https://c.example.com", "CONSOLE_ADDR": "127.0.0.1:9000"}, "", "https://c.example.com"},
		{"CONSOLE_URL alone, CONSOLE_ADDR the ingest listener", map[string]string{"CONSOLE_URL": "https://c.example.com", "CONSOLE_ADDR": "127.0.0.1:8080"}, "https://c.example.com", "https://c.example.com"},
	}
	for _, tc := range cases {
		tc.env["DATABASE_DSN"] = "sqlite:///tmp/x.db"
		c, err := FromEnv(func(k string) (string, bool) { v, ok := tc.env[k]; return v, ok })
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if c.IngestURL != tc.ingest || c.Console.URL != tc.con {
			t.Errorf("%s: ingest %q, console %q; want %q, %q", tc.name, c.IngestURL, c.Console.URL, tc.ingest, tc.con)
		}
		if got, want := c.Console.ExplicitURL(), strings.TrimSuffix(tc.env["CONSOLE_URL"], "/"); got != want {
			t.Errorf("%s: ExplicitURL = %q, want CONSOLE_URL's own %q", tc.name, got, want)
		}
	}
}

// TestConsoleURLIsTheResourceDefault: CONSOLE_URL names the console's own public
// address; the login's resource (so its issuer and the dashboards'
// callback) follows it, falling back to INGEST_URL, and resource= still
// wins when given.
func TestConsoleURLIsTheResourceDefault(t *testing.T) {
	load := func(env map[string]string) (*Config, error) {
		env["DATABASE_DSN"] = "sqlite:///tmp/x.db"
		c, err := FromEnv(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil {
			return nil, err
		}
		return c, c.ValidateConsole()
	}
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"CONSOLE_URL beside an ingest INGEST_URL", map[string]string{
			"INGEST_URL": "https://t.example.com", "CONSOLE_URL": "https://tapi.example.com/",
			"CONSOLE_AUTH_DSN": "token://ar_x?password=pw"}, "https://tapi.example.com"},
		{"CONSOLE_URL defaults to INGEST_URL", map[string]string{
			"INGEST_URL": "https://t.example.com", "CONSOLE_AUTH_DSN": "token://ar_x?password=pw"}, "https://t.example.com"},
		{"CONSOLE_URL alone", map[string]string{
			"CONSOLE_URL": "https://tapi.example.com", "CONSOLE_AUTH_DSN": "oauth://idp.example.com"}, "https://tapi.example.com"},
		{"resource= wins over CONSOLE_URL", map[string]string{
			"CONSOLE_URL": "https://tapi.example.com", "CONSOLE_AUTH_DSN": "token://ar_x?password=pw&resource=https://mcp.example.com"}, "https://mcp.example.com"},
	}
	for _, tc := range cases {
		c, err := load(tc.env)
		if err != nil || c.Console.ResourceURL != tc.want {
			t.Errorf("%s: resource = %q, %v; want %q", tc.name, c.Console.ResourceURL, err, tc.want)
		}
	}
	if c, _ := load(map[string]string{"INGEST_URL": "https://t.example.com"}); c.Console.URL != "https://t.example.com" {
		t.Errorf("CONSOLE_URL default = %q, want INGEST_URL", c.Console.URL)
	}

	// A bad value names the variable it came from.
	if _, err := load(map[string]string{"CONSOLE_URL": "https://tapi.example.com/api",
		"CONSOLE_AUTH_DSN": "token://ar_x?password=pw"}); err == nil || !strings.Contains(err.Error(), "CONSOLE_URL=") {
		t.Errorf("CONSOLE_URL with a path: %v, want a refusal naming CONSOLE_URL", err)
	}
	if _, err := load(map[string]string{"INGEST_URL": "https://t.example.com/site",
		"CONSOLE_AUTH_DSN": "token://ar_x?password=pw"}); err == nil || !strings.Contains(err.Error(), "INGEST_URL (CONSOLE_URL's default)") {
		t.Errorf("INGEST_URL with a path: %v, want a refusal naming INGEST_URL as CONSOLE_URL's default", err)
	}
}

// TestLateDaysWithinDefaultRetention: the late window alone is set, the
// retention keeps its default 400, so any value from 1 to 400 loads.
func TestLateDaysWithinDefaultRetention(t *testing.T) {
	for _, v := range []string{"1", "7", "400"} {
		if _, err := load(t, map[string]string{"INGEST_LATE_DAYS": v}); err != nil {
			t.Fatalf("INGEST_LATE_DAYS=%s: %v", v, err)
		}
	}
}

// TestLateDaysWithinRetentionDays: a window larger than the files'
// retention is refused by name, so the operator knows which to change.
func TestLateDaysWithinRetentionDays(t *testing.T) {
	_, err := load(t, map[string]string{"RETENTION_DAYS": "30", "INGEST_LATE_DAYS": "45"})
	if err == nil {
		t.Fatal("INGEST_LATE_DAYS=45 with RETENTION_DAYS=30 accepted")
	}
	for _, want := range []string{"INGEST_LATE_DAYS (45)", "RETENTION_DAYS (30)"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to name %q", err, want)
		}
	}
	if _, err := load(t, map[string]string{"RETENTION_DAYS": "30", "INGEST_LATE_DAYS": "30"}); err != nil {
		t.Errorf("INGEST_LATE_DAYS equal to RETENTION_DAYS refused: %v", err)
	}
}

// TestMaxEventAgeIsTheLateWindow: the clamp follows the late window, not
// the retention.
func TestMaxEventAgeIsTheLateWindow(t *testing.T) {
	c, err := load(t, map[string]string{"INGEST_LATE_DAYS": "2", "RETENTION_DAYS": "400"})
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxEventAge() != 48*time.Hour {
		t.Errorf("MaxEventAge = %v, want 48h", c.MaxEventAge())
	}
}

// The variables raw-first PR 6 retired are ignored like any unknown
// one, whatever their value: an old env file still boots.
func TestRetiredVariablesAreIgnored(t *testing.T) {
	c, err := load(t, map[string]string{
		"IDENTITIES_TOP_N": "-1", "RETENTION_EVENTS_AGGREGATE_DAYS": "90", "RETENTION_RAW_DAYS": "0",
		"RETENTION_AGGREGATE_DAYS": "60", "RETENTION_EVENTS_RAW_DAYS": "14",
		"ATTRIBUTE_VALUES_TOP_N": "200", "ATTRIBUTE_BREAKDOWNS_MAX": "7"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Retention.Days != DefaultRetentionDays {
		t.Errorf("Retention.Days = %d, want %d", c.Retention.Days, DefaultRetentionDays)
	}
}

// TestRetiredEngineSettingsAreIgnored: an install that still sets
// ENGINE_MEMORY_LIMIT, ENGINE_MAX_CHILDREN or EVENTS_DIR, whatever the
// value, loads, and the warning names only the ones it sets, each with why.
func TestRetiredEngineSettingsAreIgnored(t *testing.T) {
	for _, c := range []struct {
		vars map[string]string
		want string
	}{
		{map[string]string{"ENGINE_MEMORY_LIMIT": "lots", "ENGINE_MAX_CHILDREN": "0"},
			"ENGINE_MEMORY_LIMIT and ENGINE_MAX_CHILDREN are ignored: SQL runs in an external SQL engine"},
		{map[string]string{"ENGINE_MEMORY_LIMIT": "512MB"}, "ENGINE_MEMORY_LIMIT is ignored: SQL runs in an external SQL engine"},
		{map[string]string{"ENGINE_MAX_CHILDREN": "2"}, "ENGINE_MAX_CHILDREN is ignored: SQL runs in an external SQL engine"},
		{map[string]string{"ENGINE_MAX_CHILDREN": ""}, ""},
		{map[string]string{"QUOTA_CHECK_RATIO": "0.1"}, "QUOTA_CHECK_RATIO is ignored: availability checks no longer count toward event totals"},
		{map[string]string{"ENGINE_MAX_CHILDREN": "2", "EVENTS_DIR": "/srv/events"},
			"ENGINE_MAX_CHILDREN is ignored: SQL runs in an external SQL engine; EVENTS_DIR is ignored: the event files' directory is DATA_DIR"},
	} {
		cfg, err := load(t, c.vars)
		if err != nil {
			t.Fatalf("%v: %v", c.vars, err)
		}
		if got := cfg.IgnoredWarning(); got != c.want {
			t.Errorf("%v: warning = %q, want %q", c.vars, got, c.want)
		}
	}
}

// TestMonitorTimeout: MONITOR_TIMEOUT is whole seconds, 1 to 60 and below
// MONITOR_INTERVAL, 5 unset.
func TestMonitorTimeout(t *testing.T) {
	c, err := load(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Monitor.Timeout != 5*time.Second {
		t.Errorf("default Monitor.Timeout = %v, want 5s", c.Monitor.Timeout)
	}
	for v, want := range map[string]time.Duration{"30": 30 * time.Second, "1": time.Second, "60": time.Minute} {
		c, err := load(t, map[string]string{"MONITOR_TIMEOUT": v, "MONITOR_INTERVAL": "120"})
		if err != nil {
			t.Fatalf("MONITOR_TIMEOUT=%s: %v", v, err)
		}
		if c.Monitor.Timeout != want {
			t.Errorf("MONITOR_TIMEOUT=%s: %v, want %v", v, c.Monitor.Timeout, want)
		}
	}
	for _, v := range []string{"0", "61", "abc", "-1"} {
		if _, err := load(t, map[string]string{"MONITOR_TIMEOUT": v}); err == nil {
			t.Errorf("MONITOR_TIMEOUT=%s accepted", v)
		}
	}
	_, err = load(t, map[string]string{"MONITOR_TIMEOUT": "61"})
	if err == nil || !strings.Contains(err.Error(), "config: MONITOR_TIMEOUT must be between 1 and 60 seconds: 61") {
		t.Errorf("err = %v", err)
	}
	// Strictly below the interval; 5 at the minimum interval of 10 is fine.
	if _, err := load(t, map[string]string{"MONITOR_TIMEOUT": "5", "MONITOR_INTERVAL": "10"}); err != nil {
		t.Errorf("5 s timeout at a 10 s interval: %v", err)
	}
	for _, kv := range [][2]string{{"10", "10"}, {"30", "20"}} {
		_, err := load(t, map[string]string{"MONITOR_TIMEOUT": kv[0], "MONITOR_INTERVAL": kv[1]})
		want := "config: MONITOR_TIMEOUT (" + kv[0] + " seconds) must be below MONITOR_INTERVAL (" + kv[1] + " seconds)"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("timeout %s interval %s: err = %v, want %q", kv[0], kv[1], err, want)
		}
	}
}

// TestMonitorInterval: MONITOR_INTERVAL is whole seconds, 10 to 3600,
// 120 unset.
func TestMonitorInterval(t *testing.T) {
	c, err := load(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Monitor.Interval != 120*time.Second {
		t.Errorf("default Monitor.Interval = %v, want 2m", c.Monitor.Interval)
	}
	for v, want := range map[string]time.Duration{"30": 30 * time.Second, "10": 10 * time.Second, "3600": time.Hour} {
		c, err := load(t, map[string]string{"MONITOR_INTERVAL": v})
		if err != nil {
			t.Fatalf("MONITOR_INTERVAL=%s: %v", v, err)
		}
		if c.Monitor.Interval != want {
			t.Errorf("MONITOR_INTERVAL=%s: %v, want %v", v, c.Monitor.Interval, want)
		}
	}
	for _, v := range []string{"9", "3601", "abc", "0", "-5"} {
		if _, err := load(t, map[string]string{"MONITOR_INTERVAL": v}); err == nil {
			t.Errorf("MONITOR_INTERVAL=%s accepted", v)
		}
	}
	_, err = load(t, map[string]string{"MONITOR_INTERVAL": "9"})
	if err == nil || !strings.Contains(err.Error(), "config: MONITOR_INTERVAL must be between 10 and 3600 seconds: 9") {
		t.Errorf("err = %v", err)
	}
}

// MONITOR_DISABLED is a boolean, false unset.
func TestMonitorPause(t *testing.T) {
	c, err := load(t, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Monitor.Disabled {
		t.Errorf("defaults: %+v, want false", c.Monitor)
	}
	c, err = load(t, map[string]string{"MONITOR_DISABLED": "true"})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Monitor.Disabled {
		t.Errorf("set: %+v, want true", c.Monitor)
	}
	for _, env := range []map[string]string{{"MONITOR_DISABLED": "maybe"}} {
		if _, err := load(t, env); err == nil {
			t.Errorf("%v accepted", env)
		}
	}
}

// TestNotifyConfig: NOTIFY_URL is optional and must parse; a bad one fails
// without echoing it. NOTIFY_REMIND_HOURS is whole hours, 1 to 168, 4 unset.
func TestNotifyConfig(t *testing.T) {
	c, err := load(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Notify.URL != "" || c.Notify.Remind != 4*time.Hour {
		t.Errorf("default Notify = %+v, want URL \"\" and 4h", c.Notify)
	}
	c, err = load(t, map[string]string{"NOTIFY_URL": "ntfy://ntfy.sh/topic", "NOTIFY_REMIND_HOURS": "168"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Notify.URL != "ntfy://ntfy.sh/topic" || c.Notify.Remind != 168*time.Hour {
		t.Errorf("Notify = %+v", c.Notify)
	}
	_, err = load(t, map[string]string{"NOTIFY_URL": "bogus://secret-token@host"})
	if err == nil || !strings.HasPrefix(err.Error(), "config: NOTIFY_URL") {
		t.Errorf("bad NOTIFY_URL: err = %v, want config: NOTIFY_URL…", err)
	}
	if err != nil && strings.Contains(err.Error(), "secret-token") {
		t.Errorf("error leaks the URL: %v", err)
	}
	for _, v := range []string{"0", "169", "abc", "-1"} {
		if _, err := load(t, map[string]string{"NOTIFY_REMIND_HOURS": v}); err == nil {
			t.Errorf("NOTIFY_REMIND_HOURS=%s accepted", v)
		}
	}
	_, err = load(t, map[string]string{"NOTIFY_REMIND_HOURS": "169"})
	if err == nil || !strings.Contains(err.Error(), "config: NOTIFY_REMIND_HOURS must be between 1 and 168: 169") {
		t.Errorf("err = %v", err)
	}
}

// TestNotifyBriefOutage: NOTIFY_BRIEF_OUTAGE_SECONDS is whole seconds, 0
// (off) to 3600, 60 unset.
func TestNotifyBriefOutage(t *testing.T) {
	c, err := load(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Notify.Brief != time.Minute {
		t.Errorf("default Brief = %v, want 1m", c.Notify.Brief)
	}
	for v, want := range map[string]time.Duration{"0": 0, "3600": time.Hour, "300": 5 * time.Minute} {
		c, err := load(t, map[string]string{"NOTIFY_BRIEF_OUTAGE_SECONDS": v})
		if err != nil || c.Notify.Brief != want {
			t.Errorf("NOTIFY_BRIEF_OUTAGE_SECONDS=%s: %v, %v; want %v", v, c.Notify.Brief, err, want)
		}
	}
	for _, v := range []string{"-1", "3601", "abc"} {
		if _, err := load(t, map[string]string{"NOTIFY_BRIEF_OUTAGE_SECONDS": v}); err == nil {
			t.Errorf("NOTIFY_BRIEF_OUTAGE_SECONDS=%s accepted", v)
		}
	}
	_, err = load(t, map[string]string{"NOTIFY_BRIEF_OUTAGE_SECONDS": "3601"})
	if err == nil || !strings.Contains(err.Error(), "config: NOTIFY_BRIEF_OUTAGE_SECONDS must be between 0 and 3600: 3601") {
		t.Errorf("err = %v", err)
	}
}

// TRUSTED_PROXIES defaults to the local ranges, takes a list or "none",
// and refuses the boot on anything else rather than trust the wrong peers.
func TestTrustedProxies(t *testing.T) {
	peer := func(addr string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = addr
		return r
	}
	for value, want := range map[string]map[string]bool{
		"":                   {"127.0.0.1:1": true, "172.18.0.2:1": true, "203.0.113.1:1": false},
		"none":               {"127.0.0.1:1": false},
		"203.0.113.0/24":     {"203.0.113.1:1": true, "127.0.0.1:1": false},
		"local, 203.0.113.1": {"203.0.113.1:1": true, "127.0.0.1:1": true, "203.0.113.2:1": false},
	} {
		c, err := load(t, map[string]string{"TRUSTED_PROXIES": value})
		if err != nil {
			t.Errorf("TRUSTED_PROXIES=%q: %v", value, err)
			continue
		}
		for addr, trusted := range want {
			if got := c.TrustedProxies.TrustsPeer(peer(addr)); got != trusted {
				t.Errorf("TRUSTED_PROXIES=%q: trusts %s = %v, want %v", value, addr, got, trusted)
			}
			if got := c.Console.TrustedProxies.TrustsPeer(peer(addr)); got != trusted {
				t.Errorf("TRUSTED_PROXIES=%q: the console trusts %s = %v, want %v", value, addr, got, trusted)
			}
		}
	}
	for _, v := range []string{"proxy.example.com", "10.0.0.0/40", "10.0.0.1,,10.0.0.2"} {
		if _, err := load(t, map[string]string{"TRUSTED_PROXIES": v}); err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXIES") {
			t.Errorf("TRUSTED_PROXIES=%q: err = %v, want a refusal naming the variable", v, err)
		}
	}
}

func TestAIDSN(t *testing.T) {
	const console = "oauth://cloud.example.com?resource=https://t.example.com"
	cases := []struct {
		name string
		vars map[string]string
		want AIConfig
		err  string // substring of the refusal; "" means it loads
	}{
		{name: "unset is off", vars: nil, want: AIConfig{}},
		{name: "openrouter", vars: map[string]string{"AI_DSN": "openrouter://sk-or-1@openrouter.ai?model=m1&decision_model=d1"},
			want: AIConfig{Mode: "openrouter", Key: "sk-or-1",
				ChatURL:      "https://openrouter.ai/api/v1/chat/completions",
				DecisionsURL: "https://openrouter.ai/api/alpha/decisions",
				Model:        "m1", DecisionModel: "d1", JSONSchema: true}},
		{name: "openrouter chat only, json off", vars: map[string]string{"AI_DSN": "openrouter://k@openrouter.ai?model=m1&json=0"},
			want: AIConfig{Mode: "openrouter", Key: "k",
				ChatURL:      "https://openrouter.ai/api/v1/chat/completions",
				DecisionsURL: "https://openrouter.ai/api/alpha/decisions",
				Model:        "m1"}},
		{name: "openrouter loopback is plain http", vars: map[string]string{"AI_DSN": "openrouter://k@127.0.0.1:8099?decision_model=d1"},
			want: AIConfig{Mode: "openrouter", Key: "k",
				ChatURL:       "http://127.0.0.1:8099/api/v1/chat/completions",
				DecisionsURL:  "http://127.0.0.1:8099/api/alpha/decisions",
				DecisionModel: "d1", JSONSchema: true, Insecure: true}},
		{name: "openrouter localhost is plain http", vars: map[string]string{"AI_DSN": "openrouter://k@localhost:1?model=m"},
			want: AIConfig{Mode: "openrouter", Key: "k",
				ChatURL:      "http://localhost:1/api/v1/chat/completions",
				DecisionsURL: "http://localhost:1/api/alpha/decisions",
				Model:        "m", JSONSchema: true, Insecure: true}},
		{name: "cloud from the console issuer", vars: map[string]string{"AI_DSN": "twillingate://?model=m1&decision_model=d1", "CONSOLE_AUTH_DSN": "oauth://cloud.example.com/tenant?resource=https://t.example.com"},
			want: AIConfig{Mode: "cloud",
				ChatURL:      "https://cloud.example.com/tenant/ai/v1/chat/completions",
				DecisionsURL: "https://cloud.example.com/tenant/ai/v1/decisions",
				Model:        "m1", DecisionModel: "d1", JSONSchema: true}},
		{name: "cloud over oauth+insecure", vars: map[string]string{"AI_DSN": "twillingate://?decision_model=d1", "CONSOLE_AUTH_DSN": "oauth+insecure://cloud.lan:9000?resource=https://t.example.com"},
			want: AIConfig{Mode: "cloud",
				ChatURL:       "http://cloud.lan:9000/ai/v1/chat/completions",
				DecisionsURL:  "http://cloud.lan:9000/ai/v1/decisions",
				DecisionModel: "d1", JSONSchema: true, Insecure: true}},
		{name: "no model", vars: map[string]string{"AI_DSN": "openrouter://k@openrouter.ai"}, err: "model or decision_model"},
		{name: "empty models", vars: map[string]string{"AI_DSN": "openrouter://k@openrouter.ai?model=&decision_model="}, err: "model or decision_model"},
		{name: "openrouter without key", vars: map[string]string{"AI_DSN": "openrouter://openrouter.ai?model=m"}, err: "key"},
		{name: "openrouter with a password", vars: map[string]string{"AI_DSN": "openrouter://k:pw@openrouter.ai?model=m"}, err: "no password"},
		{name: "openrouter without host", vars: map[string]string{"AI_DSN": "openrouter://k@?model=m"}, err: "host"},
		{name: "openrouter with a path", vars: map[string]string{"AI_DSN": "openrouter://k@openrouter.ai/api?model=m"}, err: "path"},
		{name: "unknown parameter", vars: map[string]string{"AI_DSN": "openrouter://k@openrouter.ai?model=m&decision-model=d"}, err: "decision-model"},
		{name: "insecure is not a parameter", vars: map[string]string{"AI_DSN": "openrouter://k@openrouter.ai?model=m&insecure=true"}, err: "insecure"},
		{name: "bad json flag", vars: map[string]string{"AI_DSN": "openrouter://k@openrouter.ai?model=m&json=maybe"}, err: "json"},
		{name: "unknown scheme", vars: map[string]string{"AI_DSN": "openai://k@api.openai.com?model=m"}, err: "scheme"},
		{name: "cloud without console", vars: map[string]string{"AI_DSN": "twillingate://?model=m"}, err: "CONSOLE_AUTH_DSN"},
		{name: "cloud with token console", vars: map[string]string{"AI_DSN": "twillingate://?model=m", "CONSOLE_AUTH_DSN": "token://abc"}, err: "CONSOLE_AUTH_DSN"},
		{name: "cloud with a host", vars: map[string]string{"AI_DSN": "twillingate://cloud.example.com?model=m", "CONSOLE_AUTH_DSN": console}, err: "host"},
		{name: "cloud with a key", vars: map[string]string{"AI_DSN": "twillingate://k@?model=m", "CONSOLE_AUTH_DSN": console}, err: "key"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := load(t, c.vars)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("err = %v, want one naming %q", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.AI != c.want {
				t.Errorf("AI = %+v\nwant %+v", cfg.AI, c.want)
			}
		})
	}
}

// SPAM_FILTER turns the spam check on for the instance, on top of AI_DSN:
// off by default, on only with AI_DSN set, nothing but on or off.
func TestSpamFilter(t *testing.T) {
	const dsn = "openrouter://k@openrouter.ai?model=m"
	for _, c := range []struct {
		name string
		vars map[string]string
		want bool
		err  string
	}{
		{name: "unset is off", vars: map[string]string{"AI_DSN": dsn}},
		{name: "unset without AI is off", vars: nil},
		{name: "on", vars: map[string]string{"AI_DSN": dsn, "SPAM_FILTER": "on"}, want: true},
		{name: "ON", vars: map[string]string{"AI_DSN": dsn, "SPAM_FILTER": "ON"}, want: true},
		{name: "off", vars: map[string]string{"AI_DSN": dsn, "SPAM_FILTER": "off"}},
		{name: "off without AI", vars: map[string]string{"SPAM_FILTER": "off"}},
		{name: "on without AI refuses", vars: map[string]string{"SPAM_FILTER": "on"}, err: "SPAM_FILTER"},
		{name: "a boolean is not on", vars: map[string]string{"AI_DSN": dsn, "SPAM_FILTER": "true"}, err: "SPAM_FILTER"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := load(t, c.vars)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("err = %v, want one naming %q", err, c.err)
				}
				if c.vars["AI_DSN"] == "" && !strings.Contains(err.Error(), "AI_DSN") {
					t.Errorf("err = %v, want it to name AI_DSN too", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.AI.SpamFilter != c.want {
				t.Errorf("SpamFilter = %v, want %v", cfg.AI.SpamFilter, c.want)
			}
		})
	}
}

// An AI_DSN refusal never repeats the DSN: its userinfo is the key.
func TestAIDSNErrorHidesTheKey(t *testing.T) {
	for _, dsn := range []string{
		"openrouter://sk-or-SECRET@openrouter.ai",
		"openrouter://sk-or-SECRET@openrouter.ai/x?model=m",
		"openrouter://sk-or-SECRET@openrouter.ai?model=m&bogus=1",
		"openrouter://sk-or-SECRET@open%zzrouter.ai?model=m",
		"openrouter://user:sk-or-SECRET@openrouter.ai?model=m",
		// The key parses as the scheme (lower-cased by url.Parse).
		"sk-or-v1-SECRET:@openrouter.ai?model=m",
	} {
		_, err := load(t, map[string]string{"AI_DSN": dsn})
		if err == nil {
			t.Fatalf("%s: loaded", dsn)
		}
		if strings.Contains(strings.ToLower(err.Error()), "secret") {
			t.Errorf("error repeats the key: %v", err)
		}
		if strings.HasPrefix(dsn, "sk-") && !strings.Contains(err.Error(), "unsupported scheme") {
			t.Errorf("%s: %v, want the unsupported scheme refusal", dsn, err)
		}
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "LOCALHOST": true, "127.0.0.1": true, "::1": true,
		"127.0.0.2": false, "example.com": false, "": false, "localhost.example.com": false} {
		if got := IsLoopbackHost(host); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}
