package richtext

import (
	"strings"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
)

func TestTextFormat(t *testing.T) {
	assert.Equal(t, "plain", string(models.TextFormatPlain))
	assert.Equal(t, "html", string(models.TextFormatHTML))

	tests := []struct {
		name   string
		format models.TextFormat
		want   bool
	}{
		{"plain", models.TextFormatPlain, true},
		{"html", models.TextFormatHTML, true},
		{"empty", "", false},
		{"other", "other", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.format.Valid(),
				"format %q validity must be %v", string(tt.format), tt.want)
		})
	}
}

func TestPlainToHTML_ParagraphsAndBreaks(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", "  \n\t\n   ", ""},
		{"single paragraph", "Перший абзац.", "<p>Перший абзац.</p>"},
		{
			"blank line separates paragraphs and single newline becomes br",
			"Перший абзац.\n\nДругий рядок\nнаступний",
			"<p>Перший абзац.</p><p>Другий рядок<br>наступний</p>",
		},
		{
			"spaces-only blank line separates paragraphs",
			"Перший абзац.\n   \nДругий абзац.",
			"<p>Перший абзац.</p><p>Другий абзац.</p>",
		},
		{
			"CRLF handled like LF",
			"Перший абзац.\r\n\r\nДругий рядок\r\nнаступний",
			"<p>Перший абзац.</p><p>Другий рядок<br>наступний</p>",
		},
		{
			"outer blank lines and whitespace trimmed",
			"\n\n  \nПерший абзац.\n  \n\n",
			"<p>Перший абзац.</p>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, PlainToHTML(tt.raw))
		})
	}
}

func TestPlainToHTML_EscapesLegacyMarkup(t *testing.T) {
	got := PlainToHTML(`7 < 8 & "x" <script>alert(1)</script>`)

	assert.Equal(t,
		`<p>7 &lt; 8 &amp; &#34;x&#34; &lt;script&gt;alert(1)&lt;/script&gt;</p>`,
		got)
	assert.NotContains(t, got, "<script>")
	assert.Contains(t, got, "&lt;script&gt;")
}

func TestSanitizeHTML_AllowlistAndAttributes(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			"allowlisted elements are kept",
			`<h2>Заголовок</h2><h3>Підзаголовок</h3><p><strong>жирний</strong> <em>курсив</em> <q>«цитата»</q></p>`,
			`<h2>Заголовок</h2><h3>Підзаголовок</h3><p><strong>жирний</strong> <em>курсив</em> <q>«цитата»</q></p>`,
		},
		{
			"br is serialized without self-closing slash",
			`<p>перший<br/>другий<br />третій<br>четвертий</p>`,
			`<p>перший<br>другий<br>третій<br>четвертий</p>`,
		},
		{
			"classes styles event handlers and unknown attributes are stripped",
			`<p class="lead" style="color:red" onclick="alert(1)" data-x="1" id="p1">text <strong class="b" style="font-weight:bold">bold</strong></p>`,
			`<p>text <strong>bold</strong></p>`,
		},
		{
			"script and style elements are dropped with their contents",
			`<p>before</p><script>alert(1)</script><style>body{display:none}</style><p>after</p>`,
			`<p>before</p><p>after</p>`,
		},
		{
			"harmless unknown tags are unwrapped keeping text",
			`<div>hello <span>world</span></div>`,
			`<p>hello world</p>`,
		},
		{
			"unknown tags inside allowed blocks are unwrapped",
			`<p><span>hello</span> <font color="red">world</font></p>`,
			`<p>hello world</p>`,
		},
		{
			"top-level inline run is wrapped in one paragraph",
			`hello <strong>world</strong>`,
			`<p>hello <strong>world</strong></p>`,
		},
		{
			"top-level whitespace between blocks is ignored",
			" \n <h2>Заголовок</h2> \n <p>Текст</p> \n",
			`<h2>Заголовок</h2><p>Текст</p>`,
		},
		{"empty input", "", ""},
		{"whitespace-only input", "  \n\t ", ""},
		{"empty paragraph is dropped", "<p></p>", ""},
		{"paragraph with br only is dropped", "<p><br></p>", ""},
		{"whitespace-only paragraph is dropped", "<p>   </p>", ""},
		{"script only", "<script>alert(1)</script>", ""},
		{"style only", "<style>body{}</style>", ""},
		{
			"markup-free translator output becomes safe paragraphs",
			"Перший.\n\nДругий\nрядок",
			"<p>Перший.</p><p>Другий<br>рядок</p>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SanitizeHTML(tt.raw))
		})
	}
}

