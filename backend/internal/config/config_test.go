package config_test

import (
	"fmt"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fullYAML = `
log_level: debug
http:
  port: 9000
  secure_cookies: true
  allowed_origins:
    - http://localhost:5173
    - https://mandat.example
  startup_timeout: 20s
  read_header_timeout: 7s
  read_timeout: 11s
  write_timeout: 20s
  idle_timeout: 100s
  shutdown_timeout: 9s
db:
  host: db-host
  port: 5433
  user: dbuser
  database: mandadb
  sslmode: require
`

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func envMap(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

// Representative spot-check that mapstructure tags match the YAML keys.
func TestLoad_ParsesAllSections(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, fullYAML), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	assert.Equal(t, "debug", cfg.LogLevel)
	assert.Equal(t, 9000, cfg.HTTP.Port)
	assert.Equal(t, 20*time.Second, cfg.HTTP.StartupTimeout)
	assert.Equal(t, 20*time.Second, cfg.HTTP.WriteTimeout)
	assert.Equal(t, "db-host", cfg.DB.Host)
	assert.Equal(t, "require", cfg.DB.SSLMode)
	assert.Equal(t, []string{"http://localhost:5173", "https://mandat.example"}, cfg.HTTP.AllowedOrigins)
}

func TestLoad_DefaultsForMissingValues(t *testing.T) {
	const minimalYAML = "db:\n  host: localhost\n  user: mandat\n  database: mandat\n"

	cfg, err := config.Load(writeConfig(t, minimalYAML), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	assert.Equal(t, "info", cfg.LogLevel)
	assert.Equal(t, 8080, cfg.HTTP.Port)
	assert.Equal(t, 15*time.Second, cfg.HTTP.StartupTimeout)
	assert.Equal(t, 5*time.Second, cfg.HTTP.ReadHeaderTimeout)
	assert.Equal(t, 10*time.Second, cfg.HTTP.ReadTimeout)
	assert.Equal(t, 30*time.Second, cfg.HTTP.WriteTimeout)
	assert.Equal(t, 60*time.Second, cfg.HTTP.IdleTimeout)
	assert.Equal(t, 10*time.Second, cfg.HTTP.ShutdownTimeout)
	assert.Equal(t, 5432, cfg.DB.Port)
	assert.Equal(t, "disable", cfg.DB.SSLMode)
	assert.Empty(t, cfg.HTTP.AllowedOrigins)
}

func TestLoad_PasswordOnlyFromEnv(t *testing.T) {
	t.Setenv("DB_PASSWORD", "from-env")

	withPassword := strings.Replace(fullYAML, "  sslmode: require\n", "  password: from-yaml\n  sslmode: disable\n", 1)
	cfg, err := config.Load(writeConfig(t, withPassword), os.Getenv)

	require.NoError(t, err)
	assert.Equal(t, "from-env", cfg.DB.Password)
}

func TestLoad_MissingPasswordFails(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, fullYAML), envMap(nil))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "DB_PASSWORD")
	assert.Nil(t, cfg)
}

// shippedConfigPath resolves the repository's single config file from this
// test file's location, so the assertions do not depend on the working directory.
func shippedConfigPath(t *testing.T) string {
	t.Helper()

	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok, "resolve config test file location")

	return filepath.Join(filepath.Dir(file), "..", "..", "config.yaml")
}

// Guards the single shipped config against drifting back to localhost-only
// values that cannot reach the Docker Compose services by name.
func TestShippedConfig_UsesComposeServiceNames(t *testing.T) {
	cfg, err := config.Load(shippedConfigPath(t), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	assert.Equal(t, "db", cfg.DB.Host)
	assert.Equal(t, "redis:6379", cfg.Redis.Addr)
	assert.Equal(t, "mandat", cfg.DB.Database)
	assert.Equal(t, "mandat", cfg.DB.User)
	assert.Equal(t, 0, cfg.Redis.DB)
	assert.Equal(t, 5*time.Second, cfg.Redis.DialTimeout)
	assert.Equal(t, 8080, cfg.HTTP.Port)

	// A mistyped key (e.g. "nbu-url:") silently falls back to the defaults, so
	// pin both the keys and the values actually shipped in config.yaml.
	assert.Equal(t, "https://bank.gov.ua/NBU_Exchange/exchange", cfg.Rates.NBUURL,
		"config.yaml must set rates.nbu_url to the NBU exchange endpoint")
	assert.Equal(t, "https://20.com.ua/api/v1/prices", cfg.Rates.FuelURL,
		"config.yaml must set rates.fuel_url to the 20.com.ua prices endpoint")

	content, err := os.ReadFile(shippedConfigPath(t))
	require.NoError(t, err)
	assert.Contains(t, string(content), "nbu_url:",
		"config.yaml must spell the rates key nbu_url, not a variant")
	assert.Contains(t, string(content), "fuel_url:",
		"config.yaml must spell the rates key fuel_url, not a variant")
}

// The shipped config must stay secret-free: without DB_PASSWORD the service
// cannot start, and the file itself must not carry a password key.
func TestShippedConfig_HasNoCredentials(t *testing.T) {
	configPath := shippedConfigPath(t)

	cfg, err := config.Load(configPath, envMap(nil))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "DB_PASSWORD")
	assert.Nil(t, cfg)

	content, err := os.ReadFile(configPath)
	require.NoError(t, err)

	// Key-level check: an indentation-trimmed YAML mapping key reads "<key>:",
	// which catches nested keys such as db.password while ignoring prose in
	// comments and values.
	for i, line := range strings.Split(string(content), "\n") {
		key := strings.ToLower(strings.TrimSpace(line))
		assert.False(
			t,
			strings.HasPrefix(key, "password:"),
			"config.yaml line %d must not define a password key: %s",
			i+1,
			line,
		)
	}
}

