package service

import (
	"context"
	"strings"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTabTitleValidationLimits(t *testing.T) {
	assert.Equal(t, 120, MaxTabTitleLen)
}

func TestValidateNews_TabTitleTrimsAndEnforcesLimit(t *testing.T) {
	tests := []struct {
		name      string
		tabTitle  string
		wantTitle string
		wantField string
	}{
		{"empty", "", "", ""},
		{"blank", "   ", "", ""},
		{"trimmed", "  Свій заголовок вкладки  ", "Свій заголовок вкладки", ""},
		{"exactly 120 runes", strings.Repeat("ж", 120), strings.Repeat("ж", 120), ""},
		{"121 runes rejected", strings.Repeat("ж", 121), "", "tab_title"},
		{"121 single-byte runes rejected", strings.Repeat("a", 121), "", "tab_title"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validSeoInput()
			input.TabTitle = tt.tabTitle

			err := validateNews(&input)

			if tt.wantField != "" {
				requireValidationField(t, err, tt.wantField)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantTitle, input.TabTitle)
		})
	}
}

func TestNewsService_CreateAndUpdatePersistTabTitle(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	svc := newsTranslationService(repo, nil, nil)

	input := validInput()
	input.TabTitle = "  Вкладка новини  "
	created, err := svc.Create(ctx, input)

	require.NoError(t, err)
	assert.Equal(t, "Вкладка новини", created.TabTitle)
	stored := repo.Items[created.ID]
	require.NotNil(t, stored)
	assert.Equal(t, "Вкладка новини", stored.TabTitle)

	update := validInput()
	update.TabTitle = "  Оновлена вкладка  "
	updated, err := svc.Update(ctx, created.Slug, update)

	require.NoError(t, err)
	assert.Equal(t, "Оновлена вкладка", updated.TabTitle)
	assert.Equal(t, "Оновлена вкладка", repo.Items[created.ID].TabTitle)
}

func TestSaveTranslation_NormalizesAndValidatesTabTitle(t *testing.T) {
	t.Run("trims and stores", func(t *testing.T) {
		ctx := context.Background()
		repo := testsupport.NewStubRepo()
		seedTranslatedArticle(repo, "article", string(models.LangUA))
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(repo, store, nil)

		got, err := svc.SaveTranslation(ctx, "article", "ru", models.TranslationText{
			Title:    "Заголовок",
			TabTitle: "  Вкладка перекладу  ",
		})

		require.NoError(t, err)
		require.Len(t, store.saves, 1)
		assert.Equal(t, "Вкладка перекладу", store.saves[0].text.TabTitle)
		require.Contains(t, got.Translations, models.LangRU)
		assert.Equal(t, "Вкладка перекладу", got.Translations[models.LangRU].TabTitle)
	})

	t.Run("rejects more than 120 runes", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedTranslatedArticle(repo, "article", string(models.LangUA))
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(repo, store, nil)

		_, err := svc.SaveTranslation(context.Background(), "article", "ru", models.TranslationText{
			Title:    "Заголовок",
			TabTitle: strings.Repeat("ж", 121),
		})

		requireValidationField(t, err, "tab_title")
		assert.Empty(t, store.saves, "an invalid translation must not reach the store")
	})
}