func TestSanitizeHTML_EscapesTextAmpersandsAndQuotes(t *testing.T) {
	got := SanitizeHTML(`<p>A &amp; B "quote" &lt;tag&gt;</p>`)

	assert.Contains(t, got, "A &amp; B")
	assert.Contains(t, got, "&lt;tag&gt;")
	assert.NotContains(t, got, `B "quote"`)
	assert.True(t,
		strings.Contains(got, "&#34;quote&#34;") || strings.Contains(got, "&quot;quote&quot;"),
		"quotes in text must be escaped, got %q", got)
}

func TestSanitizeHTML_SafeLinkURLs(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		text     string
		wantHref string
		external bool
	}{
		{
			"http with query string",
			`<a href="http://example.com/a?x=1&amp;y=2">link</a>`,
			"link",
			`href="http://example.com/a?x=1&amp;y=2"`,
			true,
		},
		{
			"https",
			`<a href="https://example.com">site</a>`,
			"site",
			`href="https://example.com"`,
			true,
		},
		{
			"bare domain gets https scheme",
			`<a href="example.com/news">news</a>`,
			"news",
			`href="https://example.com/news"`,
			true,
		},
		{
			"mailto has no target or rel",
			`<a href="mailto:news@example.com">mail</a>`,
			"mail",
			`href="mailto:news@example.com"`,
			false,
		},
		{
			"root-relative path has no target or rel",
			`<a href="/news/item">item</a>`,
			"item",
			`href="/news/item"`,
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeHTML(tt.raw)

			assert.Contains(t, got, tt.wantHref)
			assert.Contains(t, got, ">"+tt.text+"</a>")
			if tt.external {
				assert.Contains(t, got, `target="_blank" rel="noopener noreferrer"`)
			} else {
				assert.NotContains(t, got, "target=")
				assert.NotContains(t, got, "rel=")
			}
		})
	}
}

func TestSanitizeHTML_UnsafeLinkURLsKeepText(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		text string
	}{
		{"javascript scheme", `<a href="javascript:alert(1)">click</a>`, "click"},
		{"data scheme", `<a href="data:text/html,x">data link</a>`, "data link"},
		{"protocol-relative host", `<a href="//evil.example">evil</a>`, "evil"},
		{"backslash after slash", `<a href="/\evil">backslash</a>`, "backslash"},
		{"backslash in host", `<a href="https://exa\mple.com">bad host</a>`, "bad host"},
		{"space in host", `<a href="http://exa mple.com">bad space</a>`, "bad space"},
		{"empty href", `<a href="">empty</a>`, "empty"},
		{"bare percent in host", `<a href="https://exa%mple.com">percent host</a>`, "percent host"},
		{"bare percent as host", `<a href="https://%/path">only percent</a>`, "only percent"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeHTML(tt.raw)

			assert.Contains(t, got, tt.text, "link text must survive an unsafe URL")
			assert.NotContains(t, got, "href=")
			assert.NotContains(t, got, "target=")
			assert.NotContains(t, got, "rel=")
			assert.NotContains(t, got, "javascript:")
			assert.NotContains(t, got, "data:")
		})
	}
}

func TestSanitizeHTML_ReplacesInputLinkAttributes(t *testing.T) {
	external := SanitizeHTML(
		`<a href="https://example.com" target="_self" rel="nofollow">external</a>`)
	assert.Contains(t, external, `href="https://example.com"`)
	assert.Contains(t, external, `target="_blank" rel="noopener noreferrer"`)
	assert.NotContains(t, external, `target="_self"`)
	assert.NotContains(t, external, `rel="nofollow"`)

	internal := SanitizeHTML(
		`<a href="/news/item" target="_blank" rel="noopener noreferrer">internal</a>`)
	assert.Contains(t, internal, `href="/news/item"`)
	assert.Contains(t, internal, `>internal</a>`)
	assert.NotContains(t, internal, "target=")
	assert.NotContains(t, internal, "rel=")
}

func TestNormalize_HTMLUsesSanitizer(t *testing.T) {
	got := Normalize(
		`<p>Hello <script>alert(1)</script><strong>world</strong></p>`,
		models.TextFormatHTML)
	assert.Equal(t, "<p>Hello <strong>world</strong></p>", got)
}

func TestNormalize_PlainAndEmptyFormatUsePlainToHTML(t *testing.T) {
	raw := "<script>alert(1)</script>\n\nДругий\nрядок"
	want := "<p>&lt;script&gt;alert(1)&lt;/script&gt;</p><p>Другий<br>рядок</p>"

	for _, format := range []models.TextFormat{models.TextFormatPlain, ""} {
		t.Run("format_"+string(format), func(t *testing.T) {
			assert.Equal(t, want, Normalize(raw, format))
		})
	}
}

