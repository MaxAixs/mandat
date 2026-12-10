package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/maxaixs/mandat/backend/internal/errs"
)

func TestSlugify_UkrainianTitle(t *testing.T) {
	assert.Equal(t,
		"uriad-skhvalyv-novyi-biudzhet-na-rik",
		slugify("Уряд схвалив новий бюджет на 2026 рік"),
	)
	assert.Equal(t,
		"nbu-zminyv-oblikovu-stavku",
		slugify("НБУ змінив облікову ставку"),
	)
}

func TestSlugify_PunctuationCollapses(t *testing.T) {
	assert.Equal(t, "pryvit-svit-hello", slugify("Привіт,  світ — hello!"))
	assert.Equal(t, "a-b", slugify("a---b"))
	assert.Equal(t, "ab", slugify("--ab--"))
}

func TestSlugify_OnlyEmojiGivesEmpty(t *testing.T) {
	assert.Equal(t, "", slugify("🔥🔥🔥"))
}

func TestSlugify_DigitsSeparateWords(t *testing.T) {
	assert.Equal(t, "biudzhet-ukhvaleno", slugify("Бюджет 2026 ухвалено"))
	assert.Equal(t, "covid-news", slugify("COVID19 news"))
	assert.Equal(t, "g-merezha", slugify("5G мережа"))
	assert.Equal(t, "", slugify("2026"))
}

func TestDefaultSlug_CutsLongTitleAtWordBoundary(t *testing.T) {
	title := strings.Repeat("бюджет ", 30)

	slug := defaultSlug(title)

	assert.LessOrEqual(t, len(slug), MaxSlugLen)
	assert.NoError(t, validateSlug(slug))
	assert.True(t, strings.HasPrefix(slug, "biudzhet-biudzhet"))
	assert.False(t, strings.HasSuffix(slug, "-"))
	for _, word := range strings.Split(slug, "-") {
		assert.Equal(t, "biudzhet", word, "words must not be cut in the middle")
	}
}

func TestDefaultSlug_SingleLongWordIsCut(t *testing.T) {
	slug := defaultSlug(strings.Repeat("a", MaxSlugLen+20))

	assert.Equal(t, strings.Repeat("a", MaxSlugLen), slug)
}

func TestValidateSlug(t *testing.T) {
	valid := []string{"a", "biudzhet", "novyi-biudzhet-ukrainy", strings.Repeat("a", MaxSlugLen)}
	for _, slug := range valid {
		assert.NoError(t, validateSlug(slug), slug)
	}

	invalid := []string{
		"", "biudzhet-2026", "Biudzhet", "biudzhet?a=b", "a--b", "-a", "a-", "бюджет", "a_b", "a b", "a/b",
		strings.Repeat("a", MaxSlugLen+1),
	}
	for _, slug := range invalid {
		err := validateSlug(slug)
		require.Error(t, err, slug)
		var validationErr *errs.ValidationError
		require.ErrorAs(t, err, &validationErr, slug)
		assert.Equal(t, "slug", validationErr.Field)
	}
}

func TestSlugify_ApostrophesAreDropped(t *testing.T) {
	assert.Equal(t, "interviu-z-merom", slugify("Інтерв'ю з мером"))
	assert.Equal(t, "piat-pytan", slugify("Пʼять питань"))
	assert.Equal(t, "simia", slugify("Сім’я"))
}
