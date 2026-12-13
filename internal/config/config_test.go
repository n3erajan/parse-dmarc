package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caarlos0/env/v11"
)

// A Maildir is the intake instead of a mailbox, so IMAP credentials are not
// required when one is configured.
func TestValidateMaildirNeedsNoIMAP(t *testing.T) {
	cfg := &Config{Maildir: MaildirConfig{Path: "/srv/mail/dmarc/Maildir"}}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("a configured Maildir must validate without IMAP settings, got %v", err)
	}

	if err := (&Config{}).Validate(); err == nil {
		t.Fatal("want an error when neither a Maildir nor an IMAP host is configured")
	}
}

func TestMaildirPathFromEnv(t *testing.T) {
	t.Setenv("MAILDIR_PATH", "/srv/mail/dmarc/Maildir")

	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Maildir.Path != "/srv/mail/dmarc/Maildir" {
		t.Fatalf("want MAILDIR_PATH in the config, got %q", cfg.Maildir.Path)
	}
}

func TestMaildirDeadletterBoxFromEnv(t *testing.T) {
	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Maildir.DeadletterMailbox != "DEADLETTER" {
		t.Fatalf("want the IMAP_DEADLETTER_BOX default, got %q", cfg.Maildir.DeadletterMailbox)
	}

	t.Setenv("IMAP_DEADLETTER_BOX", "BROKEN")
	if err := env.Parse(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Maildir.DeadletterMailbox != "BROKEN" {
		t.Fatalf("want IMAP_DEADLETTER_BOX in the config, got %q", cfg.Maildir.DeadletterMailbox)
	}
}

// The dashboard serves the domains and sending hosts collected from the
// mailbox, so it stays on the machine that runs it unless an operator says
// otherwise. The container images set SERVER_HOST because the port mapping
// reaches the interface, not loopback.
func TestServerHostDefaultsToLoopback(t *testing.T) {
	t.Setenv("DATABASE_PATH", filepath.Join(t.TempDir(), "db.sqlite"))
	t.Setenv("SERVER_HOST", "")

	cfg, err := Load(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Host != DefaultServerHost {
		t.Fatalf("want the %s default, got %q", DefaultServerHost, cfg.Server.Host)
	}
}

func TestServerHostFromEnv(t *testing.T) {
	t.Setenv("DATABASE_PATH", filepath.Join(t.TempDir(), "db.sqlite"))
	t.Setenv("SERVER_HOST", "0.0.0.0")

	cfg, err := Load(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Host != "0.0.0.0" {
		t.Fatalf("want SERVER_HOST to win over the default, got %q", cfg.Server.Host)
	}
}

// GenerateSample writes a file an operator copies, and the file overrides the
// environment. Pinning the address there would beat SERVER_HOST in silence, so
// the sample leaves the key out and the default still comes from Load.
func TestGenerateSampleLeavesHostToTheEnvironment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := GenerateSample(path); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		Server map[string]any `json:"server"`
	}
	if err := json.Unmarshal(data, &sample); err != nil {
		t.Fatal(err)
	}
	if _, ok := sample.Server["host"]; ok {
		t.Fatalf("a sample that names the host would override SERVER_HOST, got:\n%s", data)
	}

	t.Setenv("DATABASE_PATH", filepath.Join(dir, "db.sqlite"))
	t.Setenv("SERVER_HOST", "0.0.0.0")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Host != "0.0.0.0" {
		t.Fatalf("want SERVER_HOST to reach the generated sample, got %q", cfg.Server.Host)
	}
}

// Dashboard credentials ride the same env-first/file-overrides loading as
// every other setting, and the sample must not pin empty auth values that
// would silently override SERVER_AUTH_* from the environment.
func TestServerAuthFromEnv(t *testing.T) {
	t.Setenv("DATABASE_PATH", filepath.Join(t.TempDir(), "db.sqlite"))
	t.Setenv("SERVER_AUTH_USERNAME", "operator")
	t.Setenv("SERVER_AUTH_PASSWORD", "s3cret")

	cfg, err := Load(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.AuthUsername != "operator" || cfg.Server.AuthPassword != "s3cret" {
		t.Fatalf("want env credentials in the loaded config, got user=%q password=%q",
			cfg.Server.AuthUsername, cfg.Server.AuthPassword)
	}
	if !cfg.Server.AuthEnabled() {
		t.Fatal("want AuthEnabled once username and password are set")
	}
}

func TestGenerateSampleLeavesAuthUnsetAndShowsGeoIP(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := GenerateSample(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		Server map[string]any `json:"server"`
		GeoIP  map[string]any `json:"geoip"`
	}
	if err := json.Unmarshal(data, &sample); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"auth_username", "auth_password", "auth_password_hash"} {
		if _, ok := sample.Server[key]; ok {
			t.Fatalf("sample must leave %s to the environment, got:\n%s", key, data)
		}
	}
	if got, ok := sample.GeoIP["country_db_path"]; !ok || got != "" {
		t.Fatalf("sample should show an empty geoip.country_db_path, got %v:\n%s", sample.GeoIP, data)
	}
}

func TestGeoIPPathFromEnv(t *testing.T) {
	t.Setenv("DATABASE_PATH", filepath.Join(t.TempDir(), "db.sqlite"))
	t.Setenv("GEOIP_COUNTRY_DB_PATH", "/srv/geo/GeoLite2-Country.mmdb")

	cfg, err := Load(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GeoIP.CountryDBPath != "/srv/geo/GeoLite2-Country.mmdb" {
		t.Fatalf("want GEOIP_COUNTRY_DB_PATH in the config, got %q", cfg.GeoIP.CountryDBPath)
	}
}

func TestOIDCFromEnv(t *testing.T) {
	t.Setenv("DATABASE_PATH", filepath.Join(t.TempDir(), "db.sqlite"))
	t.Setenv("OIDC_ENABLED", "true")
	t.Setenv("OIDC_ISSUER", "https://keycloak.example.com/realms/dmarc")
	t.Setenv("OIDC_CLIENT_ID", "parse-dmarc")
	t.Setenv("OIDC_CLIENT_SECRET", "secret")
	t.Setenv("OIDC_ALLOWED_GROUPS", "/dmarc-admins,/dmarc-viewers")
	t.Setenv("OIDC_SCOPES", "profile groups")

	cfg, err := Load(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.OIDC.Enabled || cfg.OIDC.Issuer != "https://keycloak.example.com/realms/dmarc" {
		t.Fatalf("OIDC settings did not load from env: %+v", cfg.OIDC)
	}
	if len(cfg.OIDC.AllowedGroups) != 2 || cfg.OIDC.AllowedGroups[0] != "/dmarc-admins" {
		t.Fatalf("allowed groups = %v, want two parsed entries", cfg.OIDC.AllowedGroups)
	}
	if !strings.HasPrefix(cfg.OIDC.Scopes, "openid ") {
		t.Fatalf("scopes = %q, want openid added ahead of the configured scopes", cfg.OIDC.Scopes)
	}
	if cfg.OIDC.UsernameClaim != "preferred_username" || cfg.OIDC.GroupsClaim != "groups" {
		t.Fatalf("claim defaults = %q/%q, want preferred_username/groups", cfg.OIDC.UsernameClaim, cfg.OIDC.GroupsClaim)
	}
}

func TestOIDCNormalizedDefaults(t *testing.T) {
	oidc := OIDCConfig{}.Normalized()
	if oidc.Scopes != "openid profile email" {
		t.Fatalf("empty scopes normalized to %q", oidc.Scopes)
	}
	if oidc.ButtonLabel != "Sign in with Keycloak" || oidc.UsernameClaim != "preferred_username" {
		t.Fatalf("defaults = %+v, want the Keycloak defaults", oidc)
	}
}

func TestGenerateSampleIncludesDisabledOIDC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := GenerateSample(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		OIDC map[string]any `json:"oidc"`
	}
	if err := json.Unmarshal(data, &sample); err != nil {
		t.Fatal(err)
	}
	if enabled, ok := sample.OIDC["enabled"]; !ok || enabled != false {
		t.Fatalf("sample oidc.enabled = %v, want false:\n%s", sample.OIDC["enabled"], data)
	}
	if sample.OIDC["issuer"] == "" {
		t.Fatalf("sample should show an issuer placeholder:\n%s", data)
	}
}