func TestVisibleText_ExtractsAndCollapsesText(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"whitespace", "  \n\t ", ""},
		{"empty paragraph", "<p></p>", ""},
		{"br only", "<p><br></p>", ""},
		{"nbsp entity", "<p>&nbsp;</p>", ""},
		{"literal NBSP", "<p>\u00a0</p>", ""},
		{"space in paragraph", "<p> </p>", ""},
		{"plain text", "abc", "abc"},
		{"paragraph", "<p>Текст</p>", "Текст"},
		{"heading", "<h2>Заголовок</h2>", "Заголовок"},
		{"nested inline", "<p><strong>жирний</strong></p>", "жирний"},
		{"decodes entities", "<p>A &amp; B</p>", "A & B"},
		{"collapses whitespace", "<p>  Перший   рядок\n  другий  </p>", "Перший рядок другий"},
		{"script contributes no visible text", "<script>alert(1)</script>", ""},
		{"script ignored next to text", "<p>Текст</p><script>alert(1)</script>", "Текст"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, VisibleText(tt.raw))
		})
	}
}

func TestSanitizeHTML_KeepsLinksWithBarePercent(t *testing.T) {
	tests := []struct {
		name     string
		href     string
		wantHref string
	}{
		{"path", "https://example.com/sale-100%", "https://example.com/sale-100%"},
		{"query", "https://example.com/s?q=100%", "https://example.com/s?q=100%"},
		{"fragment", "https://example.com/a#100%", "https://example.com/a#100%"},
		{"bare domain", "example.com/sale-100%", "https://example.com/sale-100%"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeHTML(`<p><a href="` + tt.href + `">x</a></p>`)

			assert.Equal(t,
				`<p><a href="`+tt.wantHref+`" target="_blank" rel="noopener noreferrer">x</a></p>`,
				got)
		})
	}
}

func TestSanitizeHTML_KeepsSpacesInsideInlineRuns(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			"space between inline elements",
			"<strong>a</strong> <em>b</em>",
			"<p><strong>a</strong> <em>b</em></p>",
		},
		{
			"run is trimmed before a block",
			"<strong>a</strong>\n<p>b</p>",
			"<p><strong>a</strong></p><p>b</p>",
		},
		{
			"run is trimmed at both ends",
			"<p>a</p>\n <em>b</em> \n",
			"<p>a</p><p><em>b</em></p>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SanitizeHTML(tt.raw))
		})
	}
}

func TestSanitizeHTML_BlockWrappersAreParagraphBoundaries(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"paragraphs in a div", "<div><p>one</p><p>two</p></div>", "<p>one</p><p>two</p>"},
		{"list items", "<ul><li>one</li><li>two</li></ul>", "<p>one</p><p>two</p>"},
		{"sibling divs", "<div>a</div><div>b</div>", "<p>a</p><p>b</p>"},
		{"text around a nested block", "<div>a<p>b</p>c</div>", "<p>a</p><p>b</p><p>c</p>"},
		{"blockquote", "a<blockquote>b</blockquote>c", "<p>a</p><p>b</p><p>c</p>"},
		{"block inside an unknown inline tag", "<span><div>a</div><div>b</div></span>", "<p>a</p><p>b</p>"},
		{"h1 becomes h2", "<h1>t</h1>", "<h2>t</h2>"},
		{"h4 to h6 become h3", "<h4>a</h4><h5>b</h5><h6>c</h6>", "<h3>a</h3><h3>b</h3><h3>c</h3>"},
		{"heading in a wrapper stays a heading", "<div><h2>t</h2>a</div>", "<h2>t</h2><p>a</p>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeHTML(tt.raw)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, got, SanitizeHTML(got), "sanitizing must be idempotent")
		})
	}
}

func TestSanitizeHTML_DropsTrailingBreaks(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"one trailing br", "<p>a<br>b<br></p>", "<p>a<br>b</p>"},
		{"several trailing brs", "<p>a<br><br></p>", "<p>a</p>"},
		{"whitespace between trailing brs", "<p>a<br> <br></p>", "<p>a</p>"},
		{"whitespace around a trailing br", "<p>a <br>\n</p>", "<p>a</p>"},
		{"h2", "<h2>a<br></h2>", "<h2>a</h2>"},
		{"h3", "<h3>a<br> <br></h3>", "<h3>a</h3>"},
		{"block followed by another", "<p>a<br></p><p>b<br></p>", "<p>a</p><p>b</p>"},
		{"inline run before a block", "a<br><p>b</p>", "<p>a</p><p>b</p>"},
		{"br in the middle stays", "<p>a<br>b</p>", "<p>a<br>b</p>"},
		{"double br in the middle stays", "<p>a<br><br>b<br></p>", "<p>a<br><br>b</p>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeHTML(tt.raw)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, got, SanitizeHTML(got), "sanitizing must be idempotent")
		})
	}
}
