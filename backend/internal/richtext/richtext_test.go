package richtext

import (
	"strings"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

// marker is the stored form of the place of the n-th article photo.
func marker(n string) string {
	return `<figure data-photo="` + n + `"></figure>`
}

func TestSanitizeHTML_PhotoMarkers(t *testing.T) {
	m1, m2, m3 := marker("1"), marker("2"), marker("3")

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"between blocks", "<p>a</p>" + m1 + "<h2>b</h2>" + m2 + "<h3>c</h3>",
			"<p>a</p>" + m1 + "<h2>b</h2>" + m2 + "<h3>c</h3>"},
		{"only markers", m1 + m2, m1 + m2},
		{"largest number", marker("99"), marker("99")},
		{
			"extra attributes and content are dropped",
			`<figure class="x" data-photo="3" style="color:red" onclick="x()"><img src="a.jpg"><p>Підпис</p>текст</figure>`,
			m3,
		},
		{"inside a paragraph", "<p>a" + m1 + "b</p>", "<p>a</p>" + m1 + "<p>b</p>"},
		{"inside strong", "<p><strong>a" + m1 + "b</strong></p>",
			"<p><strong>a</strong></p>" + m1 + "<p><strong>b</strong></p>"},
		{"inside a heading", "<h2>a" + m1 + "b</h2>", "<h2>a</h2>" + m1 + "<h2>b</h2>"},
		{"inside a wrapper", "<div>a" + m2 + "b</div>", "<p>a</p>" + m2 + "<p>b</p>"},
		{
			"repeated number is dropped",
			m1 + "<p>a</p>" + m1 + "<p>b</p>" + m2 + m1,
			m1 + "<p>a</p><p>b</p>" + m2,
		},
		{"zero is not a marker", marker("0") + "<p>a</p>", "<p>a</p>"},
		{"a hundred is not a marker", marker("100") + "<p>a</p>", "<p>a</p>"},
		{"a letter is not a marker", marker("x") + "<p>a</p>", "<p>a</p>"},
		{"an empty value is not a marker", marker("") + "<p>a</p>", "<p>a</p>"},
		{"a value with more than a number is not a marker", marker("1 onclick") + "<p>a</p>", "<p>a</p>"},
		{"not a marker keeps its text", `<figure data-photo="0"><p>a</p></figure>`, "<p>a</p>"},
		{"ordinary figure is a block wrapper", "a<figure><p>b</p></figure>c", "<p>a</p><p>b</p><p>c</p>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeHTML(tt.raw)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, got, SanitizeHTML(got), "sanitizing must be idempotent")
		})
	}
}

func TestVisibleText_PhotoMarkersHaveNoText(t *testing.T) {
	assert.Empty(t, VisibleText(marker("1")+marker("2")))
}

func TestStripMarkers(t *testing.T) {
	tests := []struct {
		name string
		html string
		want string
	}{
		{"empty", "", ""},
		{"no markers", "<p>a<br>b</p><h2>c</h2>", "<p>a<br>b</p><h2>c</h2>"},
		{"between blocks", marker("1") + "<p>a</p>" + marker("2") + marker("99") + "<p>b</p>" + marker("3"),
			"<p>a</p><p>b</p>"},
		{"only markers", marker("1") + marker("2"), ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, StripMarkers(tt.html))
		})
	}
}

