package models

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLang_ValidBehavior(t *testing.T) {
	tests := []struct {
		name string
		lang Lang
		want bool
	}{
		{"ukrainian", LangUA, true},
		{"russian", LangRU, true},
		{"english", LangEN, true},
		{"empty", Lang(""), false},
		{"uppercase", Lang("UK"), false},
		{"unsupported", Lang("de"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.lang.Valid(),
				"language %q validity must be %v", string(tt.lang), tt.want)
		})
	}
}
