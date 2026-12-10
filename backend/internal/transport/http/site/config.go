// Package site serves the built frontend: it writes the page's title, description and
// link-preview tags into index.html, so bots that do not run the SPA still see them.
package site

// Config is the site section: where the built frontend lives and the public origin.
type Config struct {
	// Dir is the built frontend (frontend/dist); empty keeps the server API-only.
	Dir string `mapstructure:"dir"`
	// BaseURL is the public origin, e.g. https://mandat.ua; empty skips the absolute tags.
	BaseURL string `mapstructure:"base_url"`
}

// Enabled reports whether the server serves the site.
func (c Config) Enabled() bool {
	return c.Dir != ""
}
