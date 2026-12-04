package config_test

import (
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
