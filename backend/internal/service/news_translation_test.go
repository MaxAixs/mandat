package service

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Fakes: a translation store and a notifier ---

type savedTranslation struct {
	newsID uuid.UUID
	lang   models.Lang
	text   models.TranslationText
}

type retranslateCall struct {
	newsID uuid.UUID
	lang   models.Lang
}

// fakeNewsTranslationStore keeps translation rows in memory so a saved or
// re-queued row is visible through the next read, like a real store would be.
type fakeNewsTranslationStore struct {
	rows map[uuid.UUID]map[models.Lang]*models.Translation

	listCalls      int
	lastListIDs    []uuid.UUID
	saves          []savedTranslation
	retranslates   []retranslateCall
	listErr        error
	saveErr        error
	retranslateErr error
}

var _ NewsTranslationStore = (*fakeNewsTranslationStore)(nil)

func newFakeNewsTranslationStore() *fakeNewsTranslationStore {
	return &fakeNewsTranslationStore{rows: map[uuid.UUID]map[models.Lang]*models.Translation{}}
}

func (f *fakeNewsTranslationStore) ListTranslations(
	_ context.Context,
	newsIDs []uuid.UUID,
) (map[uuid.UUID]map[models.Lang]*models.Translation, error) {
	f.listCalls++
	f.lastListIDs = append([]uuid.UUID(nil), newsIDs...)
	if f.listErr != nil {
		return nil, f.listErr
	}

	result := map[uuid.UUID]map[models.Lang]*models.Translation{}
	for _, id := range newsIDs {
		for lang, translation := range f.rows[id] {
			if result[id] == nil {
				result[id] = map[models.Lang]*models.Translation{}
			}
			copied := *translation
			result[id][lang] = &copied
		}
	}

	return result, nil
}

func (f *fakeNewsTranslationStore) SaveTranslation(
	_ context.Context,
	newsID uuid.UUID,
	lang models.Lang,
	text models.TranslationText,
) error {
	f.saves = append(f.saves, savedTranslation{newsID: newsID, lang: lang, text: text})
	if f.saveErr != nil {
		return f.saveErr
	}
	if f.rows[newsID] == nil {
		f.rows[newsID] = map[models.Lang]*models.Translation{}
	}
	f.rows[newsID][lang] = &models.Translation{
		Lang:            lang,
		TranslationText: text,
		Status:          models.TranslationDone,
		Manual:          true,
		UpdatedAt:       fixedTranslationNow,
	}

	return nil
}

func (f *fakeNewsTranslationStore) Retranslate(_ context.Context, newsID uuid.UUID, lang models.Lang) error {
	f.retranslates = append(f.retranslates, retranslateCall{newsID: newsID, lang: lang})
	if f.retranslateErr != nil {
		return f.retranslateErr
	}
	if f.rows[newsID] == nil {
		f.rows[newsID] = map[models.Lang]*models.Translation{}
	}
	f.rows[newsID][lang] = &models.Translation{
		Lang:      lang,
		Status:    models.TranslationPending,
		Manual:    false,
		UpdatedAt: fixedTranslationNow,
	}

	return nil
}

type countingNotifier struct{ calls int }

func (n *countingNotifier) Notify() { n.calls++ }

func newsTranslationService(
	repo *testsupport.StubRepo,
	store NewsTranslationStore,
	notifier TranslationNotifier,
) *NewsService {
	return NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, store, notifier)
}

// seedTranslatedArticle stores an article directly with the given original language.
func seedTranslatedArticle(repo *testsupport.StubRepo, slug string, language string) *models.News {
	now := time.Now().UTC()
	id := uuid.New()
	news := &models.News{
		ID:        id,
		Slug:      slug,
		Category:  models.CategoryAnalytics,
		Title:     slug,
		Text:      "Повний текст",
		Language:  language,
		Status:    models.StatusPublished,
		CreatedAt: now,
		UpdatedAt: now,
	}
	repo.Items[id] = news

	return news
}

// --- Create/Update: language defaults and the save notification ---

func TestNewsService_Create_DefaultsLanguageAndNotifiesOnce(t *testing.T) {
	repo := testsupport.NewStubRepo()
	notifier := &countingNotifier{}
	svc := newsTranslationService(repo, nil, notifier)

	created, err := svc.Create(context.Background(), validInput())

	require.NoError(t, err)
	assert.Equal(t, string(models.LangUA), created.Language)
	require.Contains(t, repo.Items, created.ID)
	assert.Equal(t, string(models.LangUA), repo.Items[created.ID].Language)
	assert.Equal(t, 1, notifier.calls, "a successful create must wake the translator once")
}

