package translator_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/pkg/translator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
