package translator_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/pkg/translator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// capturedRequest is one request the OpenAI client sent to the stub server.
type capturedRequest struct {
	method string
	path   string
	body   map[string]any
}

// openAIServer answers every request with a fixed status and body and records
// what the client sent, so assertions run on the test goroutine.
func openAIServer(t *testing.T, status int, body string) (*httptest.Server, chan capturedRequest) {
	t.Helper()

	requests := make(chan capturedRequest, 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		requests <- capturedRequest{method: r.Method, path: r.URL.Path, body: payload}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	return srv, requests
}

// translationOutput is a complete strict-schema translation result.
type translationOutput struct {
	Title           string   `json:"title"`
	TabTitle        string   `json:"tab_title"`
	Description     string   `json:"description"`
	Text            string   `json:"text"`
	MetaDescription string   `json:"meta_description"`
	Tags            []string `json:"tags"`
	CoverCaption    string   `json:"cover_caption"`
	ImageCaptions   []string `json:"image_captions"`
	VideoCaption    string   `json:"video_caption"`
}

// translationEnvelope wraps a result object in a completed Responses API answer.
func translationEnvelope(output any) string {
	result, err := json.Marshal(output)
	if err != nil {
		panic(err)
	}

	envelope := map[string]any{
		"status": "completed",
		"output": []any{map[string]any{
			"type": "message",
			"content": []any{map[string]any{
				"type": "output_text",
				"text": string(result),
			}},
		}},
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		panic(err)
	}

	return string(raw)
}

// completedResponse is a complete result whose new fields are empty, matching
// a source that only has the three legacy fields.
func completedResponse(title, description, text string) string {
	return translationEnvelope(translationOutput{
		Title:         title,
		TabTitle:      "",
		Description:   description,
		Text:          text,
		Tags:          []string{},
		ImageCaptions: []string{},
	})
}

// fullTranslationSource has a non-empty value in every translatable field.
func fullTranslationSource() models.TranslationText {
	return models.TranslationText{
		Title:           "Заголовок",
		TabTitle:        "Вкладка",
		Description:     "Опис",
		Text:            "Текст статті",
		MetaDescription: "SEO опис",
		Tags:            []string{"Технології", "NASA"},
		CoverCaption:    "Підпис обкладинки",
		ImageCaptions:   []string{"Перше зображення", "Друге зображення"},
		VideoCaption:    "Підпис відео",
	}
}

// fullTranslationOutput translates every field of fullTranslationSource.
func fullTranslationOutput() translationOutput {
	return translationOutput{
		Title:           "Заголовок перекладу",
		TabTitle:        "Вкладка перекладу",
		Description:     "Опис перекладу",
		Text:            "Текст перекладу",
		MetaDescription: "SEO переклад",
		Tags:            []string{"Технології переклад", "NASA переклад"},
		CoverCaption:    "Підпис обкладинки переклад",
		ImageCaptions:   []string{"Перше переклад", "Друге переклад"},
		VideoCaption:    "Підпис відео переклад",
	}
}

// withTranslationOutput returns a completed envelope built from the full result
// after mutate is applied, so one broken field can be staged at a time.
func withTranslationOutput(mutate func(*translationOutput)) string {
	output := fullTranslationOutput()
	mutate(&output)

	return translationEnvelope(output)
}

// nested looks up a nested JSON value recorded in a request.
func nested(t *testing.T, m map[string]any, keys ...string) any {
	t.Helper()

	var current any = m
	for _, key := range keys {
		object, ok := current.(map[string]any)
		require.True(t, ok, "expected an object at %q, got %T", key, current)
		current, ok = object[key]
		require.True(t, ok, "missing key %q", key)
	}

	return current
}

// mentionsLanguage accepts either the language code or its English name, so
// the instruction text is checked for meaning rather than a fixed phrasing.
func mentionsLanguage(instructions string, lang models.Lang) bool {
	needles := map[models.Lang][]string{
		models.LangUA: {"uk", "ukrainian"},
		models.LangRU: {"ru", "russian"},
		models.LangEN: {"en", "english"},
	}
	lowered := strings.ToLower(instructions)
	for _, needle := range needles[lang] {
		if strings.Contains(lowered, needle) {
			return true
		}
	}

	return false
}

func TestNew_RequiresAPIKeyAndModel(t *testing.T) {
	tests := []struct {
		name string
		cfg  translator.Config
	}{
		{"no key", translator.Config{Model: "gpt-5.6-luna"}},
		{"blank key", translator.Config{APIKey: "   ", Model: "gpt-5.6-luna"}},
		{"no model", translator.Config{APIKey: "sk-test"}},
		{"blank model", translator.Config{APIKey: "sk-test", Model: "  "}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := translator.New(tt.cfg)

			require.Error(t, err)
			assert.Nil(t, client)
		})
	}

	client, err := translator.New(translator.Config{APIKey: "sk-test", Model: "gpt-5.6-luna"})
	require.NoError(t, err)
	assert.NotNil(t, client)
}

