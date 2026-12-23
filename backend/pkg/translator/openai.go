// Package translator translates article texts with the OpenAI Responses API.
// It is an infrastructure adapter: the service layer sees only domain values.
package translator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/responses"
)

// defaultRequestTimeout bounds a request when the config leaves the timeout unset.
const defaultRequestTimeout = time.Minute

// languageNames are the English names the instructions use for the site languages.
var languageNames = map[models.Lang]string{
	models.LangUA: "Ukrainian",
	models.LangRU: "Russian",
	models.LangEN: "English",
}

// stringArraySchema is the JSON schema of a list of strings.
var stringArraySchema = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}

// resultSchema is the strict JSON schema of a translation result.
var resultSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"title":            map[string]any{"type": "string"},
		"tab_title":        map[string]any{"type": "string"},
		"description":      map[string]any{"type": "string"},
		"text":             map[string]any{"type": "string"},
		"meta_description": map[string]any{"type": "string"},
		"tags":             stringArraySchema,
		"cover_caption":    map[string]any{"type": "string"},
		"image_captions":   stringArraySchema,
		"video_caption":    map[string]any{"type": "string"},
	},
	"required": []string{
		"title", "tab_title", "description", "text", "meta_description", "tags", "cover_caption", "image_captions",
		"video_caption",
	},
	"additionalProperties": false,
}

// instructionsTemplate tells the model how to translate a news article; %s are language names.
const instructionsTemplate = `You are a professional news translator. Translate the news article ` +
	`from %s into %s. The input is a JSON object with "title", "tab_title" (the optional browser ` +
	`tab title), "description", "text", ` +
	`"meta_description" (an SEO summary), "tags" (short keywords), "cover_caption" (the cover photo ` +
	`caption), "image_captions" (one caption per photo) and "video_caption" (the caption under the ` +
	`video); return the same fields translated. ` +
	`"text" is HTML: keep every HTML tag and attribute exactly as it is, in the same order, and ` +
	`translate only the text between the tags; add no tags or Markdown. ` +
	`Translate faithfully: keep the meaning, names, numbers, dates, quotes and paragraph breaks; ` +
	`add, omit or comment on nothing. Use the standard %s spelling of people, places and ` +
	`organisations. Keep an empty field or list entry empty, and keep every list the same length ` +
	`and order.`

// Config selects the OpenAI model and bounds one translation request.
type Config struct {
	// APIKey comes only from the OPENAI_API_KEY environment variable.
	APIKey string `mapstructure:"-"`
	Model  string `mapstructure:"model"`
	// BaseURL overrides the OpenAI endpoint; empty means the SDK default.
	BaseURL string `mapstructure:"base_url"`
	// RequestTimeout bounds one translation request.
	RequestTimeout time.Duration `mapstructure:"request_timeout"`
}

// responseCreator is the part of the OpenAI client the translator needs.
type responseCreator interface {
	New(ctx context.Context, body responses.ResponseNewParams, opts ...option.RequestOption) (*responses.Response, error)
}

// OpenAI implements service.Translator.
type OpenAI struct {
	client  responseCreator
	model   string
	timeout time.Duration
}

// New creates an OpenAI translator; the API key and the model are required.
// The SDK does not retry: the translation queue owns the retry policy.
func New(cfg Config) (*OpenAI, error) {
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, errors.New("openai api key is required")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return nil, errors.New("openai model is required")
	}

	opts := []option.RequestOption{option.WithAPIKey(apiKey), option.WithMaxRetries(0)}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	timeout := cfg.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	client := openai.NewClient(opts...)

	return &OpenAI{client: &client.Responses, model: model, timeout: timeout}, nil
}

// translationJSON is the wire form of the translatable fields; nil marks a missing field.
type translationJSON struct {
	Title           *string   `json:"title"`
	TabTitle        *string   `json:"tab_title"`
	Description     *string   `json:"description"`
	Text            *string   `json:"text"`
	MetaDescription *string   `json:"meta_description"`
	Tags            *[]string `json:"tags"`
	CoverCaption    *string   `json:"cover_caption"`
	ImageCaptions   *[]string `json:"image_captions"`
	VideoCaption    *string   `json:"video_caption"`
}

