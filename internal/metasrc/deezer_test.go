package metasrc

import "testing"

// Deezer links to a generic grey silhouette instead of reporting a missing
// artist picture. The link has no md5 in its path, a real one does.
func TestDeezerPlaceholderPicture(t *testing.T) {
	tests := []struct {
		url   string
		want  bool
		label string
	}{
		{"https://cdn-images.dzcdn.net/images/artist//1000x1000-000000-80-0-0.jpg", true, "placeholder"},
		{"", true, "empty answer"},
		{"https://cdn-images.dzcdn.net/images/artist/6d1a67e21c4e2d6e5f0d3c0b2f0e1a4c/1000x1000-000000-80-0-0.jpg", false, "real picture"},
		{"https://cdn-images.dzcdn.net/images/cover/abc123/1000x1000-000000-80-0-0.jpg", false, "album cover"},
	}
	for _, tc := range tests {
		if got := deezerPlaceholderPicture(tc.url); got != tc.want {
			t.Errorf("%s: deezerPlaceholderPicture(%q) = %v, want %v", tc.label, tc.url, got, tc.want)
		}
	}
}
