package config_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/maxaixs/mandat/backend/internal/config"
)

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