func TestNewsService_Create_RejectsInvalidLanguage(t *testing.T) {
	tests := []struct {
		name     string
		language string
	}{
		{"unsupported code", "de"},
		{"uppercase code", "UK"},
		{"garbage", "not-a-language"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			notifier := &countingNotifier{}
			svc := newsTranslationService(repo, nil, notifier)
			input := validInput()
			input.Language = tt.language

			_, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Zero(t, repo.CreateCalls, "an invalid language must never reach the repository")
			assert.Zero(t, notifier.calls)
		})
	}
}

func TestNewsService_Create_AcceptsAllSiteLanguagesWithoutNotifier(t *testing.T) {
	for _, lang := range models.Langs {
		t.Run(string(lang), func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil)
			input := validInput()
			input.Language = string(lang)

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, string(lang), created.Language)
		})
	}
}

func TestNewsService_Update_NotifiesAfterSuccessfulSave(t *testing.T) {
	repo := testsupport.NewStubRepo()
	notifier := &countingNotifier{}
	svc := newsTranslationService(repo, nil, notifier)
	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)
	notifier.calls = 0

	input := validInput()
	input.Language = string(models.LangUA)
	_, err = svc.Update(context.Background(), created.Slug, input)

	require.NoError(t, err)
	assert.Equal(t, 1, notifier.calls, "a successful save must wake the translator once")
}

func TestNewsService_Update_InvalidLanguageDoesNotNotify(t *testing.T) {
	repo := testsupport.NewStubRepo()
	notifier := &countingNotifier{}
	svc := newsTranslationService(repo, nil, notifier)
	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)
	notifier.calls = 0

	input := validInput()
	input.Language = "de"
	_, err = svc.Update(context.Background(), created.Slug, input)

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput))
	assert.Zero(t, notifier.calls)
}

// --- Public reads: the requested language reaches the repository ---

// langRecordingRepo counts localized and plain reads separately so a test can
// tell whether GetPublishedBySlug used the localized query.
type langRecordingRepo struct {
	*testsupport.StubRepo
	localizedCalls int
	bySlugCalls    int
	publishedCalls int
	homeCalls      int
	heroCalls      int
	searchCalls    int
}

func (r *langRecordingRepo) GetBySlug(ctx context.Context, slug string) (*models.News, error) {
	r.bySlugCalls++

	return r.StubRepo.GetBySlug(ctx, slug)
}

func (r *langRecordingRepo) GetLocalizedBySlug(
	ctx context.Context,
	slug string,
	lang models.Lang,
) (*models.News, error) {
	r.localizedCalls++

	return r.StubRepo.GetLocalizedBySlug(ctx, slug, lang)
}

func (r *langRecordingRepo) ListPublished(ctx context.Context, filter models.ListFilter) ([]*models.News, error) {
	r.publishedCalls++

	return r.StubRepo.ListPublished(ctx, filter)
}

func (r *langRecordingRepo) ListHomeFeed(ctx context.Context, filter models.ListFilter) ([]*models.News, error) {
	r.homeCalls++

	return r.StubRepo.ListHomeFeed(ctx, filter)
}

func (r *langRecordingRepo) GetHero(ctx context.Context, lang models.Lang) (*models.News, error) {
	r.heroCalls++

	return r.StubRepo.GetHero(ctx, lang)
}

func (r *langRecordingRepo) SearchPublished(
	ctx context.Context,
	query string,
	lang models.Lang,
	limit int,
) ([]*models.News, error) {
	r.searchCalls++

	return r.StubRepo.SearchPublished(ctx, query, lang, limit)
}

