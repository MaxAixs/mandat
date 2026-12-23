package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Article text: sanitizing and visible-text validation ---

const richTextDirty = `<h2>Розділ</h2>` +
	`<p onclick="x()" class="c"><strong>Жирний</strong> <em>курсив</em> ` +
	`<a href="https://example.com" style="color:red">лінк</a> <q>«цитата»</q></p>` +
	`<script>alert(1)</script><p><a href="javascript:alert(1)">небезпечний</a></p><h3>Підрозділ</h3>`

const richTextClean = `<h2>Розділ</h2>` +
	`<p><strong>Жирний</strong> <em>курсив</em> ` +
	`<a href="https://example.com" target="_blank" rel="noopener noreferrer">лінк</a> <q>«цитата»</q></p>` +
	`<p>небезпечний</p><h3>Підрозділ</h3>`

func TestCreate_SanitizesRichTextAndMarksItHTML(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"rich markup", richTextDirty, richTextClean},
		{"plain input becomes paragraphs", "Перший\n\nДругий\nТретій", "<p>Перший</p><p>Другий<br>Третій</p>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()
			input := validInput()
			input.Text = tt.text

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, tt.want, created.Text)
			assert.Equal(t, tt.want, repo.Items[created.ID].Text)
			assert.Equal(t, models.TextFormatHTML, repo.Items[created.ID].TextFormat)
		})
	}
}

func TestUpdate_SanitizesRichTextAndMarksItHTML(t *testing.T) {
	svc, repo := newTestService()
	seeded := seedSlugArticle(repo, "article", "Стаття")
	input := validInput()
	input.Text = richTextDirty

	_, err := svc.Update(context.Background(), seeded.Slug, input)

	require.NoError(t, err)
	assert.Equal(t, richTextClean, repo.Items[seeded.ID].Text)
	assert.Equal(t, models.TextFormatHTML, repo.Items[seeded.ID].TextFormat)
}

func TestCreate_EmptyMarkupIsNotText(t *testing.T) {
	future := time.Now().Add(time.Hour)
	empty := map[string]string{
		"empty paragraph":   "<p></p>",
		"paragraph with br": "<p><br></p>",
		"nbsp entity":       "&nbsp;",
		"nbsp paragraph":    "<p>&nbsp;</p>",
		"only script":       "<script>alert(1)</script>",
		"only telegram":     telegramMarked,
	}

	for name, text := range empty {
		t.Run(name, func(t *testing.T) {
			t.Run("published is rejected", func(t *testing.T) {
				svc, repo := newTestService()
				input := validInput()
				input.Status = models.StatusPublished
				input.Text = text

				_, err := svc.Create(context.Background(), input)

				requireValidationField(t, err, "text")
				assert.Empty(t, repo.Items)
			})
			t.Run("scheduled is rejected", func(t *testing.T) {
				svc, repo := newTestService()
				input := validInput()
				input.PublishAt = &future
				input.Text = text

				_, err := svc.Create(context.Background(), input)

				requireValidationField(t, err, "text")
				assert.Empty(t, repo.Items)
			})
			t.Run("draft is saved", func(t *testing.T) {
				svc, _ := newTestService()
				input := validInput()
				input.Text = text

				created, err := svc.Create(context.Background(), input)

				require.NoError(t, err)
				assert.NotContains(t, created.Text, "<script")
			})
		})
	}
}

func TestCreate_PublishesTextWithATelegramPost(t *testing.T) {
	svc, repo := newTestService()
	input := validInput()
	input.Status = models.StatusPublished
	input.Text = "<p>Перший</p>" + telegramMarked + "<p>Другий</p>"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, input.Text, repo.Items[created.ID].Text)
}

// --- Video caption lifecycle ---

const (
	captionEmbedURL = "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"
	captionFileURL  = coverTestPublicBaseURL + "/videos/article-abcdef12.mp4"
)

func TestCreate_VideoCaption(t *testing.T) {
	tests := []struct {
		name    string
		caption string
		want    string
	}{
		{"trimmed", "  Підпис до відео  ", "Підпис до відео"},
		{"markup is removed", "<b>Підпис</b>", "Підпис"},
		{"exactly 300 Cyrillic runes", strings.Repeat("ж", MaxCaptionLen), strings.Repeat("ж", MaxCaptionLen)},
		{"optional", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, &fakeMediaStorage{})
			input := validInput()
			input.VideoURL = "https://youtu.be/dQw4w9WgXcQ"
			input.VideoCaption = tt.caption

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, tt.want, repo.Items[created.ID].VideoCaption)
		})
	}
}

func TestCreate_RejectsLongVideoCaption(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeMediaStorage{inspectSize: 100, inspectHead: videoTestMP4Head()}
	svc := newVideoTestService(repo, storage)
	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")
	input.VideoCaption = strings.Repeat("ж", MaxCaptionLen+1)

	_, err := svc.Create(context.Background(), input)

	requireValidationField(t, err, "video_caption")
	assert.Empty(t, repo.Items)
	assert.Empty(t, storage.copySrc, "an invalid article must not copy the upload")
}

func TestCreate_KeepsVideoCaptionForUploadedVideo(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeMediaStorage{inspectSize: 100, inspectHead: videoTestMP4Head(), copyURL: captionFileURL}
	svc := newVideoTestService(repo, storage)
	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")
	input.VideoCaption = "Підпис файлу"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, "Підпис файлу", created.VideoCaption)
	assert.Equal(t, "Підпис файлу", repo.Items[created.ID].VideoCaption)
}

