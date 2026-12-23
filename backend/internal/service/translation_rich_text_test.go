package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTranslationService_ProcessBatch_SanitizesTranslatedTextAndCaption(t *testing.T) {
	tests := []struct {
		name        string
		text        string
		caption     string
		wantText    string
		wantCaption string
	}{
		{
			name:        "unsafe markup and caption markup are removed",
			text:        `<h2>Раздел</h2><p onclick="x()"><em>Текст</em></p><script>alert(1)</script>`,
			caption:     "  <b>Подпись</b>  ",
			wantText:    `<h2>Раздел</h2><p><em>Текст</em></p>`,
			wantCaption: "Подпись",
		},
		{
			name:     "dropped markup becomes paragraphs",
			text:     "Первый\n\nВторой\nТретий",
			wantText: "<p>Первый</p><p>Второй<br>Третий</p>",
		},
		{
			name:        "caption is capped at 300 runes",
			text:        "<p>Текст</p>",
			caption:     strings.Repeat("ж", MaxCaptionLen+1),
			wantText:    "<p>Текст</p>",
			wantCaption: strings.Repeat("ж", MaxCaptionLen),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := translationJob(models.LangRU, 0)
			job.Source.VideoCaption = "Підпис"
			queue := newTranslationQueueFake(job)
			translator := &translatorFake{result: models.TranslationText{
				Title: "Перевод", Text: tt.text, VideoCaption: tt.caption,
			}}
			svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

			_, err := svc.ProcessBatch(context.Background())

			require.NoError(t, err)
			require.Len(t, translator.calls, 1)
			assert.Equal(t, "Підпис", translator.calls[0].in.VideoCaption,
				"the source caption must reach the translator")
			require.Len(t, queue.completes, 1)
			assert.Equal(t, tt.wantText, queue.completes[0].text.Text)
			assert.Equal(t, tt.wantCaption, queue.completes[0].text.VideoCaption)
		})
	}
}

func TestTranslationService_ProcessBatch_RetriesATranslationWithoutVisibleText(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{"empty paragraph", "<p></p>"},
		{"script only", "<script>x</script>"},
		{"line break only", "<p><br></p>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := newTranslationQueueFake(translationJob(models.LangRU, 0))
			translator := &translatorFake{result: models.TranslationText{Title: "Перевод", Text: tt.text}}
			svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

			_, err := svc.ProcessBatch(context.Background())

			require.NoError(t, err)
			assert.Empty(t, queue.completes, "an empty body must not be stored as done")
			assert.Empty(t, queue.failures)
			require.Len(t, queue.retries, 1)
			assert.Equal(t, fixedTranslationNow.Add(time.Minute), queue.retries[0].nextTryAt)
		})
	}
}

func TestTranslationService_ProcessBatch_CompletesAnEmptyTextOfAnEmptySource(t *testing.T) {
	job := translationJob(models.LangRU, 0)
	job.Source.Text = ""
	queue := newTranslationQueueFake(job)
	translator := &translatorFake{result: models.TranslationText{Title: "Перевод"}}
	svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

	_, err := svc.ProcessBatch(context.Background())

	require.NoError(t, err)
	assert.Empty(t, queue.retries)
	require.Len(t, queue.completes, 1)
	assert.Empty(t, queue.completes[0].text.Text)
}

func TestTranslationService_ProcessBatch_StoresNoPhotoMarkers(t *testing.T) {
	queue := newTranslationQueueFake(translationJob(models.LangRU, 0))
	translator := &translatorFake{result: models.TranslationText{Title: "Перевод", Text: markedText}}
	svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

	_, err := svc.ProcessBatch(context.Background())

	require.NoError(t, err)
	require.Len(t, queue.completes, 1)
	assert.Equal(t, unmarkedText, queue.completes[0].text.Text)
}

func TestTranslationService_ProcessBatch_RetriesATranslationOfOnlyMarkers(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{"photo", `<figure data-photo="1"></figure>`},
		{"telegram post", telegramMarked},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := newTranslationQueueFake(translationJob(models.LangRU, 0))
			translator := &translatorFake{result: models.TranslationText{Title: "Перевод", Text: tt.text}}
			svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

			_, err := svc.ProcessBatch(context.Background())

			require.NoError(t, err)
			assert.Empty(t, queue.completes, "a body of markers only has no text")
			assert.Len(t, queue.retries, 1)
		})
	}
}