// dockerfileCopySources extracts the local COPY sources (the last argument is
// the destination). Build-stage copies and glob/. sources are not from the
// build context and are skipped.
func dockerfileCopySources(t *testing.T, dockerfile string) []string {
	t.Helper()

	var sources []string

	for _, line := range strings.Split(dockerfile, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 3 || !strings.EqualFold(fields[0], "COPY") {
			continue
		}

		args := fields[1:]
		fromStage := false

		for len(args) > 0 && strings.HasPrefix(args[0], "--") {
			if strings.HasPrefix(args[0], "--from=") {
				fromStage = true
			}

			args = args[1:]
		}

		if fromStage || len(args) < 2 {
			continue
		}

		for _, src := range args[:len(args)-1] {
			if src == "." || strings.ContainsAny(src, "*?[") {
				continue
			}

			sources = append(sources, src)
		}
	}

	return sources
}

// dockerignored reports whether a single .dockerignore pattern excludes the
// given build-context-relative source path. Patterns are rooted at the build
// context, so a leading slash is insignificant; a trailing slash only means
// directory. A pattern also ignores everything below a directory it matches.
func dockerignored(pattern, src string) bool {
	pattern = strings.TrimSuffix(strings.TrimPrefix(pattern, "/"), "/")
	src = strings.TrimPrefix(src, "/")

	if pattern == "" || src == "" {
		return false
	}

	if matched, err := path.Match(pattern, src); err == nil && matched {
		return true
	}

	// Walk the parent directories so "docs" and "doc*" both exclude "docs/x".
	for dir := path.Dir(src); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if matched, err := path.Match(pattern, dir); err == nil && matched {
			return true
		}
	}

	return false
}

// Pins the .dockerignore semantics the build guard relies on.
func TestDockerignored_MatchesDockerignoreSemantics(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		src     string
		want    bool
	}{
		{
			name:    "exact file name",
			pattern: "README.md",
			src:     "README.md",
			want:    true,
		},
		{
			name:    "extension glob",
			pattern: "*.yaml",
			src:     "config.yaml",
			want:    true,
		},
		{
			name:    "leading slash is relative to context root",
			pattern: "/config.yaml",
			src:     "config.yaml",
			want:    true,
		},
		{
			name:    "directory prefix",
			pattern: "docs",
			src:     "docs/x",
			want:    true,
		},
		{
			name:    "directory prefix with trailing slash",
			pattern: "docs/",
			src:     "docs/nested/x",
			want:    true,
		},
		{
			name:    "different extension does not match",
			pattern: "*.yaml",
			src:     "config.yml",
			want:    false,
		},
		{
			name:    "unrelated file does not match",
			pattern: "docs",
			src:     "README.md",
			want:    false,
		},
		{
			name:    "similar name is not a directory prefix",
			pattern: "docs",
			src:     "docs2/x",
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, dockerignored(tt.pattern, tt.src))
		})
	}
}

// Guards the image build: every file the Dockerfile copies from the build
// context must survive .dockerignore, otherwise COPY fails the build.
const r2MinimalYAML = "db:\n  host: localhost\n  user: mandat\n  database: mandat\n"

func TestLoad_R2EnvWiring(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, r2MinimalYAML), envMap(map[string]string{
		"DB_PASSWORD":          "secret",
		"R2_ACCESS_KEY_ID":     "env-key-id",
		"R2_SECRET_ACCESS_KEY": "env-secret-key",
		"R2_ENDPOINT":          "https://env-account.r2.cloudflarestorage.com",
		"R2_BUCKET":            "env-bucket",
		"R2_PUBLIC_BASE_URL":   "https://media.example.com",
	}))

	require.NoError(t, err)
	assert.Equal(t, "env-key-id", cfg.Storage.AccessKeyID)
	assert.Equal(t, "env-secret-key", cfg.Storage.SecretAccessKey)
	assert.Equal(t, "https://env-account.r2.cloudflarestorage.com", cfg.Storage.Endpoint)
	assert.Equal(t, "env-bucket", cfg.Storage.Bucket)
	assert.Equal(t, "https://media.example.com", cfg.Storage.PublicBaseURL)
}

func TestLoad_R2AccountIDDerivesEndpoint(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, r2MinimalYAML), envMap(map[string]string{
		"DB_PASSWORD":          "secret",
		"R2_ACCOUNT_ID":        "abc123",
		"R2_ACCESS_KEY_ID":     "env-key-id",
		"R2_SECRET_ACCESS_KEY": "env-secret-key",
		"R2_BUCKET":            "env-bucket",
		"R2_PUBLIC_BASE_URL":   "https://media.example.com",
	}))

	require.NoError(t, err)
	assert.Equal(t, "https://abc123.r2.cloudflarestorage.com", cfg.Storage.Endpoint,
		"R2_ACCOUNT_ID must derive the endpoint when none is configured")
}