func TestNewsService_PublicReads_ForwardLanguageToRepository(t *testing.T) {
	tests := []struct {
		name    string
		lang    string
		want    models.Lang
		invalid bool
	}{
		{"empty defaults to uk", "", models.LangUA, false},
		{"russian", "ru", models.LangRU, false},
		{"english", "en", models.LangEN, false},
		{"unsupported", "de", "", true},
		{"uppercase", "UK", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			repo := &langRecordingRepo{StubRepo: testsupport.NewStubRepo()}
			svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil)
			published := seedTranslatedArticle(repo.StubRepo, "public-article", string(models.LangUA))

			calls := map[string]func() error{
				"list": func() error {
					_, err := svc.ListPublished(ctx, 1, 10, "", tt.lang)

					return err
				},
				"home": func() error {
					_, err := svc.ListHomeFeed(ctx, 1, 10, tt.lang)

					return err
				},
				"hero": func() error {
					_, err := svc.GetHero(ctx, tt.lang)

					return err
				},
				"search": func() error {
					_, err := svc.SearchPublished(ctx, "публікація", tt.lang, 7)

					return err
				},
				"detail": func() error {
					_, err := svc.GetPublishedBySlug(ctx, published.Slug, tt.lang)

					return err
				},
			}
			for name, call := range calls {
				t.Run(name, func(t *testing.T) {
					err := call()
					if tt.invalid {
						require.Error(t, err)
						assert.True(t, errors.Is(err, errs.ErrInvalidInput),
							"an unknown language must be invalid input, got %v", err)

						return
					}
					require.NoError(t, err)
				})
			}

			if tt.invalid {
				assert.Zero(t, repo.publishedCalls)
				assert.Zero(t, repo.homeCalls)
				assert.Zero(t, repo.heroCalls)
				assert.Zero(t, repo.searchCalls)
				assert.Zero(t, repo.localizedCalls)
			} else {
				assert.Equal(t, tt.want, repo.LastPublishedFilter.Lang)
				assert.Equal(t, tt.want, repo.LastHomeFeedFilter.Lang)
				assert.Equal(t, tt.want, repo.LastHeroLang)
				assert.Equal(t, tt.want, repo.LastSearchLang)
				assert.Equal(t, tt.want, repo.LastLocalizedLang)
			}
		})
	}
}

func TestNewsService_GetPublishedBySlug_UsesLocalizedReadAndHidesDrafts(t *testing.T) {
	ctx := context.Background()
	repo := &langRecordingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil)
	seedTranslatedArticle(repo.StubRepo, "article", string(models.LangUA))

	got, err := svc.GetPublishedBySlug(ctx, "article", "ru")

	require.NoError(t, err)
	require.NotNil(t, got)
	assert.NotZero(t, repo.localizedCalls, "the localized repository read must be used")

	draft := seedTranslatedArticle(repo.StubRepo, "draft", string(models.LangUA))
	draft.Status = models.StatusDraft
	_, err = svc.GetPublishedBySlug(ctx, "draft", "ru")
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "a draft must stay hidden, got %v", err)
}

// --- Translations on admin reads ---

func TestNewsService_AdminReads_AttachTranslationsFromOneQuery(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	first := seedTranslatedArticle(repo, "first", string(models.LangUA))
	second := seedTranslatedArticle(repo, "second", string(models.LangUA))
	store := newFakeNewsTranslationStore()
	store.rows[first.ID] = map[models.Lang]*models.Translation{
		models.LangRU: {
			Lang:            models.LangRU,
			TranslationText: models.TranslationText{Title: "Перший переклад"},
			Status:          models.TranslationDone,
			Manual:          true,
		},
	}
	svc := newsTranslationService(repo, store, nil)

	got, err := svc.GetBySlug(ctx, "first")
	require.NoError(t, err)
	require.Contains(t, got.Translations, models.LangRU)
	assert.Equal(t, "Перший переклад", got.Translations[models.LangRU].Title)

	result, err := svc.List(ctx, 1, 20, "", "")
	require.NoError(t, err)
	require.Len(t, result.Items, 2)
	assert.Equal(t, 2, store.listCalls, "detail and list each load translations once")
	require.Len(t, store.lastListIDs, 2, "one query must cover the whole page")
	assert.Contains(t, store.lastListIDs, first.ID)
	assert.Contains(t, store.lastListIDs, second.ID)
	for _, item := range result.Items {
		if item.ID == first.ID {
			require.Contains(t, item.Translations, models.LangRU)
		} else {
			assert.Empty(t, item.Translations)
		}
	}
}

func TestNewsService_AdminReads_WithoutTranslationStoreKeepTranslationsNil(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	seedTranslatedArticle(repo, "article", string(models.LangUA))
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil)

	got, err := svc.GetBySlug(ctx, "article")
	require.NoError(t, err)
	assert.Nil(t, got.Translations)

	result, err := svc.List(ctx, 1, 20, "", "")
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	assert.Nil(t, result.Items[0].Translations)
}

// --- Manual save and retranslation ---

