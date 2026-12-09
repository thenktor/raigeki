package cfg

import (
	"strings"
	"testing"
)

// The MusicBrainz rate limit is the one numeric setting where a silently
// corrected value would be dangerous: too fast trips the server's ban, too slow
// stalls the backfills, and a typo looks like a valid number.
func TestMusicBrainzRateLimit(t *testing.T) {
	tests := []struct {
		value   string
		want    float64
		wantErr string
	}{
		{"", defaultMusicBrainzRateLimit, ""},
		{"0.9", 0.9, ""},
		{"1", 1, ""},
		{"0.1", 0.1, ""},
		{"5", 5, ""},
		{"0.09", 0, "at least 0.1"},
		{"0", 0, "at least 0.1"},
		{"-1", 0, "at least 0.1"},
		{"abc", 0, "at least 0.1"},
	}

	for _, tc := range tests {
		t.Run("value="+tc.value, func(t *testing.T) {
			// a custom mirror keeps the "above 1 needs a mirror" rule out of the way
			got, err := loadConfig(func(key string) string {
				switch key {
				case MUSICBRAINZ_RATE_LIMIT_ENV:
					return tc.value
				case MUSICBRAINZ_URL_ENV:
					return "http://127.0.0.1:1"
				default:
					return ""
				}
			}, "test")
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("loadConfig: expected an error, got rate %v", got.musicBrainzRateLimit)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %q, want it to mention %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadConfig: %v", err)
			}
			if got.musicBrainzRateLimit != tc.want {
				t.Fatalf("rate = %v, want %v", got.musicBrainzRateLimit, tc.want)
			}
		})
	}
}

// Above one request per second is only allowed with a mirror.
func TestMusicBrainzRateLimitNeedsMirror(t *testing.T) {
	_, err := loadConfig(func(key string) string {
		if key == MUSICBRAINZ_RATE_LIMIT_ENV {
			return "2"
		}
		return ""
	}, "test")
	if err == nil {
		t.Fatal("loadConfig: expected an error for 2 requests per second against the default server")
	}
	if !strings.Contains(err.Error(), "cannot be higher than 1") {
		t.Fatalf("error = %q", err)
	}
}

// The default has to be the value that MusicBrainz actually tolerates.
func TestDefaultMusicBrainzRateLimit(t *testing.T) {
	if defaultMusicBrainzRateLimit != 0.5 {
		t.Fatalf("defaultMusicBrainzRateLimit = %v, want 0.5", defaultMusicBrainzRateLimit)
	}
}

// The music server limit is the instance owner's own infrastructure, so it is
// higher than MusicBrainz's — but a value that is not a number or below one
// request per second is still a typo, not a preference.
func TestSubsonicRateLimit(t *testing.T) {
	tests := []struct {
		value   string
		want    float64
		wantErr string
	}{
		{"", defaultSubsonicRateLimit, ""},
		{"25", 25, ""},
		{"100", 100, ""},
		{"1", 1, ""},
		{"2.5", 2.5, ""},
		{"0.5", 0, "at least 1"},
		{"0", 0, "at least 1"},
		{"-5", 0, "at least 1"},
		{"fast", 0, "at least 1"},
	}

	for _, tc := range tests {
		t.Run("value="+tc.value, func(t *testing.T) {
			got, err := loadConfig(func(key string) string {
				if key == SUBSONIC_RATE_LIMIT_ENV {
					return tc.value
				}
				return ""
			}, "test")
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("loadConfig: expected an error, got rate %v", got.subsonicRateLimit)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %q, want it to mention %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadConfig: %v", err)
			}
			if got.subsonicRateLimit != tc.want {
				t.Fatalf("rate = %v, want %v", got.subsonicRateLimit, tc.want)
			}
		})
	}
}
