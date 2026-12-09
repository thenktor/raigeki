package engine

import (
	"strings"
	"testing"
)

// The startup line has to answer "what does Raigeki use, and why is my server not in
// it" — artwork and durations come from partly different providers, and the music
// server is the only one that serves both.
func TestDescribeSources(t *testing.T) {
	tests := []struct {
		name string
		in   sources
		arts string
		durs string
	}{
		{
			name: "defaults",
			in:   sources{coverArtArchive: true, deezer: true, musicBrainz: true},
			arts: "coverartarchive,deezer",
			durs: "musicbrainz",
		},
		{
			name: "music server first for both",
			in:   sources{subsonic: true, coverArtArchive: true, deezer: true, musicBrainz: true},
			arts: "subsonic,coverartarchive,deezer",
			durs: "subsonic,musicbrainz",
		},
		{
			name: "music server and lastfm, no deezer",
			in:   sources{subsonic: true, lastfm: true, musicBrainz: true},
			arts: "subsonic,lastfm",
			durs: "subsonic,musicbrainz",
		},
		{
			name: "nothing enabled",
			in:   sources{},
			arts: "",
			durs: "none",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			artwork, durations := describeSources(tc.in)
			if got := strings.Join(artwork, ","); got != tc.arts {
				t.Errorf("artwork = %q, want %q", got, tc.arts)
			}
			if got := strings.Join(durations, ","); got != tc.durs {
				t.Errorf("durations = %q, want %q", got, tc.durs)
			}
		})
	}
}
