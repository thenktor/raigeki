package web

import (
	"strings"
	"testing"

	"github.com/thenktor/raigeki/internal/db"
)

func TestShortenKeyHidesLegacyShortKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
		want string
	}{
		{name: "empty", key: "", want: ""},
		{name: "one character", key: "x", want: "…"},
		{name: "four characters", key: "abcd", want: "…"},
		{name: "below minimum", key: strings.Repeat("x", db.MinAPIKeyLength-1), want: "…"},
		{name: "minimum", key: strings.Repeat("x", db.MinAPIKeyLength), want: "xxx…"},
		{name: "generated length", key: strings.Repeat("x", 48), want: "xxx…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shortenKey(tc.key); got != tc.want {
				t.Errorf("shortenKey() = %q, want %q", got, tc.want)
			}
		})
	}
}
