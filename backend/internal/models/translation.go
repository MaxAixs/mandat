package models

import (
	"time"

	"github.com/google/uuid"
)

// Lang is a site language: the original language of an article or a translation target.
type Lang string

const (
	LangUA Lang = "ua"
	LangRU Lang = "ru"
	LangEN Lang = "en"
)

// Langs lists the site languages in switcher order.
var Langs = []Lang{LangUA, LangRU, LangEN}

// Valid reports whether l is a site language.
func (l Lang) Valid() bool {
	return l == LangUA || l == LangRU || l == LangEN
}

// TranslationStatus is the state of one article translation.
type TranslationStatus string

const (
	// TranslationPending waits for the background translator.
	TranslationPending TranslationStatus = "pending"
	// TranslationDone holds a translated or hand-edited text.
	TranslationDone TranslationStatus = "done"
	// TranslationFailed gave up after the retries; an admin can retranslate.
	TranslationFailed TranslationStatus = "failed"
)

// TranslationText is the translatable part of an article.
type TranslationText struct {
	Title string
	// TabTitle is the optional browser tab title; empty falls back to the title + site name.
	TabTitle        string
	Description     string
	Text            string
	MetaDescription string
	Tags            []string
	// CoverCaption is the cover caption; ImageCaptions follow the article's images in order.
	// Photo authors are names and are never translated.
	CoverCaption  string
	ImageCaptions []string
	// VideoCaption is the caption under the article video.
	VideoCaption string
}

// Translation is an article's text in one non-original language.
type Translation struct {
	Lang Lang
	TranslationText
	Status TranslationStatus
	// Manual marks a hand-edited text that automatic translation never overwrites.
	Manual bool
	// Error is the admin-facing reason of the last failure.
	Error     string
	UpdatedAt time.Time
}

// TranslationJob is a claimed pending translation with the original it is made from.
type TranslationJob struct {
	NewsID uuid.UUID
	From   Lang
	To     Lang
	Source TranslationText
	// SourceHash identifies Source; a result is stored only while the original still matches.
	SourceHash string
	// Attempts counts the failed tries before this one.
	Attempts int
}