func TestTranslate_SendsResponsesRequestWithStrictSchema(t *testing.T) {
	srv, requests := openAIServer(t, http.StatusOK, completedResponse("Новий заголовок", "Новий опис", "Новий текст"))
	client, err := translator.New(translator.Config{
		APIKey:         "sk-test-key",
		Model:          "gpt-5.6-luna",
		BaseURL:        srv.URL,
		RequestTimeout: 5 * time.Second,
	})
	require.NoError(t, err)

	got, err := client.Translate(context.Background(), models.LangUA, models.LangRU, models.TranslationText{
		Title:       "Заголовок",
		Description: "Опис",
		Text:        "Текст статті",
	})

	require.NoError(t, err)
	assert.Equal(t, models.TranslationText{
		Title:         "Новий заголовок",
		Description:   "Новий опис",
		Text:          "Новий текст",
		Tags:          []string{},
		ImageCaptions: []string{},
	}, got)

	select {
	case request := <-requests:
		assert.Equal(t, http.MethodPost, request.method)
		assert.Equal(t, "/responses", request.path)
		assert.Equal(t, "gpt-5.6-luna", request.body["model"], "the configured model must be used")

		instructions, ok := nested(t, request.body, "instructions").(string)
		require.True(t, ok, "instructions must be a string")
		assert.True(t, mentionsLanguage(instructions, models.LangUA),
			"instructions must name the source language, got %q", instructions)
		assert.True(t, mentionsLanguage(instructions, models.LangRU),
			"instructions must name the target language, got %q", instructions)

		format := nested(t, request.body, "text", "format")
		assert.Equal(t, "json_schema", nested(t, request.body, "text", "format", "type"))
		require.NotNil(t, format)
		schema, ok := format.(map[string]any)["schema"].(map[string]any)
		require.True(t, ok, "the text format must carry a JSON schema")
		properties, ok := schema["properties"].(map[string]any)
		require.True(t, ok, "the schema must declare properties")
		for _, field := range []string{
			"title", "tab_title", "description", "text",
			"meta_description", "tags", "cover_caption", "image_captions", "video_caption",
		} {
			assert.Contains(t, properties, field, "the schema must describe %q", field)
		}
		required, ok := schema["required"].([]any)
		require.True(t, ok, "the schema must declare required fields")
		assert.ElementsMatch(t, []any{
			"title", "tab_title", "description", "text",
			"meta_description", "tags", "cover_caption", "image_captions", "video_caption",
		}, required)
		assert.Equal(t, true, nested(t, request.body, "text", "format", "strict"),
			"the JSON-schema format must be strict")

		input, err := json.Marshal(request.body["input"])
		require.NoError(t, err)
		for _, source := range []string{"Заголовок", "Опис", "Текст статті"} {
			assert.Contains(t, string(input), source, "the source text must reach the request")
		}
	default:
		t.Fatal("no request reached the stub server")
	}
}

func TestTranslate_NewFieldsRoundTrip(t *testing.T) {
	source := fullTranslationSource()
	want := models.TranslationText{
		Title:           "Заголовок перекладу",
		TabTitle:        "Вкладка перекладу",
		Description:     "Опис перекладу",
		Text:            "Текст перекладу",
		MetaDescription: "SEO переклад",
		Tags:            []string{"Технології переклад", "NASA переклад"},
		CoverCaption:    "Підпис обкладинки переклад",
		ImageCaptions:   []string{"Перше переклад", "Друге переклад"},
		VideoCaption:    "Підпис відео переклад",
	}
	srv, requests := openAIServer(t, http.StatusOK, translationEnvelope(fullTranslationOutput()))
	client, err := translator.New(translator.Config{
		APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL,
	})
	require.NoError(t, err)

	got, err := client.Translate(context.Background(), models.LangUA, models.LangRU, source)

	require.NoError(t, err)
	assert.Equal(t, want, got, "every new field must be decoded into TranslationText")

	select {
	case request := <-requests:
		input, ok := request.body["input"].(string)
		require.True(t, ok, "the request input must be a JSON string")
		var sent map[string]any
		require.NoError(t, json.Unmarshal([]byte(input), &sent))
		assert.Equal(t, source.TabTitle, sent["tab_title"])
		assert.Equal(t, source.MetaDescription, sent["meta_description"])
		assert.Equal(t, source.CoverCaption, sent["cover_caption"])
		assert.Equal(t, []any{"Технології", "NASA"}, sent["tags"])
		assert.Equal(t, []any{"Перше зображення", "Друге зображення"}, sent["image_captions"])
		assert.Equal(t, source.VideoCaption, sent["video_caption"])

		format := nested(t, request.body, "text", "format")
		require.NotNil(t, format)
		schema, ok := format.(map[string]any)["schema"].(map[string]any)
		require.True(t, ok, "the text format must carry a JSON schema")
		properties, ok := schema["properties"].(map[string]any)
		require.True(t, ok, "the schema must declare properties")
		for _, field := range []string{"tab_title", "meta_description", "tags", "cover_caption", "image_captions"} {
			assert.Contains(t, properties, field, "the schema must describe %q", field)
		}
		required, ok := schema["required"].([]any)
		require.True(t, ok, "the schema must declare required fields")
		assert.Contains(t, required, "tab_title")
		assert.Contains(t, required, "meta_description")
		assert.Contains(t, required, "tags")
		assert.Contains(t, required, "cover_caption")
		assert.Contains(t, required, "image_captions")
		assert.Contains(t, required, "video_caption")
		assert.Contains(t, properties, "video_caption")
	default:
		t.Fatal("no request reached the stub server")
	}
}

