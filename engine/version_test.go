package engine_test

import (
	"testing"

	"github.com/thenktor/raigeki/engine"
)

func TestVersionLine(t *testing.T) {
	tests := []struct {
		version, commit, want string
	}{
		{"v0.4.0", "1b2c3d4", "Raigeki v0.4.0 (1b2c3d4)"},
		{"v0.4.0", "v0.4.0", "Raigeki v0.4.0"},
		{"v0.4.0", "", "Raigeki v0.4.0"},
		{"dev", "", "Raigeki dev"},
	}
	for _, tc := range tests {
		if got := engine.VersionLine(tc.version, tc.commit); got != tc.want {
			t.Errorf("VersionLine(%q, %q) = %q, want %q", tc.version, tc.commit, got, tc.want)
		}
	}
}