func TestNewsService_SaveTranslation_Validation(t *testing.T) {
	tests := []struct {
		name     string
		slug     string
		lang     string
		original string
		text     models.TranslationText
	}{
		{"empty title", "article", "ru", "ua", models.TranslationText{Description: "Опис", Text: "Текст"}},
		{"blank title", "article", "ru", "ua", models.TranslationText{Title: "   ", Text: "Текст"}},
		{"invalid language", "article", "de", "ua", models.TranslationText{Title: "Заголовок"}},
		{"uppercase language", "article", "UA", "ua", models.TranslationText{Title: "Заголовок"}},
		{"original language", "article", "ua", "ua", models.TranslationText{Title: "Заголовок"}},
		{"original english", "article", "en", "en", models.TranslationText{Title: "Заголовок"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			seedTranslatedArticle(repo, "article", tt.original)
			store := newFakeNewsTranslationStore()
			svc := newsTranslationService(repo, store, nil)

			_, err := svc.SaveTranslation(context.Background(), tt.slug, tt.lang, tt.text)

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, store.saves, "an invalid translation must not reach the store")
		})
	}
}

func TestNewsService_SaveTranslation_UnknownSlug(t *testing.T) {
	repo := testsupport.NewStubRepo()
	store := newFakeNewsTranslationStore()
	svc := newsTranslationService(repo, store, nil)

	_, err := svc.SaveTranslation(context.Background(), "missing", "ru", models.TranslationText{Title: "Заголовок"})

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
	assert.Empty(t, store.saves)
}

func TestNewsService_SaveTranslation_StoresTrimmedTextAndReturnsArticle(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	article := seedTranslatedArticle(repo, "article", string(models.LangUA))
	store := newFakeNewsTranslationStore()
	svc := newsTranslationService(repo, store, nil)

	got, err := svc.SaveTranslation(ctx, "article", "ru", models.TranslationText{
		Title:       "  Новий заголовок  ",
		Description: "  Новий опис  ",
		Text:        "  Новий текст  ",
	})

	require.NoError(t, err)
	require.Len(t, store.saves, 1)
	assert.Equal(t, article.ID, store.saves[0].newsID)
	assert.Equal(t, models.LangRU, store.saves[0].lang)
	assert.Equal(t, models.TranslationText{
		Title:       "Новий заголовок",
		Description: "Новий опис",
		Text:        "Новий текст",
	}, store.saves[0].text)
	require.Contains(t, got.Translations, models.LangRU)
	translation := got.Translations[models.LangRU]
	assert.Equal(t, "Новий заголовок", translation.Title)
	assert.Equal(t, models.TranslationDone, translation.Status)
	assert.True(t, translation.Manual)
}

func TestNewsService_Retranslate_ValidatesAndQueues(t *testing.T) {
	t.Run("invalid language is rejected", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedTranslatedArticle(repo, "article", string(models.LangUA))
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(repo, store, nil)

		_, err := svc.Retranslate(context.Background(), "article", "de")

		require.Error(t, err)
		assert.True(t, errors.Is(err, errs.ErrInvalidInput))
		assert.Empty(t, store.retranslates)
	})

	t.Run("original language is rejected", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedTranslatedArticle(repo, "article", string(models.LangEN))
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(repo, store, nil)

		_, err := svc.Retranslate(context.Background(), "article", "en")

		require.Error(t, err)
		assert.True(t, errors.Is(err, errs.ErrInvalidInput))
		assert.Empty(t, store.retranslates)
	})

	t.Run("unknown slug is not found", func(t *testing.T) {
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(testsupport.NewStubRepo(), store, nil)

		_, err := svc.Retranslate(context.Background(), "missing", "ru")

		require.Error(t, err)
		assert.True(t, errors.Is(err, errs.ErrNewsNotFound))
		assert.Empty(t, store.retranslates)
	})

	t.Run("queues translation, notifies and returns the article", func(t *testing.T) {
		ctx := context.Background()
		repo := testsupport.NewStubRepo()
		article := seedTranslatedArticle(repo, "article", string(models.LangUA))
		store := newFakeNewsTranslationStore()
		store.rows[article.ID] = map[models.Lang]*models.Translation{
			models.LangRU: {Lang: models.LangRU, Status: models.TranslationDone, Manual: true},
		}
		notifier := &countingNotifier{}
		svc := newsTranslationService(repo, store, notifier)

		got, err := svc.Retranslate(ctx, "article", "ru")

		require.NoError(t, err)
		require.Len(t, store.retranslates, 1)
		assert.Equal(t, article.ID, store.retranslates[0].newsID)
		assert.Equal(t, models.LangRU, store.retranslates[0].lang)
		assert.Equal(t, 1, notifier.calls)
		require.Contains(t, got.Translations, models.LangRU)
		assert.Equal(t, models.TranslationPending, got.Translations[models.LangRU].Status)
		assert.False(t, got.Translations[models.LangRU].Manual)
	})
}