func TestPlaceMarkers(t *testing.T) {
	m1, m2 := marker("1"), marker("2")

	tests := []struct {
		name     string
		text     string
		original string
		want     string
	}{
		{
			name:     "equal block counts",
			text:     "<p>a</p><h2>b</h2><p>c</p>",
			original: "<p>x</p>" + m1 + "<h2>y</h2><p>z</p>",
			want:     "<p>a</p>" + m1 + "<h2>b</h2><p>c</p>",
		},
		{
			name:     "first and last",
			text:     "<p>a</p><p>b</p>",
			original: m1 + "<p>x</p><p>y</p>" + m2,
			want:     m1 + "<p>a</p><p>b</p>" + m2,
		},
		{
			name:     "two markers in a row keep their order",
			text:     "<p>a</p><p>b</p>",
			original: "<p>x</p>" + m2 + m1 + "<p>y</p>",
			want:     "<p>a</p>" + m2 + m1 + "<p>b</p>",
		},
		{
			name:     "more blocks in the translation",
			text:     "<p>1</p><p>2</p><p>3</p><p>4</p><p>5</p><p>6</p>",
			original: "<p>x</p>" + m1 + "<h3>y</h3>" + m2 + "<p>z</p>",
			want:     "<p>1</p><p>2</p>" + m1 + "<p>3</p><p>4</p>" + m2 + "<p>5</p><p>6</p>",
		},
		{
			name:     "fewer blocks in the translation rounds to the nearest gap",
			text:     "<p>a</p><p>b</p>",
			original: "<p>1</p>" + m1 + "<p>2</p><p>3</p><p>4</p>" + m2 + "<p>5</p>",
			want:     m1 + "<p>a</p><p>b</p>" + m2,
		},
		{
			name:     "markers of the translation are replaced",
			text:     marker("3") + "<p>a</p><p>b</p>" + m1,
			original: "<p>x</p>" + m1 + "<p>y</p>",
			want:     "<p>a</p>" + m1 + "<p>b</p>",
		},
		{
			name:     "original without markers",
			text:     m1 + "<p>a</p>" + m2,
			original: "<p>x</p>",
			want:     "<p>a</p>",
		},
		{
			name:     "original of markers only",
			text:     "<p>a</p><p>b</p>",
			original: m1 + m2,
			want:     m1 + m2 + "<p>a</p><p>b</p>",
		},
		{name: "empty text", text: "", original: "<p>x</p>" + m1 + "<p>y</p>", want: m1},
		{name: "both empty", text: "", original: "", want: ""},
		{
			name:     "line breaks of the translation are lines",
			text:     "<p>раз<br>два<br>три</p>",
			original: "<p>one<br>two</p>" + m1 + "<p>three</p>",
			want:     "<p>раз<br>два</p>" + m1 + "<p>три</p>",
		},
		{
			name:     "two markers in one paragraph with line breaks",
			text:     "<p>1<br>2<br>3</p>",
			original: "<p>a</p>" + m1 + "<p>b</p>" + m2 + "<p>c</p>",
			want:     "<p>1</p>" + m1 + "<p>2</p>" + m2 + "<p>3</p>",
		},
		{
			name:     "a break inside strong is no line break in either text",
			text:     "<p><strong>x<br>y</strong><br>z</p>",
			original: "<p><strong>a<br>b</strong></p>" + m1 + "<p>c</p>",
			want:     "<p><strong>x<br>y</strong></p>" + m1 + "<p>z</p>",
		},
		{
			name:     "a break inside a link is no line break in either text",
			text:     `<p><a href="/x">x<br>y</a><br>z</p>`,
			original: `<p><a href="/a">a<br>b</a></p>` + m1 + "<p>c</p>",
			want:     `<p><a href="/x">x<br>y</a></p>` + m1 + "<p>z</p>",
		},
		{
			name:     "a double break in the translation is one break",
			text:     "<p>1<br><br>2</p>",
			original: "<p>a</p>" + m1 + "<p>b</p>",
			want:     "<p>1</p>" + m1 + "<p>2</p>",
		},
		{
			name:     "a double break in the original is one break",
			text:     "<p>1</p><p>2</p><p>3</p>",
			original: "<p>a<br><br>b</p>" + m1 + "<p>c</p>",
			want:     "<p>1</p><p>2</p>" + m1 + "<p>3</p>",
		},
		{
			name:     "equal line counts, the translation has fewer blocks",
			text:     "<p>1<br>2</p><p>3</p>",
			original: "<p>a</p><p>b</p>" + m1 + "<p>c</p>",
			want:     "<p>1<br>2</p>" + m1 + "<p>3</p>",
		},
		{
			name:     "equal line counts, the translation has more blocks",
			text:     "<p>1</p><p>2</p><p>3</p>",
			original: "<p>a<br>b</p>" + m1 + "<p>c</p>",
			want:     "<p>1</p><p>2</p>" + m1 + "<p>3</p>",
		},
		{
			name:     "different line counts place by the share of the lines",
			text:     "<p>1<br>2<br>3<br>4</p>",
			original: "<p>a</p>" + m1 + "<p>b</p>",
			want:     "<p>1<br>2</p>" + m1 + "<p>3<br>4</p>",
		},
		{
			name:     "not between an h2 and its text",
			text:     "<p>1</p><h2>t</h2><p>2</p><p>3</p>",
			original: "<p>a</p>" + m1 + "<p>b</p>",
			want:     "<p>1</p>" + m1 + "<h2>t</h2><p>2</p><p>3</p>",
		},
		{
			name:     "not between an h3 and its text with line breaks",
			text:     "<p>1</p><h3>t</h3><p>2<br>3</p>",
			original: "<p>a</p>" + m1 + "<p>b</p>",
			want:     "<p>1</p>" + m1 + "<h3>t</h3><p>2<br>3</p>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, PlaceMarkers(tt.text, tt.original))
		})
	}
}

