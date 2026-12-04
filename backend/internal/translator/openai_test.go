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
	"github.com/maxaixs/mandat/backend/internal/translator"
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

// completedResponse is a Responses API result with the three translated fields.
func completedResponse(title, description, text string) string {
	output, err := json.Marshal(map[string]string{
		"title":       title,
		"description": description,
		"text":        text,
	})
	if err != nil {
		panic(err)
	}

	envelope := map[string]any{
		"status": "completed",
		"output": []any{map[string]any{
			"type": "message",
			"content": []any{map[string]any{
				"type": "output_text",
				"text": string(output),
			}},
		}},
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		panic(err)
	}

	return string(raw)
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
		Title:       "Новий заголовок",
		Description: "Новий опис",
		Text:        "Новий текст",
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
		for _, field := range []string{"title", "description", "text"} {
			assert.Contains(t, properties, field, "the schema must describe %q", field)
		}
		required, ok := schema["required"].([]any)
		require.True(t, ok, "the schema must declare required fields")
		assert.ElementsMatch(t, []any{"title", "description", "text"}, required)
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
		{"missing field", completedResponseWithoutText()},
		{"empty title for non-empty source", completedResponse("", "Опис", "Текст")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, requests := openAIServer(t, http.StatusOK, tt.body)
			client, err := translator.New(translator.Config{
				APIKey: "sk-test-key", Model: "gpt-5.6-luna", BaseURL: srv.URL,
			})
			require.NoError(t, err)

			got, err := client.Translate(context.Background(), models.LangUA, models.LangEN, models.TranslationText{
				Title: "Заголовок", Description: "Опис", Text: "Текст",
			})

			require.Error(t, err)
			assert.Empty(t, got.Title, "an invalid output must not be returned as a translation")
			assert.False(t, errors.Is(err, errs.ErrTranslationRejected),
				"a malformed output is retryable, got %v", err)
			assert.Len(t, requests, 1, "no SDK retries")
		})
	}
}

func completedResponseWithoutText() string {
	envelope := map[string]any{
		"status": "completed",
		"output": []any{map[string]any{
			"type": "message",
			"content": []any{map[string]any{
				"type": "output_text",
				"text": `{"title":"Заголовок","description":"Опис"}`,
			}},
		}},
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		panic(err)
	}

	return string(raw)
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
