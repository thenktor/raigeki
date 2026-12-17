package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunHelp(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		var out bytes.Buffer
		if err := run([]string{arg}, &out, "v0.4.0", "1b2c3d4"); err != nil {
			t.Fatalf("%s: %v", arg, err)
		}
		for _, want := range []string{
			"Raigeki v0.4.0 (1b2c3d4)",
			"raigeki server",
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

// The four api key commands belong in one block. A command that splits them
// pushes rename-apikey and delete-apikey a section away from the key they
// change, and the overview is where a reader looks for them.
func TestApiKeyCommandsShareOneBlock(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, run([]string{"help"}, &out, "v0.4.0", "1b2c3d4"))

	want := []string{"add-apikey", "list-apikeys", "rename-apikey", "delete-apikey"}
	var lines []int
	for i, line := range strings.Split(out.String(), "\n") {
		name, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		for _, w := range want {
			if name == w {
				lines = append(lines, i)
			}
		}
	}

	require.Len(t, lines, len(want), "every api key command is in the overview")
	for i := 1; i < len(lines); i++ {
		if lines[i] != lines[i-1]+1 {
			t.Fatalf("something sits between the api key commands (overview lines %v)", lines)
		}
	}
}

// Starting the server is a command of its own, not what a bare invocation does:
// without a command the binary prints the overview and says what starts it.
func TestRunWithoutACommandPrintsTheOverview(t *testing.T) {
	var out bytes.Buffer
	err := run(nil, &out, "v0.4.0", "1b2c3d4")

	var ue usageError
	if !errors.As(err, &ue) {
		t.Fatalf("no arguments: got %v, want a usage error", err)
	}
	if !strings.Contains(err.Error(), "raigeki server") {
		t.Errorf("the message does not say how to start the server: %v", err)
	}
	if !strings.Contains(out.String(), "raigeki server           start the server") {
		t.Errorf("the overview does not list the server command: %q", out.String())
	}
}

// The server command reads no flags, so anything after it is a mistake worth
// naming instead of a server that starts with an argument nobody looks at.
func TestRunServerTakesNoArguments(t *testing.T) {
	var out bytes.Buffer
	err := run([]string{"server", "-pidfile", "/tmp/x"}, &out, "v0.4.0", "1b2c3d4")

	var ue usageError
	if !errors.As(err, &ue) {
		t.Fatalf("server with a flag: got %v, want a usage error", err)
	}
}

// ignore-artist has one flag it cannot work without. Before that flag was
// registered as required, a bare invocation ran into the database and answered
// with an error about the name instead of showing what the command takes.
func TestRunIgnoreArtistNeedsAName(t *testing.T) {
	var out bytes.Buffer
	err := run([]string{"ignore-artist"}, &out, "v0.4.0", "1b2c3d4")

	var ue usageError
	require.ErrorAs(t, err, &ue)
	assert.Contains(t, err.Error(), "needs -name")
	for _, want := range []string{
		"usage:",
		"raigeki ignore-artist -name <name>",
		"compared case-insensitively",
	} {
		assert.Contains(t, out.String(), want)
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

// A command that needs a flag explains what it takes when it is called without
// one, instead of only naming the flag that is missing.
func TestRunMissingFlagPrintsTheCommandHelp(t *testing.T) {
	for _, cmd := range commands("v0.4.0", "1b2c3d4", io.Discard) {
		flags := cmd.takeFlags()
		if len(flags) == 0 {
			continue
		}

		var out bytes.Buffer
		err := run([]string{cmd.name}, &out, "v0.4.0", "1b2c3d4")

		var ue usageError
		if !errors.As(err, &ue) {
			t.Errorf("%s: got %v, want a usage error", cmd.name, err)
			continue
		}
		if want := "needs -" + flags[0]; !strings.Contains(err.Error(), want) {
			t.Errorf("%s: message %q does not mention %q", cmd.name, err, want)
		}
		for _, want := range []string{
			"usage:",
			"raigeki " + cmd.name + " -" + flags[0],
			cmd.usage,
			"flags:",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: the help does not contain %q:\n%s", cmd.name, want, out.String())
			}
		}
	}
}

// The flags after the first one are required as well: a command that got one but
// not the other still says what it takes.
func TestRunLaterRequiredFlagPrintsTheCommandHelp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"restore"}, "needs -file"},
		{[]string{"set-duration"}, "needs -track-id"},
		{[]string{"set-duration", "-track-id", "5"}, "needs -seconds"},
		{[]string{"add-track-artist", "-track-id", "5"}, "needs -artist-id"},
		{[]string{"move-to-artist", "-kind", "album", "-id", "5"}, "needs -artist-id"},
		{[]string{"move-to-album", "-album-id", "5"}, "needs -track-id"},
		{[]string{"delete-listen-range", "-track-id", "5"}, "needs -after"},
		{[]string{"delete-listen-range", "-track-id", "5", "-after", "2026-01-01"}, "needs -before"},
		{[]string{"fix-album-titles", "-fix-it"}, "needs -source"},
	} {
		var out bytes.Buffer
		err := run(tc.args, &out, "v0.4.0", "1b2c3d4")

		var ue usageError
		if !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", tc.args, err)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: message %q does not mention %q", tc.args, err, tc.want)
		}
		if !strings.Contains(out.String(), "flags:") {
			t.Errorf("%v: the help was not printed:\n%s", tc.args, out.String())
		}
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

