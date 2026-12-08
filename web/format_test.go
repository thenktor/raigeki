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
