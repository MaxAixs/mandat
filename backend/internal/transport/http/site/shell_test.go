package site

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const themeScript = `
      try { document.documentElement.dataset.theme = 'light' } catch {}
    `

// connectWithGoogle is connect-src up to the upload origins.
const connectWithGoogle = "connect-src 'self' https://*.googletagmanager.com " +
	"https://*.google-analytics.com https://*.google.com"

const testIndex = `<!doctype html>
<html lang="uk">
  <head>
    <meta charset="UTF-8" />
    <script>` + themeScript + `</script>
    <title>МАНДАТ — новини, інсайди, аналітика</title>
    <script type="module" crossorigin src="/assets/index-abc.js"></script>
  </head>
  <body><div id="root"></div></body>
</html>
`

func writeIndex(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, IndexFile), []byte(content), 0o600))

	return dir
}

func TestLoadShell_MissingIndexFails(t *testing.T) {
	_, err := LoadShell(t.TempDir())
	require.Error(t, err)
}

func TestLoadShell_WithoutTitleFails(t *testing.T) {
	_, err := LoadShell(writeIndex(t, `<html lang="uk"><head></head><body></body></html>`))
	require.Error(t, err)
}

func TestShell_RawIsTheFileUnchanged(t *testing.T) {
	shell, err := LoadShell(writeIndex(t, testIndex))
	require.NoError(t, err)

	assert.Equal(t, testIndex, string(shell.Raw()))
	assert.Equal(t, "МАНДАТ — новини, інсайди, аналітика", shell.DefaultTitle())
}

func TestShell_RenderReplacesTitleAndLang(t *testing.T) {
	shell, err := LoadShell(writeIndex(t, testIndex))
	require.NoError(t, err)

	page := string(shell.Render(Meta{
		Title:       `Заголовок "в лапках" — МАНДАТ`,
		Headline:    `Заголовок "в лапках"`,
		Description: "Опис <статті>",
		Image:       "https://cdn.example.com/cover.webp",
		URL:         "https://mandat.example/news/zagolovok",
		Type:        TypeArticle,
		Lang:        "en",
		Locale:      "en_GB",
		Alternates: []Alternate{
			{HrefLang: "uk", URL: "https://mandat.example/news/zagolovok"},
			{HrefLang: "x-default", URL: "https://mandat.example/news/zagolovok"},
		},
	}))

	assert.Contains(t, page, `<html lang="en">`)
	assert.NotContains(t, page, "новини, інсайди, аналітика")
	assert.Equal(t, 1, strings.Count(page, "<title>"))
	assert.Contains(t, page, `<title>Заголовок &#34;в лапках&#34; — МАНДАТ</title>`)
	assert.Contains(t, page, `<meta name="description" content="Опис &lt;статті&gt;">`)
	assert.Contains(t, page, `<meta property="og:title" content="Заголовок &#34;в лапках&#34;">`)
	assert.Contains(t, page, `<meta property="og:image" content="https://cdn.example.com/cover.webp">`)
	assert.Contains(t, page, `<meta property="og:type" content="article">`)
	assert.Contains(t, page, `<meta property="og:locale" content="en_GB">`)
	assert.Contains(t, page, `<meta name="twitter:card" content="summary_large_image">`)
	assert.Contains(t, page, `<link rel="canonical" href="https://mandat.example/news/zagolovok">`)
	assert.Contains(t, page, `<meta property="og:url" content="https://mandat.example/news/zagolovok">`)
	assert.Contains(t, page, `<link rel="alternate" hreflang="uk" href="https://mandat.example/news/zagolovok">`)
	assert.Contains(t, page, `<link rel="alternate" hreflang="x-default"`)
	assert.Contains(t, page, `<script type="module" crossorigin src="/assets/index-abc.js"></script>`)
	assert.NotContains(t, page, `name="robots"`)
}

func TestShell_RenderSkipsEmptyTags(t *testing.T) {
	shell, err := LoadShell(writeIndex(t, testIndex))
	require.NoError(t, err)

	page := string(shell.Render(Meta{Title: "Сторінка", NoIndex: true}))

	assert.Contains(t, page, `<html lang="uk">`, "an empty Lang keeps the file's lang")
	assert.Contains(t, page, `<meta name="robots" content="noindex">`)
	assert.Contains(t, page, `<meta name="twitter:card" content="summary">`)
	for _, absent := range []string{"og:image", "og:url", "canonical", "hreflang", `name="description"`} {
		assert.NotContains(t, page, absent)
	}
	assert.NotContains(t, page, "application/ld+json")
}

func TestShell_RenderWritesJSONLD(t *testing.T) {
	shell, err := LoadShell(writeIndex(t, testIndex))
	require.NoError(t, err)

	jsonld := `{"@context":"https://schema.org","@type":"NewsArticle","headline":"Новина"}`
	page := string(shell.Render(Meta{Title: "Новина — МАНДАТ", JSONLD: jsonld}))

	assert.Contains(t, page, `<script type="application/ld+json">`+jsonld+`</script>`)
}

func TestShell_ContentSecurityPolicyAllowsInlineScriptsByHash(t *testing.T) {
	shell, err := LoadShell(writeIndex(t, testIndex))
	require.NoError(t, err)

	sum := sha256.Sum256([]byte(themeScript))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"

	csp := shell.ContentSecurityPolicy()
	assert.Contains(t, csp, "script-src 'self' https://*.googletagmanager.com "+hash+";")
	assert.Equal(t, 1, strings.Count(csp, "'sha256-"), "a script with src is not hashed")
	assert.Contains(t, csp, "frame-ancestors 'none'")
	assert.Contains(t, csp, connectWithGoogle+";")
	assert.NotContains(t, csp, "'unsafe-eval'")
}

func TestShell_ContentSecurityPolicyFrameSources(t *testing.T) {
	shell, err := LoadShell(writeIndex(t, testIndex))
	require.NoError(t, err)

	_, rest, found := strings.Cut(shell.ContentSecurityPolicy(), "frame-src ")
	require.True(t, found)
	sources, _, _ := strings.Cut(rest, ";")

	assert.ElementsMatch(t,
		[]string{"https://www.youtube-nocookie.com", "https://player.vimeo.com", "https://t.me"},
		strings.Fields(sources))
}

func TestShell_ContentSecurityPolicyAllowsUploadOrigins(t *testing.T) {
	shell, err := LoadShell(writeIndex(t, testIndex),
		"https://acc.r2.cloudflarestorage.com/bucket", "", "not a url", "https://acc.r2.cloudflarestorage.com")
	require.NoError(t, err)

	assert.Contains(t, shell.ContentSecurityPolicy(), connectWithGoogle+" https://acc.r2.cloudflarestorage.com;")
}