func TestSameWithoutMarkers(t *testing.T) {
	m1, m2 := marker("1"), marker("2")

	tests := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{"both empty", "", "", true},
		{"equal texts", "<h2>t</h2><p>a<br>b</p>", "<h2>t</h2><p>a<br>b</p>", true},
		{"only markers and nothing", m1, "", true},
		{"markers first and last", "<p>a</p>", m1 + "<p>a</p>" + m2, true},
		{"line break split by a marker", "<p>a<br>b<br>c</p>", "<p>a<br>b</p>" + m1 + "<p>c</p>", true},
		{"marker added at a paragraph break", "<p>a</p><p>b</p>", "<p>a</p>" + m1 + "<p>b</p>", true},
		{"marker removed, the split stays", "<p>a</p>" + m1 + "<p>b</p>", "<p>a</p><p>b</p>", true},
		{"marker moved between line breaks", "<p>a</p>" + m1 + "<p>b<br>c</p>", "<p>a<br>b</p>" + m1 + "<p>c</p>", true},
		{"several line breaks split by a marker", "<p>a<br><br>b</p>", "<p>a</p>" + m1 + "<p>b</p>", true},
		{"spaces around the line break", "<p>a <br> b</p>", "<p>a</p>" + m1 + "<p>b</p>", true},
		{
			"a marker at a split and another at a paragraph break",
			"<p>a<br>b</p><p>c</p>",
			"<p>a</p>" + m1 + "<p>b</p>" + m2 + "<p>c</p>",
			true,
		},
		{"markers beside a heading", "<h2>t</h2><p>a<br>b</p>", "<h2>t</h2>" + m2 + "<p>a</p>" + m1 + "<p>b</p>", true},

		{"different words", "<p>a</p><p>b</p>", "<p>a</p><p>c</p>", false},
		{"different words beside a marker", "<p>a<br>b</p>", "<p>a</p>" + m1 + "<p>c</p>", false},
		{"line break became a paragraph break without a marker", "<p>a<br>b</p>", "<p>a</p><p>b</p>", false},
		{"paragraph became a heading", "<p>a</p><p>b</p>", "<h2>a</h2>" + m1 + "<p>b</p>", false},
		{"strong added", "<p>a</p><p>b</p>", "<p><strong>a</strong></p>" + m1 + "<p>b</p>", false},
		{"a word cut without a line break", "<p>ab</p>", "<p>a</p>" + m1 + "<p>b</p>", false},
		{
			"paragraph break changed away from the marker",
			"<p>a<br>b</p><p>c</p>",
			"<p>a</p><p>b</p>" + m1 + "<p>c</p>",
			false,
		},
		{
			"paragraph break added after the marker's place",
			"<p>a</p><p>b<br>c</p>",
			"<p>a</p>" + m1 + "<p>b</p><p>c</p>",
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SameWithoutMarkers(tt.a, tt.b))
			assert.Equal(t, tt.want, SameWithoutMarkers(tt.b, tt.a), "the order of the texts must not matter")
		})
	}
}