func TestTranslate_TabTitleTrimsAndKeepsEmptySourceEmpty(t *testing.T) {
	t.Run("result tab title is trimmed", func(t *testing.T) {
		srv, _ := openAIServer(t, http.StatusOK, withTranslationOutput(func(o *translationOutput) {
			o.TabTitle = "  Вкладка перекладу  "
		}))
		client, err := translator.New(translator.Config{
			APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL,
		})
		require.NoError(t, err)

		got, err := client.Translate(context.Background(), models.LangUA, models.LangRU, fullTranslationSource())

		require.NoError(t, err)
		assert.Equal(t, "Вкладка перекладу", got.TabTitle)
	})

	t.Run("empty source tab title stays empty", func(t *testing.T) {
		source := fullTranslationSource()
		source.TabTitle = ""
		output := fullTranslationOutput()
		output.TabTitle = ""
		srv, _ := openAIServer(t, http.StatusOK, translationEnvelope(output))
		client, err := translator.New(translator.Config{
			APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL,
		})
		require.NoError(t, err)

		got, err := client.Translate(context.Background(), models.LangUA, models.LangRU, source)

		require.NoError(t, err)
		assert.Empty(t, got.TabTitle)
	})

	t.Run("empty source tab title rejects an invented translation", func(t *testing.T) {
		source := fullTranslationSource()
		source.TabTitle = ""
		output := fullTranslationOutput()
		output.TabTitle = "Вигадана вкладка"
		srv, _ := openAIServer(t, http.StatusOK, translationEnvelope(output))
		client, err := translator.New(translator.Config{
			APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL,
		})
		require.NoError(t, err)

		got, err := client.Translate(context.Background(), models.LangUA, models.LangRU, source)

		require.NoError(t, err)
		assert.Empty(t, got.TabTitle, "an empty source tab title must not become non-empty")
	})
}

func TestTranslate_PermanentHTTPStatusesAreRejected(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 422} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv, requests := openAIServer(t, status, `{"error":{"message":"bad request"}}`)
			client, err := translator.New(translator.Config{
				APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL,
			})
			require.NoError(t, err)

			_, err = client.Translate(context.Background(), models.LangUA, models.LangEN, models.TranslationText{Title: "Заголовок"})
			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrTranslationRejected),
				"status %d must be a permanent rejection, got %v", status, err)
			assert.Len(t, requests, 1, "the SDK must not retry a rejected request")
		})
	}
}

func TestTranslate_TransientHTTPStatusesAreRetryable(t *testing.T) {
	for _, status := range []int{429, 500} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv, requests := openAIServer(t, status, `{"error":{"message":"try later"}}`)
			client, err := translator.New(translator.Config{
				APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL,
			})
			require.NoError(t, err)

			_, err = client.Translate(context.Background(), models.LangUA, models.LangEN, models.TranslationText{Title: "Заголовок"})
			require.Error(t, err)
			assert.False(t, errors.Is(err, errs.ErrTranslationRejected),
				"status %d must be retryable, got %v", status, err)
			assert.Len(t, requests, 1, "retries belong to the worker, not the SDK")
		})
	}
}

