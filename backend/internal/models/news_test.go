package models

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCategory_ValidBehavior(t *testing.T) {
	tests := []struct {
		name     string
		category Category
		want     bool
	}{
		{"international", CategoryAnalytics, true},
		{"sport", CategoryInsides, true},
		{"interview", CategoryImportant, true},
		{"economics", CategoryEconomics, true},
		{"politics", CategoryPolitics, true},
		{"regional", CategoryRegional, true},
		{"removed news rubric", Category("Новини"), false},
		{"unknown rubric", Category("Фантастика"), false},
		{"lowercase sport", Category("спорт"), false},
		{"trailing space", Category("Спорт "), false},
		{"empty", Category(""), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.category.Valid(),
				"category %q validity must be %v", string(tt.category), tt.want)
		})
	}
}