func TestPlaceMarkers_BreakBeforeNothingVisibleIsNoLineEnd(t *testing.T) {
	m1 := marker("1")

	// A one-line text keeps its only paragraph whole: the marker goes after it.
	oneLine := "<p>x</p>" + m1 + "<p>y</p>"
	tests := []struct {
		name     string
		text     string
		original string
		want     string
	}{
		{"empty strong", "<p>a<br><strong></strong></p>", oneLine, "<p>a<br><strong></strong></p>" + m1},
		{"empty em nested in strong", "<p>a<br><strong><em></em></strong></p>", oneLine, "<p>a<br><strong><em></em></strong></p>" + m1},
		{"empty quote", "<p>a<br><q></q></p>", oneLine, "<p>a<br><q></q></p>" + m1},
		{"strong of spaces", "<p>a<br><strong> </strong></p>", oneLine, "<p>a<br><strong> </strong></p>" + m1},
		{
			"empty strong after the last of two lines",
			"<p>a<br>b<br><strong></strong></p>",
			"<p>x</p><p>y</p>" + m1 + "<p>z</p>",
			"<p>a</p>" + m1 + "<p>b<br><strong></strong></p>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.text, SanitizeHTML(tt.text), "the input must be sanitized")

			got := PlaceMarkers(tt.text, tt.original)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, got, SanitizeHTML(got))
		})
	}
}

// telegram is the stored form of the place of a Telegram post.
func telegram(post string) string {
	return `<figure data-telegram="` + post + `"></figure>`
}

func TestSanitizeHTML_TelegramMarkers(t *testing.T) {
	t1, t2 := telegram("mandat_ua/1969"), telegram("other_channel/7")
	longest := telegram("a" + strings.Repeat("b", 31) + "/9999999999")

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"alone", t1, t1},
		{"between blocks", "<p>a</p>" + t1 + "<h2>b</h2>" + t2, "<p>a</p>" + t1 + "<h2>b</h2>" + t2},
		{"shortest channel and id", telegram("abcd/1"), telegram("abcd/1")},
		{"longest channel and id", longest, longest},
		{"inside a paragraph", "<p>a" + t1 + "b</p>", "<p>a</p>" + t1 + "<p>b</p>"},
		{
			"extra attributes and content are dropped",
			`<figure class="x" data-telegram="mandat_ua/1969" onclick="x()"><figcaption>Telegram</figcaption>` +
				`<iframe src="https://t.me/mandat_ua/1969"></iframe></figure>`,
			t1,
		},
		{"the first of a post stays", t1 + "<p>a</p>" + t1 + "<p>b</p>" + t2 + t1, t1 + "<p>a</p><p>b</p>" + t2},
		{"channel names ignore case", telegram("Mandat_UA/1969") + "<p>a</p>" + t1, t1 + "<p>a</p>"},
		{"with photo markers", marker("1") + t1 + "<p>a</p>" + t2 + marker("2"),
			marker("1") + t1 + "<p>a</p>" + t2 + marker("2")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeHTML(tt.raw)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, got, SanitizeHTML(got), "sanitizing must be idempotent")
		})
	}
}

