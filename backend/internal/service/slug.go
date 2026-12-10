package service

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/maxaixs/mandat/backend/internal/errs"
)

// MaxSlugLen caps the article link.
const MaxSlugLen = 100

// slugPattern is the article link format: latin words joined by single dashes, no digits.
var slugPattern = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

// ukToLatin maps Cyrillic letters to their latin transliteration.
var ukToLatin = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "h", 'ґ': "g", 'д': "d",
	'е': "e", 'є': "ie", 'ж': "zh", 'з': "z", 'и': "y", 'і': "i",
	'ї': "i", 'й': "i", 'к': "k", 'л': "l", 'м': "m", 'н': "n",
	'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u",
	'ф': "f", 'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch",
	'ь': "", 'ю': "iu", 'я': "ia",
	'ы': "y", 'э': "e", 'ё': "e", 'ъ': "",
	// Apostrophes join a word in Ukrainian, so they vanish instead of splitting it.
	'\'': "", 'ʼ': "", '’': "",
}

// slugify converts a title into a URL-safe slug.
// Letters are transliterated; digits and everything else become a dash.
func slugify(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		if mapped, ok := ukToLatin[r]; ok {
			b.WriteString(mapped)
			continue
		}
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
			continue
		}
		b.WriteRune('-')
	}

	return collapseDashes(b.String())
}

// defaultSlug derives the slug of an article whose editor left the link empty: the
// transliterated title, cut to MaxSlugLen at the last whole word.
func defaultSlug(title string) string {
	slug := slugify(title)
	if len(slug) <= MaxSlugLen {
		return slug
	}

	cut := slug[:MaxSlugLen]
	if slug[MaxSlugLen] == '-' {
		return cut
	}
	if dash := strings.LastIndexByte(cut, '-'); dash > 0 {
		return cut[:dash]
	}

	return cut
}

// validateSlug accepts lowercase latin words joined by single dashes, at most MaxSlugLen long.
func validateSlug(slug string) error {
	if slug == "" || len(slug) > MaxSlugLen {
		return errs.NewValidationError("slug", fmt.Sprintf("the link must be 1 to %d characters long", MaxSlugLen))
	}
	if !slugPattern.MatchString(slug) {
		return errs.NewValidationError("slug", "the link may hold only latin letters a-z and single dashes between words")
	}

	return nil
}

// collapseDashes squeezes dash runs into one and trims the ends.
func collapseDashes(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range s {
		if r == '-' {
			if dash {
				continue
			}
			dash = true
		} else {
			dash = false
		}
		b.WriteRune(r)
	}
	return strings.Trim(b.String(), "-")
}
