package web

import "testing"

func TestFmtTrackLength(t *testing.T) {
	for _, tc := range []struct {
		seconds int64
		want    string
	}{
		{0, "—"},
		{-5, "—"},
		{9, "9s"},
		{59, "59s"},
		{60, "1m 0s"},
		{492, "8m 12s"},
		{600, "10m 0s"},
		{3599, "59m 59s"},
		{3725, "1h 2m 5s"},
	} {
		if got := fmtTrackLength(tc.seconds); got != tc.want {
			t.Errorf("fmtTrackLength(%d) = %q, want %q", tc.seconds, got, tc.want)
		}
	}
}

func TestFmtShortID(t *testing.T) {
	for _, tc := range []struct {
		id   string
		want string
	}{
		{"", ""},
		{"abc789", "abc789"},
		{"12345678", "12345678"},
		{"123456789", "1234567…"},
		{"e6837613-3a33-44d5-9a17-faf27c473f4d", "e683761…"},
		{"30e96d46-9e2a-4a0a-b0e6-3c1c7b1e2d4f", "30e96d4…"},
	} {
		if got := fmtShortID(tc.id); got != tc.want {
			t.Errorf("fmtShortID(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}
}