func TestSanitizeHTML_InvalidTelegramPostIsNotAMarker(t *testing.T) {
	tests := []struct {
		name string
		post string
	}{
		{"empty", ""},
		{"no id", "mandat_ua"},
		{"empty id", "mandat_ua/"},
		{"id zero", "mandat_ua/0"},
		{"leading zero", "mandat_ua/01"},
		{"id of 11 digits", "mandat_ua/12345678901"},
		{"channel of 3", "abc/1"},
		{"channel of 33", "a" + strings.Repeat("b", 32) + "/1"},
		{"channel starting with a digit", "1mandat/1"},
		{"extra path", "mandat_ua/1/2"},
		{"escaped quote and markup", "mandat_ua/1&quot;&gt;&lt;script&gt;"},
		{"trailing line feed", "mandat_ua/1&#10;"},
		{"javascript", "javascript:alert(1)"},
		{"full URL", "https://t.me/mandat_ua/1969"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, "<p>a</p>", SanitizeHTML("<p>a</p>"+telegram(tt.post)))
		})
	}
}

func TestVisibleText_TelegramMarkerHasNoText(t *testing.T) {
	assert.Empty(t, VisibleText(telegram("mandat_ua/1969")))
}

func TestStripMarkers_TelegramMarkers(t *testing.T) {
	text := telegram("mandat_ua/1969") + "<p>a</p>" + marker("1") + telegram("other_channel/7") + "<p>b</p>"

	assert.Equal(t, "<p>a</p><p>b</p>", StripMarkers(text))
}

func TestPlaceMarkers_TelegramMarkers(t *testing.T) {
	m1, t1, t2 := marker("1"), telegram("mandat_ua/1969"), telegram("other_channel/7")

	tests := []struct {
		name     string
		text     string
		original string
		want     string
	}{
		{
			name:     "equal line counts",
			text:     "<p>a</p><p>b</p>",
			original: "<p>x</p>" + t1 + "<p>y</p>",
			want:     "<p>a</p>" + t1 + "<p>b</p>",
		},
		{
			name:     "with photo markers, in the order of the original",
			text:     "<p>a</p><p>b</p>",
			original: m1 + "<p>x</p>" + t2 + m1 + t1 + "<p>y</p>",
			want:     m1 + "<p>a</p>" + t2 + m1 + t1 + "<p>b</p>",
		},
		{
			name:     "different line counts",
			text:     "<p>1</p><p>2</p><p>3</p><p>4</p>",
			original: "<p>x</p>" + t1 + "<p>y</p>",
			want:     "<p>1</p><p>2</p>" + t1 + "<p>3</p><p>4</p>",
		},
		{
			name:     "a line break is split",
			text:     "<p>раз<br>два</p>",
			original: "<p>one</p>" + t1 + "<p>two</p>",
			want:     "<p>раз</p>" + t1 + "<p>два</p>",
		},
		{
			name:     "markers of the translation are replaced",
			text:     t2 + "<p>a</p><p>b</p>",
			original: "<p>x</p>" + t1 + "<p>y</p>",
			want:     "<p>a</p>" + t1 + "<p>b</p>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, PlaceMarkers(tt.text, tt.original))
		})
	}
}

func TestSameWithoutMarkers_TelegramMarkers(t *testing.T) {
	m1, t1 := marker("1"), telegram("mandat_ua/1969")

	tests := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{"only a marker and nothing", t1, "", true},
		{"added at a paragraph break", "<p>a</p><p>b</p>", "<p>a</p>" + t1 + "<p>b</p>", true},
		{"splits a line break", "<p>a<br>b</p>", "<p>a</p>" + t1 + "<p>b</p>", true},
		{"beside a photo marker", "<p>a<br>b</p>", "<p>a</p>" + m1 + t1 + "<p>b</p>", true},
		{"different words beside a marker", "<p>a<br>b</p>", "<p>a</p>" + t1 + "<p>c</p>", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SameWithoutMarkers(tt.a, tt.b))
			assert.Equal(t, tt.want, SameWithoutMarkers(tt.b, tt.a), "the order of the texts must not matter")
		})
	}
}
