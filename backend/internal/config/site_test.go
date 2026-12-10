package config_test

import (
	"testing"

	"github.com/maxaixs/mandat/backend/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