// Translate translates in from one site language into another.
// 400, 401, 403, 404 and 422 answers wrap errs.ErrTranslationRejected; other failures,
// an incomplete response and an empty or malformed result are plain (retryable) errors.
func (t *OpenAI) Translate(
	ctx context.Context,
	from models.Lang,
	to models.Lang,
	in models.TranslationText,
) (models.TranslationText, error) {
	tags, captions := nonNil(in.Tags), nonNil(in.ImageCaptions)
	input, err := json.Marshal(translationJSON{
		Title: &in.Title, TabTitle: &in.TabTitle, Description: &in.Description, Text: &in.Text,
		MetaDescription: &in.MetaDescription, Tags: &tags, CoverCaption: &in.CoverCaption, ImageCaptions: &captions,
		VideoCaption: &in.VideoCaption,
	})
	if err != nil {
		return models.TranslationText{}, fmt.Errorf("encode translation input: %w", err)
	}

	requestCtx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()

	response, err := t.client.New(requestCtx, responses.ResponseNewParams{
		Model:        t.model,
		Instructions: openai.String(fmt.Sprintf(instructionsTemplate, languageNames[from], languageNames[to], languageNames[to])),
		Input:        responses.ResponseNewParamsInputUnion{OfString: openai.String(string(input))},
		Text: responses.ResponseTextConfigParam{
			Format: responses.ResponseFormatTextConfigUnionParam{
				OfJSONSchema: &responses.ResponseFormatTextJSONSchemaConfigParam{
					Name:        "news_translation",
					Description: openai.String("The translated texts, tags and photo captions of a news article"),
					Schema:      resultSchema,
					Strict:      openai.Bool(true),
				},
			},
		},
	})
	if err != nil {
		return models.TranslationText{}, classifyError(err)
	}
	if response.Status != responses.ResponseStatusCompleted {
		return models.TranslationText{}, fmt.Errorf("openai response finished with status %q", response.Status)
	}

	result, err := decodeResult(response.OutputText(), in)
	if err != nil {
		return models.TranslationText{}, fmt.Errorf("decode openai translation: %w", err)
	}

	return result, nil
}

// classifyError maps an SDK error onto a rejected or a retryable error; provider
// answers are reduced to their status code, so no payload reaches the logs.
func classifyError(err error) error {
	var apiErr *openai.Error
	if !errors.As(err, &apiErr) {
		return fmt.Errorf("openai request: %w", err)
	}

	switch apiErr.StatusCode {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden,
		http.StatusNotFound, http.StatusUnprocessableEntity:
		return fmt.Errorf("openai answered %d: %w", apiErr.StatusCode, errs.ErrTranslationRejected)
	}

	return fmt.Errorf("openai answered %d", apiErr.StatusCode)
}

// decodeResult parses the model output and checks every field is present, every list kept
// its length and a non-empty source field or list entry did not come back empty.
func decodeResult(output string, source models.TranslationText) (models.TranslationText, error) {
	var result translationJSON
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		return models.TranslationText{}, errors.New("output is not a JSON object")
	}
	if result.Title == nil || result.TabTitle == nil || result.Description == nil || result.Text == nil ||
		result.MetaDescription == nil || result.Tags == nil || result.CoverCaption == nil || result.ImageCaptions == nil ||
		result.VideoCaption == nil {
		return models.TranslationText{}, errors.New("output misses a field")
	}
	if len(*result.Tags) != len(source.Tags) || len(*result.ImageCaptions) != len(source.ImageCaptions) {
		return models.TranslationText{}, errors.New("output changed a list length")
	}

	text := models.TranslationText{
		Title:           strings.TrimSpace(*result.Title),
		TabTitle:        strings.TrimSpace(*result.TabTitle),
		Description:     strings.TrimSpace(*result.Description),
		Text:            strings.TrimSpace(*result.Text),
		MetaDescription: strings.TrimSpace(*result.MetaDescription),
		Tags:            trimAll(*result.Tags),
		CoverCaption:    strings.TrimSpace(*result.CoverCaption),
		ImageCaptions:   trimAll(*result.ImageCaptions),
		VideoCaption:    strings.TrimSpace(*result.VideoCaption),
	}
	// The editor may leave these empty; an invented translation must not fill them in.
	if strings.TrimSpace(source.TabTitle) == "" {
		text.TabTitle = ""
	}
	if strings.TrimSpace(source.VideoCaption) == "" {
		text.VideoCaption = ""
	}
	emptiedAny := emptied(source.Title, text.Title) || emptied(source.TabTitle, text.TabTitle) ||
		emptied(source.Description, text.Description) ||
		emptied(source.Text, text.Text) || emptied(source.MetaDescription, text.MetaDescription) ||
		emptied(source.CoverCaption, text.CoverCaption) || emptied(source.VideoCaption, text.VideoCaption)
	for i := range source.Tags {
		emptiedAny = emptiedAny || emptied(source.Tags[i], text.Tags[i])
	}
	for i := range source.ImageCaptions {
		emptiedAny = emptiedAny || emptied(source.ImageCaptions[i], text.ImageCaptions[i])
	}
	if emptiedAny {
		return models.TranslationText{}, errors.New("output emptied a non-empty field")
	}

	return text, nil
}

// emptied reports a translated field that came back empty for a non-empty source.
func emptied(source string, translated string) bool {
	return strings.TrimSpace(source) != "" && translated == ""
}

// trimAll trims every entry; the result is never nil.
func trimAll(values []string) []string {
	trimmed := make([]string, 0, len(values))
	for _, value := range values {
		trimmed = append(trimmed, strings.TrimSpace(value))
	}

	return trimmed
}

// nonNil turns a nil list into an empty one, so it is sent as [] rather than null.
func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}