func TestLoad_PartialStorageConfigFails(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, r2MinimalYAML), envMap(map[string]string{
		"DB_PASSWORD": "secret",
		"R2_BUCKET":   "env-bucket",
	}))

	require.Error(t, err, "a partially configured storage section must fail startup")
	assert.Nil(t, cfg)
	assert.Contains(t, err.Error(), "storage")
}

func TestLoad_EmptyStoragePasses(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, r2MinimalYAML), envMap(map[string]string{
		"DB_PASSWORD": "secret",
	}))

	require.NoError(t, err, "an untouched storage section must keep startup working")
	require.NotNil(t, cfg)
	assert.False(t, cfg.Storage.Configured())
	assert.Empty(t, cfg.Storage.Endpoint)
	assert.Empty(t, cfg.Storage.Bucket)
	assert.Empty(t, cfg.Storage.PublicBaseURL)
}

// The shipped config must keep the pasted-image fetcher bounded: a timeout, a
// byte cap, a redirect cap, and the private-address guard switched on.
func TestLoad_DownloadDefaults(t *testing.T) {
	cfg, err := config.Load(shippedConfigPath(t), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, 15*time.Second, cfg.Download.Timeout)
	assert.Equal(t, int64(10<<20), cfg.Download.MaxBytes)
	assert.Equal(t, 3, cfg.Download.MaxRedirects)
	assert.False(t, cfg.Download.AllowPrivate,
		"the private-address guard must stay on: AllowPrivate is code-only")
}

// A download section in the file may tune the bounds, but it must never lift
// the SSRF guard through a hand-written allowprivate key.
func TestLoad_DownloadOverrides(t *testing.T) {
	const downloadYAML = `
db:
  host: localhost
  user: mandat
  database: mandat
download:
  timeout: 5s
  max_bytes: 1024
  max_redirects: 1
  allowprivate: true
`

	cfg, err := config.Load(writeConfig(t, downloadYAML), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, 5*time.Second, cfg.Download.Timeout)
	assert.Equal(t, int64(1024), cfg.Download.MaxBytes)
	assert.Equal(t, 1, cfg.Download.MaxRedirects)
	assert.False(t, cfg.Download.AllowPrivate,
		"allowprivate in a config file must not lift the SSRF guard")
}

// Upstream rates URLs are configuration now: omitting the rates section must
// keep the production endpoints as viper defaults.
func TestLoad_RatesDefaults(t *testing.T) {
	const ratesMinimalYAML = "db:\n  host: localhost\n  user: mandat\n  database: mandat\n"

	cfg, err := config.Load(writeConfig(t, ratesMinimalYAML), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, "https://bank.gov.ua/NBU_Exchange/exchange", cfg.Rates.NBUURL,
		"rates.nbu_url must default to the NBU exchange endpoint")
	assert.Equal(t, "https://20.com.ua/api/v1/prices", cfg.Rates.FuelURL,
		"rates.fuel_url must default to the 20.com.ua prices endpoint")
}

// An explicit rates section in the file must win over the defaults.
func TestLoad_RatesOverrides(t *testing.T) {
	const ratesYAML = `
db:
  host: localhost
  user: mandat
  database: mandat
rates:
  nbu_url: https://nbu.test/exchange
  fuel_url: https://fuel.test/api/v1/prices
`

	cfg, err := config.Load(writeConfig(t, ratesYAML), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, "https://nbu.test/exchange", cfg.Rates.NBUURL,
		"rates.nbu_url from the file must override the default")
	assert.Equal(t, "https://fuel.test/api/v1/prices", cfg.Rates.FuelURL,
		"rates.fuel_url from the file must override the default")
}

