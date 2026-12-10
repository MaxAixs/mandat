package service

import (
	"context"
	"errors"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetPublishedPage_ListsOriginalAndDoneTranslations(t *testing.T) {
	repo := testsupport.NewStubRepo()
	article := seedTranslatedArticle(repo, "page", string(models.LangRU))
	store := newFakeNewsTranslationStore()
	store.rows[article.ID] = map[models.Lang]*models.Translation{
		models.LangUA: {Lang: models.LangUA, Status: models.TranslationPending},
		models.LangEN: {Lang: models.LangEN, Status: models.TranslationDone},
	}
	svc := newsTranslationService(repo, store, nil)

	page, err := svc.GetPublishedPage(context.Background(), "page", "en")
	require.NoError(t, err)

	assert.Equal(t, "page", page.News.Slug)
	assert.Equal(t, []models.Lang{models.LangRU, models.LangEN}, page.Langs, "site order, pending ua left out")
}

func TestGetPublishedPage_WithoutTranslationStoreListsTheOriginal(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seedTranslatedArticle(repo, "page", string(models.LangUA))
	svc := newsTranslationService(repo, nil, nil)

	page, err := svc.GetPublishedPage(context.Background(), "page", "")
	require.NoError(t, err)

	assert.Equal(t, []models.Lang{models.LangUA}, page.Langs)
}

func TestGetPublishedPage_OldSlugReturnsTheCurrentOne(t *testing.T) {
	repo := testsupport.NewStubRepo()
	article := seedTranslatedArticle(repo, "new-slug", string(models.LangUA))
	repo.SlugHistory["old-slug"] = article.ID
	svc := newsTranslationService(repo, nil, nil)

	page, err := svc.GetPublishedPage(context.Background(), "old-slug", "")
	require.NoError(t, err)

	assert.Equal(t, "new-slug", page.News.Slug)
}

func TestGetPublishedPage_DraftIsNotFound(t *testing.T) {
	repo := testsupport.NewStubRepo()
	article := seedTranslatedArticle(repo, "draft", string(models.LangUA))
	article.Status = models.StatusDraft
	svc := newsTranslationService(repo, nil, nil)

	_, err := svc.GetPublishedPage(context.Background(), "draft", "")
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound))
}

func TestGetPublishedPage_TranslationReadErrorFails(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seedTranslatedArticle(repo, "page", string(models.LangUA))
	store := newFakeNewsTranslationStore()
	store.listErr = errors.New("db down")
	svc := newsTranslationService(repo, store, nil)

	_, err := svc.GetPublishedPage(context.Background(), "page", "")
	require.Error(t, err)
}