func TestTranslate_BadOutputIsRetryable(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"incomplete status", `{"status":"incomplete","output":[]}`},
		{"malformed JSON output", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"not json"}]}]}`},
		{"missing field", completedResponseWithoutField("text")},
		{"missing tab title", completedResponseWithoutField("tab_title")},
		{"missing meta description", completedResponseWithoutField("meta_description")},
		{"missing tags", completedResponseWithoutField("tags")},
		{"missing image caption", completedResponseWithoutField("cover_caption")},
		{"missing image captions", completedResponseWithoutField("image_captions")},
		{"missing video caption", completedResponseWithoutField("video_caption")},
		{"emptied video caption", withTranslationOutput(func(o *translationOutput) { o.VideoCaption = "" })},
		{"empty title for non-empty source", withTranslationOutput(func(o *translationOutput) { o.Title = "" })},
		{"emptied tab title", withTranslationOutput(func(o *translationOutput) { o.TabTitle = "" })},
		{"emptied meta description", withTranslationOutput(func(o *translationOutput) { o.MetaDescription = "" })},
		{"emptied image caption", withTranslationOutput(func(o *translationOutput) { o.CoverCaption = "" })},
		{"emptied tag element", withTranslationOutput(func(o *translationOutput) { o.Tags = []string{"", "NASA переклад"} })},
		{"emptied image caption element", withTranslationOutput(func(o *translationOutput) {
			o.ImageCaptions = []string{"Перше переклад", ""}
		})},
		{"tags length mismatch", withTranslationOutput(func(o *translationOutput) { o.Tags = []string{"Технології переклад"} })},
		{"image captions length mismatch", withTranslationOutput(func(o *translationOutput) {
			o.ImageCaptions = []string{"Перше переклад"}
		})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, requests := openAIServer(t, http.StatusOK, tt.body)
			client, err := translator.New(translator.Config{
				APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL,
			})
			require.NoError(t, err)

			got, err := client.Translate(context.Background(), models.LangUA, models.LangEN, fullTranslationSource())

			require.Error(t, err)
			assert.Empty(t, got.Title, "an invalid output must not be returned as a translation")
			assert.False(t, errors.Is(err, errs.ErrTranslationRejected),
				"a malformed output is retryable, got %v", err)
			assert.Len(t, requests, 1, "no SDK retries")
		})
	}
}

// completedResponseWithoutField stages an otherwise complete result with one field missing.
func completedResponseWithoutField(field string) string {
	output := map[string]any{
		"title":            "Заголовок перекладу",
		"tab_title":        "Вкладка перекладу",
		"description":      "Опис перекладу",
		"text":             "Текст перекладу",
		"meta_description": "SEO переклад",
		"tags":             []string{"Технології переклад", "NASA переклад"},
		"cover_caption":    "Підпис обкладинки переклад",
		"image_captions":   []string{"Перше переклад", "Друге переклад"},
		"video_caption":    "Підпис відео переклад",
	}
	delete(output, field)

	return translationEnvelope(output)
}

func TestTranslate_NeverLeaksAPIKeyInErrors(t *testing.T) {
	const secret = "sk-should-never-be-logged-123456"
	srv, _ := openAIServer(t, http.StatusUnauthorized, `{"error":{"message":"invalid api key"}}`)
	client, err := translator.New(translator.Config{
		APIKey: secret, Model: "gpt-5.6-luna", BaseURL: srv.URL,
	})
	require.NoError(t, err)

	_, err = client.Translate(context.Background(), models.LangUA, models.LangEN, models.TranslationText{Title: "Заголовок"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), secret)
}

// --- Rich text ---

func TestTranslate_InstructsToKeepHTMLTags(t *testing.T) {
	srv, requests := openAIServer(t, http.StatusOK, translationEnvelope(fullTranslationOutput()))
	client, err := translator.New(translator.Config{APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL})
	require.NoError(t, err)

	_, err = client.Translate(context.Background(), models.LangUA, models.LangRU, fullTranslationSource())

	require.NoError(t, err)
	require.Len(t, requests, 1)
	instructions, ok := nested(t, (<-requests).body, "instructions").(string)
	require.True(t, ok)
	lowered := strings.ToLower(instructions)
	assert.Contains(t, lowered, "html")
	assert.Contains(t, lowered, "tag")
}

func TestTranslate_VideoCaption(t *testing.T) {
	tests := []struct {
		name   string
		source string
		output string
		want   string
	}{
		{"translated and trimmed", "Підпис", "  Подпись  ", "Подпись"},
		{"empty source stays empty", "", "", ""},
		{"invented caption is dropped", "", "Выдумка", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := fullTranslationSource()
			source.VideoCaption = tt.source
			output := fullTranslationOutput()
			output.VideoCaption = tt.output
			srv, _ := openAIServer(t, http.StatusOK, translationEnvelope(output))
			client, err := translator.New(translator.Config{
				APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL,
			})
			require.NoError(t, err)

			got, err := client.Translate(context.Background(), models.LangUA, models.LangRU, source)

			require.NoError(t, err)
			assert.Equal(t, tt.want, got.VideoCaption)
		})
	}
}