// remove-album-artist needs both ids.
func TestRunRemoveAlbumArtistNeedsBothIDs(t *testing.T) {
	for _, args := range [][]string{
		{"remove-album-artist"},
		{"remove-album-artist", "-album-id", "944"},
		{"remove-album-artist", "-artist-id", "224"},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

// cleanup-by-subsonic refuses a kind it cannot clean, a loose level that does not
// exist and a negative threshold — before it opens the database.
func TestRunCleanupBySubsonicRejectsBadFlags(t *testing.T) {
	for _, args := range [][]string{
		{"cleanup-by-subsonic", "-kind", "release"},
		{"cleanup-by-subsonic", "-loose", "3"},
		{"cleanup-by-subsonic", "-max-listens", "-1"},
	} {
		var out bytes.Buffer
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); err == nil {
			t.Errorf("%v: got no error", args)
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

// delete-listen-range needs the track and both bounds, and the bounds have to be
// readable times.
func TestRunDeleteListenRangeNeedsBounds(t *testing.T) {
	for _, args := range [][]string{
		{"delete-listen-range"},
		{"delete-listen-range", "-track-id", "446"},
		{"delete-listen-range", "-track-id", "446", "-after", "2005-12-01"},
		{"delete-listen-range", "-track-id", "446", "-before", "2006-01-01"},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

// The bounds take a date, a date with time or RFC 3339, and mean UTC.
func TestTimeFlagParsing(t *testing.T) {
	want := time.Date(2005, 12, 19, 20, 33, 58, 0, time.UTC)

	for _, in := range []string{
		"2005-12-19T20:33:58Z",
		"2005-12-19T21:33:58+01:00",
		"2005-12-19 20:33:58",
	} {
		var f timeFlag
		if err := f.Set(in); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if !want.Equal(f.t) {
			t.Errorf("%s: parsed to %s, want %s", in, f.t, want)
		}
		if got := f.String(); got != "2005-12-19T20:33:58Z" {
			t.Errorf("%s: String() = %q", in, got)
		}
	}

	var dateOnly timeFlag
	if err := dateOnly.Set("2005-12-19"); err != nil {
		t.Fatalf("date only: %v", err)
	}
	if wantDate := time.Date(2005, 12, 19, 0, 0, 0, 0, time.UTC); !wantDate.Equal(dateOnly.t) {
		t.Errorf("a date should be midnight UTC, got %s", dateOnly.t)
	}

	for _, in := range []string{"", "19.12.2005", "2005-13-01", "gestern"} {
		var f timeFlag
		if err := f.Set(in); err == nil {
			t.Errorf("%q should not parse", in)
		}
	}
}

// delete-apikey needs the id of the key.
func TestRunDeleteApikeyNeedsID(t *testing.T) {
	var out bytes.Buffer
	var ue usageError
	if err := run([]string{"delete-apikey"}, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
		t.Errorf("got %v, want a usage error", err)
	}
}

// set-mbid needs the kind, the id and the id to set.
func TestRunSetMbidNeedsFlags(t *testing.T) {
	for _, args := range [][]string{
		{"set-mbid"},
		{"set-mbid", "-kind", "album"},
		{"set-mbid", "-kind", "album", "-id", "153"},
		{"set-mbid", "-kind", "album", "-mbid", "11111111-2222-3333-4444-555555555555"},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

// add-alias needs kind, id and the spelling.
func TestRunAddAliasNeedsFlags(t *testing.T) {
	for _, args := range [][]string{
		{"add-alias"},
		{"add-alias", "-kind", "artist"},
		{"add-alias", "-kind", "artist", "-id", "14"},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

func TestRunRenameUserNeedsName(t *testing.T) {
	for _, args := range [][]string{
		{"rename-user"},
		{"rename-user", "-name", "   "},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

func TestRunSetPrimaryAliasNeedsFlags(t *testing.T) {
	for _, args := range [][]string{
		{"set-primary-alias"},
		{"set-primary-alias", "-kind", "artist"},
		{"set-primary-alias", "-kind", "artist", "-id", "15"},
		{"set-primary-alias", "-kind", "artist", "-id", "15", "-alias", "  "},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

func TestRunRenameApiKeyNeedsFlags(t *testing.T) {
	for _, args := range [][]string{
		{"rename-apikey"},
		{"rename-apikey", "-label", "Navidrome"},
		{"rename-apikey", "-id", "2"},
		{"rename-apikey", "-id", "2", "-label", "  "},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

func TestRunAddListenNeedsFlags(t *testing.T) {
	for _, args := range [][]string{
		{"add-listen"},
		{"add-listen", "-track-id", "1"},
		{"add-listen", "-timestamp", "1700000000"},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

func TestRunNewWriteCommandsNeedFlags(t *testing.T) {
	for _, args := range [][]string{
		{"set-various-artists"},
		{"add-track-artist"},
		{"add-track-artist", "-artist-id", "2"},
		{"set-primary-artist"},
		{"set-primary-artist", "-kind", "track", "-id", "1"},
		{"set-primary-artist", "-kind", "track", "-artist-id", "2"},
	} {
		var out bytes.Buffer
		var ue usageError
		if err := run(args, &out, "v0.4.0", "1b2c3d4"); !errors.As(err, &ue) {
			t.Errorf("%v: got %v, want a usage error", args, err)
		}
	}
}

// A command has no business waiting: a database directory that cannot be opened is
// an error with the path in it, not a retry loop. The server keeps its retries.
func TestRunFailsFastWhenTheDatabaseIsNotThere(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(broken, []byte("x"), 0o644))
	t.Setenv("RAIGEKI_DB_DIR", broken)

	start := time.Now()
	var out bytes.Buffer
	err := run([]string{"check"}, &out, "v0.4.0", "1b2c3d4")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unable to open database file")
	assert.Contains(t, err.Error(), broken, "the message names the directory")
	assert.Less(t, time.Since(start), 5*time.Second, "it gave up instead of retrying")
}