// Upstream rates URLs are required configuration now: a blank or non-http(s)
// value must fail startup instead of leaving the refresh ticker 503ing forever.
func TestLoad_RatesValidation(t *testing.T) {
	const baseYAML = "db:\n  host: localhost\n  user: mandat\n  database: mandat\n"

	const (
		validNBU  = "rates:\n  nbu_url: https://nbu.test/exchange\n"
		validFuel = "  fuel_url: https://fuel.test/api/v1/prices\n"
	)

	tests := []struct {
		name    string
		rates   string
		wantKey string
		wantMsg string
	}{
		{
			name:    "blank nbu url",
			rates:   "rates:\n  nbu_url: \"\"\n" + validFuel,
			wantKey: "rates.nbu_url",
			wantMsg: "rates.nbu_url is required in the config file",
		},
		{
			name:    "whitespace nbu url",
			rates:   "rates:\n  nbu_url: \"   \"\n" + validFuel,
			wantKey: "rates.nbu_url",
			wantMsg: "rates.nbu_url is required in the config file",
		},
		{
			name:    "scheme-less nbu url",
			rates:   "rates:\n  nbu_url: nbu.test/exchange\n" + validFuel,
			wantKey: "rates.nbu_url",
			wantMsg: `rates.nbu_url must be a valid http(s) URL, got "nbu.test/exchange"`,
		},
		{
			name:    "non-http nbu url",
			rates:   "rates:\n  nbu_url: ftp://x\n" + validFuel,
			wantKey: "rates.nbu_url",
			wantMsg: `rates.nbu_url must be a valid http(s) URL, got "ftp://x"`,
		},
		{
			name:    "blank fuel url",
			rates:   validNBU + "  fuel_url: \"\"\n",
			wantKey: "rates.fuel_url",
			wantMsg: "rates.fuel_url is required in the config file",
		},
		{
			name:    "whitespace fuel url",
			rates:   validNBU + "  fuel_url: \"   \"\n",
			wantKey: "rates.fuel_url",
			wantMsg: "rates.fuel_url is required in the config file",
		},
		{
			name:    "scheme-less fuel url",
			rates:   validNBU + "  fuel_url: fuel.test/api/v1/prices\n",
			wantKey: "rates.fuel_url",
			wantMsg: `rates.fuel_url must be a valid http(s) URL, got "fuel.test/api/v1/prices"`,
		},
		{
			name:    "non-http fuel url",
			rates:   validNBU + "  fuel_url: ftp://x\n",
			wantKey: "rates.fuel_url",
			wantMsg: `rates.fuel_url must be a valid http(s) URL, got "ftp://x"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := config.Load(
				writeConfig(t, baseYAML+tt.rates),
				envMap(map[string]string{"DB_PASSWORD": "secret"}),
			)

			require.Error(t, err, "a broken rates section must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.wantKey, "the error must name the offending key")
			assert.Equal(t, tt.wantMsg, err.Error())
		})
	}
}

func TestDockerfileSourcesAreNotDockerignored(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok, "resolve config test file location")

	root := filepath.Join(filepath.Dir(file), "..", "..")

	dockerfile, err := os.ReadFile(filepath.Join(root, "Dockerfile"))
	require.NoError(t, err)

	ignoreContent, err := os.ReadFile(filepath.Join(root, ".dockerignore"))
	require.NoError(t, err)

	sources := dockerfileCopySources(t, string(dockerfile))
	require.Contains(t, sources, "config.yaml", "the Dockerfile must copy the shipped config into the image")

	var ignored []string

	for _, line := range strings.Split(string(ignoreContent), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		ignored = append(ignored, line)
	}

	for _, src := range sources {
		for _, pattern := range ignored {
			if !dockerignored(pattern, src) {
				continue
			}

			assert.Failf(
				t,
				"dockerignored source",
				"Dockerfile copies %q, but .dockerignore pattern %q excludes it from the build context",
				src,
				pattern,
			)
		}
	}
}

// The global per-IP limit ships with a CGNAT-aware default: 300 requests per
// minute, keyed by client IP, reading the real client behind Cloudflare.
func TestLoad_RateLimitDefaults(t *testing.T) {
	const minimalYAML = "db:\n  host: localhost\n  user: mandat\n  database: mandat\n"

	cfg, err := config.Load(writeConfig(t, minimalYAML), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.True(t, cfg.RateLimit.Enabled, "the global rate limit must be on by default")
	assert.Equal(t, int64(300), cfg.RateLimit.Requests)
	assert.Equal(t, time.Minute, cfg.RateLimit.Window)
	assert.Equal(t, []string{"CF-Connecting-IP"}, cfg.HTTP.ClientIPHeaders,
		"the client IP must come from Cloudflare's header by default")
	assert.Empty(t, cfg.HTTP.TrustedProxies, "nobody is trusted by default")
}

// rate_limit.requests, rate_limit.window and http.trusted_proxies must fail
// startup when they cannot work: the window and request validations only
// apply while the limiter is enabled, trusted proxies are validated always
// because the login limiter keys on the same client IP.
func TestLoad_RateLimitValidation(t *testing.T) {
	const baseYAML = "db:\n  host: localhost\n  user: mandat\n  database: mandat\n"

	tests := []struct {
		name    string
		section string
		wantErr string
	}{
		{
			name:    "zero requests",
			section: "rate_limit:\n  requests: 0\n",
			wantErr: "rate_limit.requests",
		},
		{
			name:    "negative requests",
			section: "rate_limit:\n  requests: -5\n",
			wantErr: "rate_limit.requests",
		},
		{
			name:    "window below one second",
			section: "rate_limit:\n  window: 500ms\n",
			wantErr: "rate_limit.window",
		},
		{
			name:    "invalid trusted proxy",
			section: "http:\n  trusted_proxies:\n    - not-a-cidr\n",
			wantErr: "trusted_proxies",
		},
		{
			name:    "invalid trusted proxy while disabled",
			section: "rate_limit:\n  enabled: false\nhttp:\n  trusted_proxies:\n    - not-a-cidr\n",
			wantErr: "trusted_proxies",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := config.Load(
				writeConfig(t, baseYAML+tt.section),
				envMap(map[string]string{"DB_PASSWORD": "secret"}),
			)

			require.Error(t, err, "a broken limit section must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.wantErr,
				"the error must name the offending key")
		})
	}
}

// Switching the limiter off must not require sane tuning values, but an
// invalid trusted proxy still fails because the client IP stays in use.
func TestLoad_RateLimitDisabledSkipsTuningValidation(t *testing.T) {
	const baseYAML = "db:\n  host: localhost\n  user: mandat\n  database: mandat\n"

	tests := []struct {
		name    string
		section string
	}{
		{"zero requests", "rate_limit:\n  enabled: false\n  requests: 0\n"},
		{"negative requests", "rate_limit:\n  enabled: false\n  requests: -1\n"},
		{"tiny window", "rate_limit:\n  enabled: false\n  window: 500ms\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := config.Load(
				writeConfig(t, baseYAML+tt.section),
				envMap(map[string]string{"DB_PASSWORD": "secret"}),
			)

			require.NoError(t, err, "tuning values must be ignored while disabled")
			require.NotNil(t, cfg)
			assert.False(t, cfg.RateLimit.Enabled)
		})
	}
}

// A production Cloudflare setup — explicit CIDRs plus a plain IP — must load.
func TestLoad_TrustedProxiesValidEntries(t *testing.T) {
	const proxyYAML = `db:
  host: localhost
  user: mandat
  database: mandat
http:
  trusted_proxies:
    - 10.0.0.0/8
    - 203.0.113.9
`

	cfg, err := config.Load(writeConfig(t, proxyYAML), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, []string{"10.0.0.0/8", "203.0.113.9"}, cfg.HTTP.TrustedProxies)
}

// --- Loopback addresses ---

// Insecure cookies must stay usable for every loopback origin: the whole
// 127/8 range, bracketed IPv6 loopback and any letter case of localhost.
func TestLoad_SecureCookiesFalse_LoopbackOriginsAccepted(t *testing.T) {
	tests := []struct {
		name    string
		origins []string
	}{
		{"127 of 8 is loopback", []string{"http://127.0.0.2:5173"}},
		{"bracketed ipv6 loopback", []string{"http://[::1]:3000"}},
		{"uppercase scheme and host", []string{"HTTP://LOCALHOST:5173"}},
		{"mixed case host", []string{"http://LocalHost:5173"}},
		{
			name: "all loopback spellings together",
			origins: []string{
				"http://127.0.0.2:5173",
				"http://[::1]:3000",
				"HTTP://LOCALHOST:5173",
				"http://LocalHost:5173",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sb strings.Builder
			sb.WriteString(reviewBaseYAML)
			sb.WriteString("http:\n  secure_cookies: false\n  allowed_origins:\n")
			for _, origin := range tt.origins {
				fmt.Fprintf(&sb, "    - %s\n", origin)
			}

			cfg, err := config.Load(writeConfig(t, sb.String()), reviewEnv(nil))

			require.NoError(t, err, "loopback origins must not require secure cookies")
			require.NotNil(t, cfg)
			assert.Equal(t, tt.origins, cfg.HTTP.AllowedOrigins)
		})
	}
}

// Anything outside loopback still needs secure cookies, even an unroutable
// private address that merely looks local.
func TestLoad_SecureCookiesFalse_NonLoopbackOriginsRejected(t *testing.T) {
	tests := []struct {
		name    string
		origins []string
	}{
		{"production https", []string{"https://mandat.ua"}},
		{"private ipv4", []string{"http://10.0.0.5:5173"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sb strings.Builder
			sb.WriteString(reviewBaseYAML)
			sb.WriteString("http:\n  secure_cookies: false\n  allowed_origins:\n")
			for _, origin := range tt.origins {
				fmt.Fprintf(&sb, "    - %s\n", origin)
			}

			cfg, err := config.Load(writeConfig(t, sb.String()), reviewEnv(nil))

			require.Error(t, err, "a non-loopback origin without secure cookies must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), "secure_cookies")
		})
	}
}

// --- Trusted proxies ---

// In production Caddy reaches the app over a Docker network; unless that network is
// trusted, every visitor shares Caddy's address and one rate limit.
func TestShippedConfig_TrustsTheReverseProxyOnDockerNetworks(t *testing.T) {
	cfg, err := config.Load(shippedConfigPath(t), envMap(map[string]string{"DB_PASSWORD": "secret"}))
	require.NoError(t, err)

	assert.Equal(t, []string{"X-Forwarded-For"}, cfg.HTTP.ClientIPHeaders,
		"Caddy rewrites X-Forwarded-For but passes a client's CF-Connecting-IP through")

	for _, proxy := range []string{"172.18.0.5", "192.168.48.2", "173.245.48.1"} {
		addr := netip.MustParseAddr(proxy)
		trusted := false
		for _, entry := range cfg.HTTP.TrustedProxies {
			if prefix, err := netip.ParsePrefix(entry); err == nil && prefix.Contains(addr) {
				trusted = true
			}
		}
		assert.True(t, trusted, "%s must be a trusted proxy", proxy)
	}
}

// --- Value checks ---

// reviewBaseYAML is the smallest valid file: every omitted section must fall
// back to production-safe defaults.
const reviewBaseYAML = "db:\n  host: localhost\n  user: mandat\n  database: mandat\n"

func reviewEnv(extra map[string]string) func(string) string {
	vars := map[string]string{"DB_PASSWORD": "secret"}
	for k, v := range extra {
		vars[k] = v
	}

	return envMap(vars)
}

// Omitted sections must keep production-safe defaults: a 30s write deadline
// above the 15s image fetch, daily rate refreshes, a 10s provider timeout and
// a 5-requests-per-5-minutes login limit.
func TestLoad_ReviewFixesDefaults(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, reviewBaseYAML), reviewEnv(nil))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, 30*time.Second, cfg.HTTP.WriteTimeout)
	assert.Equal(t, 24*time.Hour, cfg.Rates.RefreshInterval)
	assert.Equal(t, 10*time.Second, cfg.Rates.HTTPTimeout)
	assert.True(t, cfg.LoginRateLimit.Enabled, "the login limit must be on by default")
	assert.Equal(t, int64(5), cfg.LoginRateLimit.Requests)
	assert.Equal(t, 5*time.Minute, cfg.LoginRateLimit.Window)
}

// The image fetch must fit inside the server write deadline, otherwise the
// admin upload always times out at the HTTP layer.
func TestLoad_DownloadTimeoutBelowWriteTimeout(t *testing.T) {
	tests := []struct {
		name     string
		write    string
		download string
		wantErr  string
	}{
		{
			name:     "equal timeouts rejected",
			write:    "  write_timeout: 10s\n",
			download: "  timeout: 10s\n",
			wantErr:  "download.timeout",
		},
		{
			name:     "download above write rejected",
			write:    "  write_timeout: 10s\n",
			download: "  timeout: 15s\n",
			wantErr:  "download.timeout",
		},
		{
			name:     "download below write allowed",
			write:    "  write_timeout: 10s\n",
			download: "  timeout: 5s\n",
			wantErr:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := reviewBaseYAML + "http:\n" + tt.write + "download:\n" + tt.download

			cfg, err := config.Load(writeConfig(t, content), reviewEnv(nil))

			if tt.wantErr == "" {
				require.NoError(t, err)
				require.NotNil(t, cfg)

				return
			}

			require.Error(t, err, "a download that outlasts the write deadline must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// HTTP_SECURE_COOKIES=true must flip a file that ships false for local dev.
func TestLoad_SecureCookiesEnvOverride(t *testing.T) {
	content := reviewBaseYAML + "http:\n  secure_cookies: false\n"

	cfg, err := config.Load(writeConfig(t, content), reviewEnv(map[string]string{"HTTP_SECURE_COOKIES": "true"}))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.True(t, cfg.HTTP.SecureCookies, "HTTP_SECURE_COOKIES=true must override the file value")
}

// Anything but a bool must fail startup instead of silently staying false.
func TestLoad_SecureCookiesEnvInvalid(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, reviewBaseYAML), reviewEnv(map[string]string{"HTTP_SECURE_COOKIES": "nope"}))

	require.Error(t, err, "an invalid HTTP_SECURE_COOKIES value must fail startup")
	assert.Nil(t, cfg)
}

// A comma-separated env list replaces the file origins; entries are trimmed.
func TestLoad_AllowedOriginsEnvOverride(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, reviewBaseYAML), reviewEnv(map[string]string{
		"HTTP_SECURE_COOKIES":  "true",
		"HTTP_ALLOWED_ORIGINS": " https://mandat.ua , https://admin.mandat.ua ",
	}))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, []string{"https://mandat.ua", "https://admin.mandat.ua"}, cfg.HTTP.AllowedOrigins)
}

// Insecure cookies may only serve loopback origins, so a production deploy
// without HTTPS fails fast instead of leaking the session cookie.
func TestLoad_SecureCookiesOriginGuard(t *testing.T) {
	tests := []struct {
		name    string
		secure  bool
		origins []string
		wantErr string
	}{
		{
			name:    "https origin with insecure cookies rejected",
			secure:  false,
			origins: []string{"https://mandat.ua"},
			wantErr: "secure_cookies",
		},
		{
			name:    "loopback origins with insecure cookies allowed",
			secure:  false,
			origins: []string{"http://localhost:5173", "http://127.0.0.1:3000", "http://[::1]:5173"},
			wantErr: "",
		},
		{
			name:    "https origin with secure cookies allowed",
			secure:  true,
			origins: []string{"https://mandat.ua"},
			wantErr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sb strings.Builder
			sb.WriteString(reviewBaseYAML)
			fmt.Fprintf(&sb, "http:\n  secure_cookies: %v\n  allowed_origins:\n", tt.secure)
			for _, origin := range tt.origins {
				fmt.Fprintf(&sb, "    - %s\n", origin)
			}

			cfg, err := config.Load(writeConfig(t, sb.String()), reviewEnv(nil))

			if tt.wantErr == "" {
				require.NoError(t, err)
				require.NotNil(t, cfg)
				assert.Equal(t, tt.origins, cfg.HTTP.AllowedOrigins)

				return
			}

			require.Error(t, err, "a non-local origin without secure cookies must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// Every allowed origin must be an http(s) URL with a host.
func TestLoad_AllowedOriginURLValidation(t *testing.T) {
	for _, origin := range []string{"not a url", "ftp://x"} {
		t.Run(origin, func(t *testing.T) {
			content := reviewBaseYAML + "http:\n  secure_cookies: true\n  allowed_origins:\n    - " + origin + "\n"

			cfg, err := config.Load(writeConfig(t, content), reviewEnv(nil))

			require.Error(t, err, "an invalid allowed origin must fail startup")
			assert.Nil(t, cfg)
		})
	}
}

// The refresh ticker must not spin faster than once a minute, and every
// provider request needs a positive timeout.
func TestLoad_RatesIntervalsValidation(t *testing.T) {
	tests := []struct {
		name    string
		section string
		wantErr string
	}{
		{
			name:    "refresh interval below minimum",
			section: "  refresh_interval: 30s\n",
			wantErr: "refresh_interval",
		},
		{
			name:    "http timeout zero",
			section: "  http_timeout: 0s\n",
			wantErr: "http_timeout",
		},
		{
			name:    "http timeout negative",
			section: "  http_timeout: -5s\n",
			wantErr: "http_timeout",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := reviewBaseYAML + "rates:\n" + tt.section

			cfg, err := config.Load(writeConfig(t, content), reviewEnv(nil))

			require.Error(t, err, "a broken rates interval must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// The login limit is tuned like the global one, but disabling it must skip
// the tuning checks entirely.
func TestLoad_LoginRateLimitValidation(t *testing.T) {
	tests := []struct {
		name    string
		section string
		wantErr string
	}{
		{
			name:    "zero requests rejected",
			section: "  enabled: true\n  requests: 0\n",
			wantErr: "login_rate_limit",
		},
		{
			name:    "tiny window rejected",
			section: "  enabled: true\n  window: 500ms\n",
			wantErr: "login_rate_limit",
		},
		{
			name:    "disabled with zero requests allowed",
			section: "  enabled: false\n  requests: 0\n",
			wantErr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := reviewBaseYAML + "login_rate_limit:\n" + tt.section

			cfg, err := config.Load(writeConfig(t, content), reviewEnv(nil))

			if tt.wantErr == "" {
				require.NoError(t, err, "tuning values must be ignored while disabled")
				require.NotNil(t, cfg)
				assert.False(t, cfg.LoginRateLimit.Enabled)

				return
			}

			require.Error(t, err, "a broken login limit must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

// The shipped file must stay loadable: with the new download/write-timeout
// rule this pins write_timeout above download.timeout, and with the origin
// guard it pins loopback-only origins next to secure_cookies: false.
func TestShippedConfig_LoadsWithPassword(t *testing.T) {
	cfg, err := config.Load(shippedConfigPath(t), reviewEnv(nil))

	require.NoError(t, err, "the shipped config.yaml must load with DB_PASSWORD set")
	require.NotNil(t, cfg)
}

// --- Site ---

func TestLoad_SiteIsOffByDefault(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, fullYAML), envMap(map[string]string{"DB_PASSWORD": "secret"}))

	require.NoError(t, err)
	assert.False(t, cfg.Site.Enabled())
	assert.Empty(t, cfg.Site.BaseURL)
}

func TestLoad_SiteEnvWiring(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, fullYAML), envMap(map[string]string{
		"DB_PASSWORD":   "secret",
		"SITE_DIR":      "/app/site",
		"SITE_BASE_URL": "https://mandat.example/",
	}))

	require.NoError(t, err)
	assert.True(t, cfg.Site.Enabled())
	assert.Equal(t, "/app/site", cfg.Site.Dir)
	assert.Equal(t, "https://mandat.example", cfg.Site.BaseURL, "the trailing slash is dropped")
}

func TestLoad_SiteBaseURLMustBeAnOrigin(t *testing.T) {
	for _, raw := range []string{"mandat.example", "ftp://mandat.example", "https://mandat.example/news", "https://"} {
		t.Run(raw, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, fullYAML), envMap(map[string]string{
				"DB_PASSWORD":   "secret",
				"SITE_BASE_URL": raw,
			}))

			require.Error(t, err)
			assert.Contains(t, err.Error(), "site.base_url")
		})
	}
}

// --- Telegram ---

// Omitted telegram settings must fall back to the public channel page and an
// hourly refresh.
func TestLoad_TelegramDefaults(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, reviewBaseYAML), reviewEnv(nil))

	require.NoError(t, err)
	require.NotNil(t, cfg)
	assert.Equal(t, "https://t.me/mandat_ua", cfg.Telegram.ChannelURL,
		"telegram.channel_url must default to the public channel page")
	assert.Equal(t, time.Hour, cfg.Telegram.RefreshInterval,
		"telegram.refresh_interval must default to an hourly refresh")
}

// Only https://t.me/<name> pages carry a subscriber count, so anything else
// must fail startup.
func TestLoad_TelegramChannelURLValidation(t *testing.T) {
	tests := []struct {
		name       string
		channelURL string
		wantErr    string
	}{
		{
			name:       "public channel accepted",
			channelURL: "https://t.me/mandat_ua",
			wantErr:    "",
		},
		{
			name:       "plain http rejected",
			channelURL: "http://t.me/x",
			wantErr:    "telegram.channel_url",
		},
		{
			name:       "other host rejected",
			channelURL: "https://evil.com/mandat_ua",
			wantErr:    "telegram.channel_url",
		},
		{
			name:       "missing channel name rejected",
			channelURL: "https://t.me/",
			wantErr:    "telegram.channel_url",
		},
		{
			name:       "nested path rejected",
			channelURL: "https://t.me/a/b",
			wantErr:    "telegram.channel_url",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := reviewBaseYAML + "telegram:\n  channel_url: " + tt.channelURL + "\n"

			cfg, err := config.Load(writeConfig(t, content), reviewEnv(nil))

			if tt.wantErr == "" {
				require.NoError(t, err)
				require.NotNil(t, cfg)
				assert.Equal(t, tt.channelURL, cfg.Telegram.ChannelURL)

				return
			}

			require.Error(t, err, "a non-t.me channel URL must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.wantErr,
				"the error must name the offending key")
		})
	}
}

// An explicitly emptied channel_url or a zero refresh_interval must fail
// startup instead of silently polling a broken cadence.
func TestLoad_TelegramExplicitEmptyValuesFailStartup(t *testing.T) {
	tests := []struct {
		name    string
		section string
		wantErr string
	}{
		{
			name:    "empty channel url rejected",
			section: "telegram:\n  channel_url: \"\"\n",
			wantErr: "telegram.channel_url",
		},
		{
			name:    "zero refresh interval rejected",
			section: "telegram:\n  refresh_interval: 0s\n",
			wantErr: "telegram.refresh_interval",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := config.Load(writeConfig(t, reviewBaseYAML+tt.section), reviewEnv(nil))

			require.Error(t, err, "an explicitly emptied telegram value must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.wantErr,
				"the error must name the offending key")
		})
	}
}

// The hourly ticker must not hammer the channel page faster than once a minute.
func TestLoad_TelegramRefreshIntervalValidation(t *testing.T) {
	tests := []struct {
		name     string
		interval string
		wantErr  string
	}{
		{
			name:     "thirty seconds rejected",
			interval: "30s",
			wantErr:  "telegram.refresh_interval",
		},
		{
			name:     "below one minute rejected",
			interval: "59s",
			wantErr:  "telegram.refresh_interval",
		},
		{
			name:     "one minute accepted",
			interval: "1m",
			wantErr:  "",
		},
		{
			name:     "one hour accepted",
			interval: "1h",
			wantErr:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := reviewBaseYAML + "telegram:\n  refresh_interval: " + tt.interval + "\n"

			cfg, err := config.Load(writeConfig(t, content), reviewEnv(nil))

			if tt.wantErr == "" {
				require.NoError(t, err)
				require.NotNil(t, cfg)

				return
			}

			require.Error(t, err, "a sub-minute telegram refresh must fail startup")
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.wantErr,
				"the error must name the offending key")
		})
	}
}

// --- Translation ---

const translationBaseYAML = `
db:
  host: localhost
  user: mandat
  database: mandat
`

func translationEnv(vars map[string]string) func(string) string {
	return func(key string) string {
		if key == "DB_PASSWORD" {
			return "secret"
		}

		return vars[key]
	}
}

func TestLoad_TranslationDefaults(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, translationBaseYAML), translationEnv(nil))

	require.NoError(t, err)
	assert.Equal(t, "gpt-5.6-luna", cfg.Translation.OpenAI.Model)
	assert.Equal(t, 60*time.Second, cfg.Translation.OpenAI.RequestTimeout)
	assert.Equal(t, 10*time.Second, cfg.Translation.Queue.PollInterval)
	assert.Equal(t, 4, cfg.Translation.Queue.Batch)
	assert.Equal(t, 5*time.Minute, cfg.Translation.Queue.Lease)
}

func TestLoad_OpenAIKeyComesFromEnvOnly(t *testing.T) {
	const withYAMLKey = translationBaseYAML + `
translation:
  api_key: from-yaml
`

	cfg, err := config.Load(
		writeConfig(t, withYAMLKey),
		translationEnv(map[string]string{"OPENAI_API_KEY": "from-env"}),
	)

	require.NoError(t, err)
	assert.Equal(t, "from-env", cfg.Translation.OpenAI.APIKey,
		"the YAML api_key must never override the environment")
	assert.True(t, cfg.Translation.Enabled())

	withoutKey, err := config.Load(writeConfig(t, withYAMLKey), translationEnv(nil))
	require.NoError(t, err)
	assert.Empty(t, withoutKey.Translation.OpenAI.APIKey)
	assert.False(t, withoutKey.Translation.Enabled(),
		"the YAML api_key must not enable translation")

	blankEnv, err := config.Load(
		writeConfig(t, withYAMLKey),
		translationEnv(map[string]string{"OPENAI_API_KEY": "   "}),
	)
	require.NoError(t, err)
	assert.False(t, blankEnv.Translation.Enabled(), "a blank key must not enable translation")
}

func TestLoad_TranslationValidation(t *testing.T) {
	tests := []struct {
		name    string
		section string
		key     string
		withKey bool
	}{
		{"poll interval below one second", "  poll_interval: 500ms\n", "poll_interval", false},
		{"zero batch", "  batch: 0\n", "batch", false},
		{"batch above maximum", "  batch: 21\n", "batch", false},
		{"non-positive request timeout", "  request_timeout: 0s\n", "request_timeout", false},
		{"lease equals request timeout", "  request_timeout: 60s\n  lease: 60s\n", "lease", false},
		{"lease below request timeout", "  request_timeout: 60s\n  lease: 30s\n", "lease", false},
		{"model required when key is set", "  model: \"\"\n", "model", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			yaml := translationBaseYAML + "translation:\n" + tt.section
			env := translationEnv(nil)
			if tt.withKey {
				env = translationEnv(map[string]string{"OPENAI_API_KEY": "sk-test"})
			}

			cfg, err := config.Load(writeConfig(t, yaml), env)

			require.Error(t, err)
			assert.Nil(t, cfg)
			assert.Contains(t, err.Error(), tt.key,
				"the validation error must identify the misconfigured field")
		})
	}
}

func TestLoad_ValidTranslationSectionIsAccepted(t *testing.T) {
	const yaml = translationBaseYAML + `
translation:
  model: gpt-5.6-luna
  poll_interval: 2s
  batch: 10
  request_timeout: 45s
  lease: 3m
`

	cfg, err := config.Load(writeConfig(t, yaml), translationEnv(map[string]string{"OPENAI_API_KEY": "sk-test"}))

	require.NoError(t, err)
	assert.Equal(t, "gpt-5.6-luna", cfg.Translation.OpenAI.Model)
	assert.Equal(t, 2*time.Second, cfg.Translation.Queue.PollInterval)
	assert.Equal(t, 10, cfg.Translation.Queue.Batch)
	assert.Equal(t, 45*time.Second, cfg.Translation.OpenAI.RequestTimeout)
	assert.Equal(t, 3*time.Minute, cfg.Translation.Queue.Lease)
	assert.True(t, cfg.Translation.Enabled())
}