func TestCreate_ClearsVideoCaptionWithoutVideo(t *testing.T) {
	svc, repo := newTestService()
	input := validInput()
	input.VideoCaption = "Підпис без відео"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Empty(t, created.VideoCaption)
	assert.Empty(t, repo.Items[created.ID].VideoCaption)
}

func TestUpdate_VideoCaptionFollowsTheVideo(t *testing.T) {
	tests := []struct {
		name     string
		video    models.Video
		videoURL string
		want     string
	}{
		{"kept embed", models.Video{Kind: models.VideoKindEmbed, URL: captionEmbedURL}, captionEmbedURL, "Новий підпис"},
		{"kept file", models.Video{Kind: models.VideoKindFile, URL: captionFileURL}, captionFileURL, "Новий підпис"},
		{"removed embed", models.Video{Kind: models.VideoKindEmbed, URL: captionEmbedURL}, "", ""},
		{"removed file", models.Video{Kind: models.VideoKindFile, URL: captionFileURL}, "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			video := tt.video
			seeded := seedVideoArticle(repo, "article", &video)
			seeded.VideoCaption = "Старий підпис"
			svc := newVideoTestService(repo, &fakeMediaStorage{})
			input := validInput()
			input.VideoURL = tt.videoURL
			input.VideoCaption = "Новий підпис"

			updated, err := svc.Update(context.Background(), "article", input)

			require.NoError(t, err)
			assert.Equal(t, tt.want, updated.VideoCaption)
			assert.Equal(t, tt.want, repo.Items[seeded.ID].VideoCaption)
		})
	}
}

// --- Hand-edited translations ---

func TestValidateTranslation_SanitizesTextAndHandlesVideoCaption(t *testing.T) {
	tests := []struct {
		name      string
		hasVideo  bool
		caption   string
		want      string
		wantField string
	}{
		{"trimmed with video", true, "  Подпись  ", "Подпись", ""},
		{"markup is removed", true, "<em>Подпись</em>", "Подпись", ""},
		{"exactly 300 runes", true, strings.Repeat("ж", MaxCaptionLen), strings.Repeat("ж", MaxCaptionLen), ""},
		{"too long", true, strings.Repeat("ж", MaxCaptionLen+1), "", "video_caption"},
		{"forced empty without video", false, "Подпись", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := models.TranslationText{Title: "Заголовок", Text: richTextDirty, VideoCaption: tt.caption}

			err := validateTranslation(&text, 0, tt.hasVideo)

			if tt.wantField != "" {
				requireValidationField(t, err, tt.wantField)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, richTextClean, text.Text)
			assert.Equal(t, tt.want, text.VideoCaption)
		})
	}
}

func TestSaveTranslation_StoresSanitizedTextAndVideoCaption(t *testing.T) {
	tests := []struct {
		name  string
		video *models.Video
		want  string
	}{
		{"embed video", &models.Video{Kind: models.VideoKindEmbed, URL: captionEmbedURL}, "Подпись"},
		{"uploaded video", &models.Video{Kind: models.VideoKindFile, URL: captionFileURL}, "Подпись"},
		{"no video", nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			article := seedTranslatedArticle(repo, "article", string(models.LangUA))
			article.Video = tt.video
			store := newFakeNewsTranslationStore()
			svc := newsTranslationService(repo, store, nil)

			got, err := svc.SaveTranslation(context.Background(), "article", "ru", models.TranslationText{
				Title:        "Заголовок",
				Text:         richTextDirty,
				VideoCaption: "  Подпись  ",
			})

			require.NoError(t, err)
			require.Len(t, store.saves, 1)
			assert.Equal(t, richTextClean, store.saves[0].text.Text)
			assert.Equal(t, tt.want, store.saves[0].text.VideoCaption)
			require.Contains(t, got.Translations, models.LangRU)
			assert.Equal(t, tt.want, got.Translations[models.LangRU].VideoCaption)
		})
	}
}

const telegramMarked = `<figure data-telegram="mandat_ua/1969"></figure>`

// markedText has both kinds of markers; a translation keeps neither.
const markedText = `<figure data-photo="1"></figure><p>Перший</p>` +
	`<figure data-photo="2"></figure>` + telegramMarked + `<p>Другий</p>`

const unmarkedText = `<p>Перший</p><p>Другий</p>`

func TestValidateTranslation_StripsPhotoMarkers(t *testing.T) {
	text := models.TranslationText{Title: "Заголовок", Text: markedText}

	require.NoError(t, validateTranslation(&text, 0, false))

	assert.Equal(t, unmarkedText, text.Text)
}

func TestSaveTranslation_StoresNoPhotoMarkers(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seedTranslatedArticle(repo, "article", string(models.LangUA))
	store := newFakeNewsTranslationStore()
	svc := newsTranslationService(repo, store, nil)

	_, err := svc.SaveTranslation(context.Background(), "article", "ru", models.TranslationText{
		Title: "Заголовок", Text: markedText,
	})

	require.NoError(t, err)
	require.Len(t, store.saves, 1)
	assert.Equal(t, unmarkedText, store.saves[0].text.Text)
}
