package utils_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/thenktor/raigeki/internal/utils"
)

func TestRemoveNonAscii(t *testing.T) {
	expected := [][]string{
		[]string{"test1", "test2"}, []string{"test1", "test2"},
		[]string{"ネクライトーキー", "NECRY TALKIE"}, []string{"NECRY TALKIE"},
		[]string{"BFY#& cn&W,KE|"}, []string{"BFY#& cn&W,KE|"},
		[]string{"もっさ"}, []string{},
	}

	for i := 0; i < len(expected)/2; i = i + 2 {
		r := utils.RemoveNonAscii(expected[i])
		assert.EqualValues(t, expected[i+1], r)
	}
}

func TestUniqueIgnoringCase(t *testing.T) {
	expected := [][]string{
		[]string{"Necry Talkie", "NECRY TALKIE"}, []string{"Necry Talkie"},
		[]string{"ネクライトーキー", "NECRY TALKIE"}, []string{"ネクライトーキー", "NECRY TALKIE"},
		[]string{"BFY#& cn&W,KE|"}, []string{"BFY#& cn&W,KE|"},
		[]string{"もっさ"}, []string{"もっさ"},
	}

	for i := 0; i < len(expected)/2; i = i + 2 {
		r := utils.UniqueIgnoringCase(expected[i])
		assert.EqualValues(t, expected[i+1], r)
	}
}

func TestRemoveInBoth(t *testing.T) {
	expected := [][]string{
		{"Necry Talkie", "NECRY TALKIE"}, {"Necry Talkie"}, {"NECRY TALKIE"},
		{"ネクライトーキー", "NECRY TALKIE"}, {"ネクライトーキー", "NECRY TALKIE"}, {},
		{"BFY#& cn&W,KE|", "bleh"}, {"BFY#& cn&W,KE|"}, {"bleh"},
	}

	for i := 0; i < len(expected)/3; i = i + 3 {
		r := utils.RemoveInBoth(expected[i], expected[i+1])
		assert.EqualValues(t, expected[i+2], r)
	}
}

func TestParseUUIDSlice(t *testing.T) {
	a := "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	b := "69158f97-4c07-4c4e-baf8-4e4ab1ed666e"

	got := utils.ParseUUIDSlice([]string{a, "not-a-uuid", "", b})
	if len(got) != 2 {
		t.Fatalf("got %v, want 2 valid UUIDs", got)
	}
	if got[0].String() != a || got[1].String() != b {
		t.Fatalf("got %v", got)
	}
	if ids := utils.ParseUUIDSlice(nil); len(ids) != 0 {
		t.Fatalf("got %v, want empty slice", ids)
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.1:4321" // private peer: a local reverse proxy
	assert.Equal(t, "10.0.0.1", utils.ClientIP(r))

	// append-semantics proxy (nginx $proxy_add_x_forwarded_for): the real
	// client is appended last, a spoofed first entry must not win
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.7")
	assert.Equal(t, "203.0.113.7", utils.ClientIP(r))

	// single entry (replace-semantics proxy, e.g. Caddy)
	r.Header.Set("X-Forwarded-For", "203.0.113.7")
	assert.Equal(t, "203.0.113.7", utils.ClientIP(r))

	r.Header.Del("X-Forwarded-For")
	r.Header.Set("X-Real-IP", "198.51.100.9")
	assert.Equal(t, "198.51.100.9", utils.ClientIP(r))

	// a public client must not be able to forge the logged/rate-limited IP
	r.Header.Set("X-Forwarded-For", "203.0.113.7")
	r.RemoteAddr = "198.51.100.23:4321"
	assert.Equal(t, "198.51.100.23", utils.ClientIP(r), "XFF from a public peer is ignored")

	r.Header.Del("X-Real-IP")
	r.RemoteAddr = "not-an-addr"
	assert.Equal(t, "not-an-addr", utils.ClientIP(r))
}
