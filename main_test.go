package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRunHelp(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		var out bytes.Buffer
		if err := run([]string{arg}, &out, "v0.4.0", "1b2c3d4"); err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
		for _, want := range []string{
			"Raigeki v0.4.0 (1b2c3d4)",
			"raigeki [serve]",
			"version",
			"reset-password",
			"purge-database",
			"purge-artist-images",
			"purge-album-images",
			"-force",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: overview does not mention %q", arg, want)
			}
		}
	}
}

// A typo must not start the server: it is a usage error and exits with 2.
func TestRunUnknownCommand(t *testing.T) {
	var out bytes.Buffer
	err := run([]string{"purge-databse"}, &out, "v0.4.0", "1b2c3d4")

	var ue usageError
	if !errors.As(err, &ue) {
		t.Fatalf("unknown command: got %v, want a usage error", err)
	}
	if !strings.Contains(err.Error(), `unknown command "purge-databse"`) {
		t.Errorf("unhelpful message: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("an unknown command should not start anything, got %q", out.String())
	}
}

func TestRunVersion(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"version"}, &out, "v0.4.0", "1b2c3d4"); err != nil {
		t.Fatalf("version: %v", err)
	}
	if got, want := out.String(), "Raigeki v0.4.0 (1b2c3d4)\n"; got != want {
		t.Errorf("version printed %q, want %q", got, want)
	}
}

// A delete without -id is a usage error, not a delete of item 0.
func TestRunDeleteNeedsID(t *testing.T) {
	for _, name := range []string{"delete-artist", "delete-album", "delete-track"} {
		var out bytes.Buffer
		err := run([]string{name}, &out, "v0.4.0", "1b2c3d4")

		var ue usageError
		if !errors.As(err, &ue) {
			t.Fatalf("%s: got %v, want a usage error", name, err)
		}
		if !strings.Contains(err.Error(), "needs -id") {
			t.Errorf("%s: unhelpful message: %v", name, err)
		}
	}
}

// A merge needs both ids and they must differ, otherwise it would delete the
// item it is supposed to keep.
func TestRunMergeNeedsBothIDs(t *testing.T) {
	for _, name := range []string{"merge-artist", "merge-album", "merge-track"} {
		var out bytes.Buffer

		for _, args := range [][]string{
			{name},
			{name, "-into-id", "5"},
			{name, "-from-id", "7"},
			{name, "-into-id", "5", "-from-id", "5"},
		} {
			var ue usageError
			if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
				t.Errorf("%v: got %v, want a usage error", args, err)
			}
		}
	}
}

// delete-alias needs its kind, the id and the alias.
func TestRunDeleteAliasNeedsFlags(t *testing.T) {
	for _, args := range [][]string{
		{"delete-alias"},
		{"delete-alias", "-kind", "artist"},
		{"delete-alias", "-kind", "artist", "-id", "5"},
		{"delete-alias", "-kind", "artist", "-alias", "x"},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

// remove-track-artist needs both ids.
func TestRunRemoveTrackArtistNeedsBothIDs(t *testing.T) {
	for _, args := range [][]string{
		{"remove-track-artist"},
		{"remove-track-artist", "-track-id", "944"},
		{"remove-track-artist", "-artist-id", "224"},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

// delete-listen needs the track and the timestamp.
func TestRunDeleteListenNeedsBothFlags(t *testing.T) {
	for _, args := range [][]string{
		{"delete-listen"},
		{"delete-listen", "-track-id", "446"},
		{"delete-listen", "-timestamp", "1135024438"},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}
