package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"codeberg.org/unixery/buildinfo"
	"github.com/thenktor/raigeki/engine"
)

// buildInfo reports what the binary was built from: the version to show and the
// commit it came from. The values the linker set win (see Makefile and
// Dockerfile), the record the go toolchain stamps into the binary is the
// fallback, and `go run` without ldflags leaves both empty.
func buildInfo() (version, commit string) {
	if buildinfo.GitTag != "" && buildinfo.GitTag != "n/a" {
		version = buildinfo.GitTag
	}
	if buildinfo.GitSha != "" && buildinfo.GitSha != "n/a" {
		commit = buildinfo.GitSha
	}

	revision, mainVersion := vcsInfo()
	if commit == "" {
		commit = revision
	}
	if version == "" {
		switch {
		case revision != "":
			version = revision
		case mainVersion != "":
			version = mainVersion
		default:
			version = "dev"
		}
	}

	return version, commit
}

// vcsInfo returns the short commit the go toolchain recorded, suffixed with
// -dirty when the tree was not clean, plus the module version it derived from
// the repository tags.
func vcsInfo() (revision, mainVersion string) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", ""
	}

	var modified bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}

	if len(revision) > 7 {
		revision = revision[:7]
	}
	if revision != "" && modified {
		revision += "-dirty"
	}

	if v := info.Main.Version; v != "" && v != "(devel)" {
		mainVersion = v
	}

	return revision, mainVersion
}

// flags are the values the dispatcher parsed for a command.
type flags struct {
	force        bool
	notTracks    bool
	verbose      bool
	id           int32
	from         int32
	replaceImage bool
	kind         string
	alias        string
	mbid         string
	label        string
	name         string
	client       string
	track        int32
	artist       int32
	artistIDs    idsFlag
	various      bool
	primary      bool
	timestamp    int64
	seconds      int
	dir          string
	file         string
	pidFile      string
	limit        int32
	maxListens   int64
	showAll      bool
	loose        int
	fixBy        string
	fixIt        bool
	albumMerge   bool
	source       string
	ignore       bool
	note         string
	// includeVarious registers -various with a default of false, for
	// find-duplicates: compare Various Artists releases by title as well.
	includeVarious bool
	// mergeInto registers -merge-into, the entry a duplicate group is merged into.
	mergeInto int32
	after     time.Time
	before    time.Time
}

// command is one subcommand of the binary.
type command struct {
	name string
	// section groups the overview; a change starts a new block.
	section string
	// usage is the one line in the overview.
	usage string
	// the booleans say which flags the command takes, the strings name the ones
	// that take an id (without the leading dash): "id" for a delete, "into-id"
	// and "from-id" for a merge.
	force bool
	// notTracks registers -not-tracks, for a command that can take the tracks
	// of an album along with it.
	notTracks bool
	image     bool // -replace-image
	id        string
	from      string
	// idHelp says what the id flag means for this command.
	idHelp string
	// kind registers -kind, which every command that has it requires; alias
	// registers -alias, mbid registers -mbid.
	kind  bool
	alias bool
	mbid  bool
	// label registers -label, labelRequired makes it mandatory (the key is
	// created without one, renamed with one). rename registers -name. client
	// registers -client.
	label         bool
	labelRequired bool
	rename        bool
	client        bool
	// artists registers a repeatable -artist-id, various -various, primary
	// -primary. kinds overrides what -kind accepts in the help text.
	artists bool
	seconds bool
	// markPrimary registers -primary with a default of false, for add-alias.
	markPrimary bool
	// maxListens registers -max-listens, the listen count a cleanup uses as its
	// threshold; verbose registers -verbose, which lists what a report counted;
	// showAll registers -show-all, which also lists what a run leaves untouched.
	maxListens bool
	verbose    bool
	showAll    bool
	// loose registers -loose, how much of a spelling is ignored; fixBy registers
	// -fix-by, which method resolves a group on its own.
	loose bool
	fixBy bool
	// dir registers -dir, fileFlag names the -file flag ("file" or empty),
	// pidFile registers -pidfile.
	dir        bool
	fileFlag   string
	pidFile    bool
	fixIt      bool
	albumMerge bool
	// source registers -source, where the album name comes from.
	source bool
	// limit registers -limit; limitHelp overrides the wording of the command's
	// entries ("look at this many albums" instead of "check this many entries").
	limit     bool
	limitHelp string
	kinds     string
	various   bool
	primary   bool
	// track and artist name the flags that take an id of that kind.
	track  string
	artist string
	// timestamp registers a -timestamp flag with that name.
	timestamp string
	// after and before register time range flags with that name.
	after  string
	before string
	// ignoreFlag registers -ignore, which adds a rule for the deleted artist;
	// noteFlag registers -note, the reason stored with such a rule. nameFlag
	// registers -name with its own help text.
	ignoreFlag     bool
	noteFlag       bool
	includeVarious bool
	mergeInto      bool
	nameFlag       string
	nameHelp       string
	run            func(flags) error
}

// timeFlag is a -after/-before value: a date or a date with time. Without an
// explicit offset it is UTC, like the timestamps in the database.
type timeFlag struct{ t time.Time }

func (f *timeFlag) String() string {
	if f == nil || f.t.IsZero() {
		return ""
	}
	return f.t.UTC().Format(time.RFC3339)
}

func (f *timeFlag) Set(s string) error {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			f.t = t
			return nil
		}
	}
	return fmt.Errorf("expected 2006-01-02, \"2006-01-02 15:04:05\" or %s, in UTC", time.RFC3339)
}

// usageError marks a command line the binary could not make sense of; it exits
// with 2 instead of 1, the way flag does for a wrong flag.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func main() {
	version, commit := buildInfo()

	if err := run(os.Args[1:], os.Stdout, version, commit); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		var ue usageError
		if errors.As(err, &ue) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

// run dispatches the arguments: "server" starts the server, no argument prints
// the overview, "help" prints it too, everything else is a subcommand from
// commands.
func run(args []string, out io.Writer, version, commit string) error {
	cmdList := commands(version, commit, out)

	if len(args) == 0 {
		usage(out, cmdList, version, commit)
		return usageError{msg: "a command is required; \"raigeki server\" starts the server"}
	}
	if args[0] == "server" {
		if len(args) > 1 {
			return usageError{msg: "server takes no arguments; it is configured through the RAIGEKI_* environment variables"}
		}
		return engine.Run(readEnvOrFile, out, version, commit)
	}
	if args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage(out, cmdList, version, commit)
		return nil
	}

	for _, cmd := range cmdList {
		if cmd.name != args[0] {
			continue
		}
		fs := flag.NewFlagSet(cmd.name, flag.ExitOnError)
		var f flags
		var id, from, limit, mergeInto int
		if cmd.force {
			fs.BoolVar(&f.force, "force", false, "do it without asking for confirmation")
		}
		if cmd.notTracks {
			fs.BoolVar(&f.notTracks, "not-tracks", false, "leave the tracks of an album on the artists they credit now")
		}
		if cmd.id != "" {
			fs.IntVar(&id, cmd.id, 0, cmd.idHelp)
		}
		if cmd.from != "" {
			fs.IntVar(&from, cmd.from, 0, "the id of the item that is deleted (see the URL in the web interface)")
		}
		if cmd.image {
			fs.BoolVar(&f.replaceImage, "replace-image", false, "take the artwork of the merged-in item")
		}
		if cmd.kind {
			kinds := cmd.kinds
			if kinds == "" {
				kinds = engine.AliasKinds()
			}
			fs.StringVar(&f.kind, "kind", "", "the kind of item, one of "+kinds)
		}
		if cmd.alias {
			fs.StringVar(&f.alias, "alias", "", "the alias exactly as it is stored")
		}
		if cmd.mbid {
			fs.StringVar(&f.mbid, "mbid", "", "the MusicBrainz ID as a UUID")
		}
		if cmd.label {
			fs.StringVar(&f.label, "label", "", "what the key is for, e.g. the name of the client")
		}
		if cmd.rename {
			fs.StringVar(&f.name, "name", "", "the new name")
		}
		if cmd.nameFlag != "" {
			fs.StringVar(&f.name, cmd.nameFlag, "", cmd.nameHelp)
		}
		if cmd.dir {
			fs.StringVar(&f.dir, "dir", ".", "the directory to write the backup into")
		}
		if cmd.fileFlag != "" {
			fs.StringVar(&f.file, cmd.fileFlag, "", "the backup file to restore")
		}
		if cmd.fixIt {
			fs.BoolVar(&f.fixIt, "fix-it", false, "rename the albums instead of only reporting them")
		}
		if cmd.albumMerge {
			fs.BoolVar(&f.albumMerge, "merge", false, "merge albums whose corrected name already exists (not undoable)")
		}
		if cmd.source {
			fs.StringVar(&f.source, "source", "", "where the album name comes from, one of "+engine.AlbumTitleSources())
		}
		if cmd.limit {
			help := cmd.limitHelp
			if help == "" {
				help = "check this many entries at most, 0 means all"
			}
			fs.IntVar(&limit, "limit", 0, help)
		}
		if cmd.maxListens {
			// -kind decides which kind is looked at, so the text names none of them.
			fs.Int64Var(&f.maxListens, "max-listens", 1, "look at the entries with at most this many listens")
		}
		if cmd.verbose {
			fs.BoolVar(&f.verbose, "verbose", false, "list the rows the report counted")
		}
		if cmd.showAll {
			fs.BoolVar(&f.showAll, "show-all", false, "also list the entries the run leaves as they are")
		}
		if cmd.ignoreFlag {
			fs.BoolVar(&f.ignore, "ignore", false, "drop the scrobbles of the artist from now on, see ignore-artist")
		}
		if cmd.mergeInto {
			fs.IntVar(&mergeInto, "merge-into", 0,
				"merge the group this id is in into it, instead of letting -fix-by decide")
		}
		if cmd.includeVarious {
			fs.BoolVar(&f.includeVarious, "various", false,
				"also group releases by title when the one to keep is a Various Artists release")
		}
		if cmd.noteFlag {
			fs.StringVar(&f.note, "note", "", "why the artist is ignored, printed by list-ignored-artists")
		}
		if cmd.pidFile {
			fs.StringVar(&f.pidFile, "pidfile", engine.DefaultPidFile,
				"a pid file to check whether the server is still running; only used when it exists")
		}
		if cmd.fixBy {
			fs.StringVar(&f.fixBy, "fix-by", "", "merge the groups on the way: \"mbid\" (the only member with a MusicBrainz ID) or \"listens\" (into the one with the most)")
		}
		if cmd.loose {
			fs.IntVar(&f.loose, "loose", 0, "how much of a spelling to ignore: 0 case and spaces, 1 also punctuation, 2 also diacritics")
		}
		if cmd.seconds {
			fs.IntVar(&f.seconds, "seconds", 0, "the length of the track in seconds")
		}
		if cmd.artists {
			fs.Var(&f.artistIDs, "artist-id", "an artist to add, repeat the flag for several")
		}
		if cmd.various {
			fs.BoolVar(&f.various, "various", true, "true marks the album as a compilation, -various=false clears it")
		}
		if cmd.primary {
			fs.BoolVar(&f.primary, "primary", true, "true makes the artist the primary one, -primary=false removes that")
		}
		if cmd.markPrimary {
			fs.BoolVar(&f.primary, "primary", false, "also make it the name that is shown")
		}
		if cmd.client {
			fs.StringVar(&f.client, "client", "", "what reported the listen, defaults to \"Command line\"")
		}
		var trackID, artistID int
		if cmd.track != "" {
			fs.IntVar(&trackID, cmd.track, 0, "the id of the track")
		}
		if cmd.artist != "" {
			fs.IntVar(&artistID, cmd.artist, 0, "the id of the artist")
		}
		if cmd.timestamp != "" {
			fs.Int64Var(&f.timestamp, cmd.timestamp, 0, "the timestamp of the listen in seconds since the epoch")
		}
		var after, before timeFlag
		if cmd.after != "" {
			fs.Var(&after, cmd.after, "start of the range, included: 2006-01-02, \"2006-01-02 15:04:05\" or RFC 3339, in UTC")
		}
		if cmd.before != "" {
			fs.Var(&before, cmd.before, "end of the range, included: 2006-01-02, \"2006-01-02 15:04:05\" or RFC 3339, in UTC")
		}
		// flag exits with 2 on a wrong flag, which is what we want.
		_ = fs.Parse(args[1:])
		f.id, f.from = int32(id), int32(from)
		f.mergeInto = int32(mergeInto)
		f.track, f.artist = int32(trackID), int32(artistID)
		f.limit = int32(limit)
		f.after, f.before = after.t, before.t

		// A command called without a flag it needs prints what it takes instead of
		// naming the missing one alone.
		if missing := cmd.missingFlag(f); missing != "" {
			commandUsage(out, cmd, fs, version, commit)
			return usageError{fmt.Sprintf("%s needs -%s", cmd.name, missing)}
		}
		if cmd.from != "" && f.id == f.from {
			return usageError{fmt.Sprintf("-%s and -%s must be different items", cmd.id, cmd.from)}
		}
		return cmd.run(f)
	}

	return usageError{fmt.Sprintf("unknown command %q, run %q for an overview", args[0], "raigeki help")}
}

// commands is the list of subcommands, in the order the overview shows them.
func commands(version, commit string, out io.Writer) []command {
	return []command{
		{
			section: "info",
			name:    "version",
			usage:   "print the version and the commit it was built from",
			run: func(flags) error {
				_, err := fmt.Fprintln(out, engine.VersionLine(version, commit))
				return err
			},
		},
		{
			section: "info",
			name:    "check",
			usage:   "report rows the cleanup missed and check the listen counters",
			verbose: true,
			run: func(f flags) error {
				return engine.Check(readEnvOrFile, out, version, commit, f.verbose)
			},
		},
		{
			section: "info",
			name:    "backup",
			usage:   "write a copy of the database into a directory",
			run: func(f flags) error {
				return engine.Backup(readEnvOrFile, out, version, commit, f.dir)
			},
			dir: true,
		},
		{
			section:  "info",
			name:     "restore",
			usage:    "replace the database with a backup, needs -file",
			force:    true,
			fileFlag: "file",
			pidFile:  true,
			run: func(f flags) error {
				return engine.Restore(readEnvOrFile, out, os.Stdin, version, commit, f.file, f.pidFile, f.force)
			},
		},
		{
			section: "account",
			name:    "reset-password",
			usage:   "generate a new admin password and invalidate the sessions",
			run: func(flags) error {
				return engine.ResetPassword(readEnvOrFile, out, version, commit)
			},
		},
		{
			section: "account",
			name:    "rename-user",
			usage:   "rename the admin user",
			rename:  true,
			run: func(f flags) error {
				return engine.RenameUser(readEnvOrFile, out, version, commit, f.name)
			},
		},
		{
			section: "keys",
			name:    "add-apikey",
			usage:   "create an api key and print it",
			label:   true,
			run: func(f flags) error {
				return engine.AddApiKey(readEnvOrFile, out, version, commit, f.label)
			},
		},
		{
			section: "keys",
			name:    "list-apikeys",
			usage:   "list the api keys with their id",
			run: func(flags) error {
				return engine.ListApiKeys(readEnvOrFile, out, version, commit)
			},
		},
		{
			section:       "keys",
			name:          "rename-apikey",
			usage:         "change the label of an api key",
			id:            "id",
			idHelp:        "the id of the api key, see list-apikeys",
			label:         true,
			labelRequired: true,
			run: func(f flags) error {
				return engine.RenameApiKey(readEnvOrFile, out, version, commit, f.id, f.label)
			},
		},
		{
			section: "keys",
			name:    "delete-apikey",
			usage:   "delete an api key, needs -id",
			force:   true,
			id:      "id",
			idHelp:  "the id of the api key, see list-apikeys",
			run: func(f flags) error {
				return engine.DeleteApiKey(readEnvOrFile, out, os.Stdin, version, commit, f.id, f.force)
			},
		},
		{
			section:     "aliases",
			name:        "add-alias",
			usage:       "add a spelling to an artist, album or track",
			markPrimary: true,
			id:          "id",
			idHelp:      "the id of the item the alias belongs to",
			kind:        true,
			alias:       true,
			run: func(f flags) error {
				return engine.AddAlias(readEnvOrFile, out, version, commit, f.kind, f.id, f.alias, f.primary)
			},
		},
		{
			section: "aliases",
			name:    "set-primary-alias",
			usage:   "make an alias the name that is shown",
			id:      "id",
			idHelp:  "the id of the item the alias belongs to",
			kind:    true,
			alias:   true,
			run: func(f flags) error {
				return engine.SetPrimaryAlias(readEnvOrFile, out, version, commit, f.kind, f.id, f.alias)
			},
		},
		{
			section: "aliases",
			name:    "delete-alias",
			usage:   "delete one alias of an artist, album or track",
			force:   true,
			id:      "id",
			idHelp:  "the id of the item the alias belongs to",
			kind:    true,
			alias:   true,
			run: func(f flags) error {
				return engine.DeleteAlias(readEnvOrFile, out, os.Stdin, version, commit, f.kind, f.id, f.alias, f.force)
			},
		},
		{
			section:  "artists",
			name:     "ignore-artist",
			usage:    "drop the scrobbles of an artist instead of storing them",
			nameFlag: "name",
			nameHelp: "the artist as a client sends it, compared case-insensitively",
			noteFlag: true,
			run: func(f flags) error {
				return engine.IgnoreArtist(readEnvOrFile, out, version, commit, f.name, f.note)
			},
		},
		{
			section: "artists",
			name:    "list-ignored-artists",
			usage:   "list the artists whose scrobbles are dropped",
			run: func(flags) error {
				return engine.ListIgnoredArtists(readEnvOrFile, out, version, commit)
			},
		},
		{
			section: "artists",
			name:    "unignore-artist",
			usage:   "store the scrobbles of an artist again, needs -id",
			force:   true,
			id:      "id",
			idHelp:  "the id of the rule, see list-ignored-artists",
			run: func(f flags) error {
				return engine.UnignoreArtist(readEnvOrFile, out, os.Stdin, version, commit, f.id, f.force)
			},
		},
		{
			section: "artists",
			name:    "add-track-artist",
			usage:   "link artists to a track, and to its album",
			track:   "track-id",
			artists: true,
			run: func(f flags) error {
				return engine.AddTrackArtist(readEnvOrFile, out, version, commit, f.track, f.artistIDs)
			},
		},
		{
			section: "artists",
			name:    "set-primary-artist",
			usage:   "credit an artist first on a track or an album",
			kind:    true,
			kinds:   engine.PrimaryArtistKinds(),
			id:      "id",
			idHelp:  "the id of the track or album",
			artist:  "artist-id",
			primary: true,
			run: func(f flags) error {
				return engine.SetPrimaryArtist(readEnvOrFile, out, version, commit, f.kind, f.id, f.artist, f.primary)
			},
		},
		{
			section:   "artists",
			name:      "move-to-artist",
			usage:     "move a track or an album to one artist",
			force:     true,
			notTracks: true,
			kind:      true,
			kinds:     engine.PrimaryArtistKinds(),
			id:        "id",
			idHelp:    "the id of the track or album",
			artist:    "artist-id",
			run: func(f flags) error {
				return engine.MoveToArtist(readEnvOrFile, out, os.Stdin, version, commit, f.kind, f.id, f.artist, !f.notTracks, f.force)
			},
		},
		{
			section: "artists",
			name:    "remove-track-artist",
			usage:   "take one artist off a track",
			force:   true,
			track:   "track-id",
			artist:  "artist-id",
			run: func(f flags) error {
				return engine.RemoveTrackArtist(readEnvOrFile, out, os.Stdin, version, commit, f.track, f.artist, f.force)
			},
		},
		{
			section: "artists",
			name:    "remove-album-artist",
			usage:   "take one artist off an album and its tracks",
			force:   true,
			id:      "album-id",
			idHelp:  "the album to take the artist off",
			artist:  "artist-id",
			run: func(f flags) error {
				return engine.RemoveAlbumArtist(readEnvOrFile, out, os.Stdin, version, commit, f.id, f.artist, f.force)
			},
		},
		{
			section: "metadata",
			name:    "set-duration",
			usage:   "overwrite the duration of a track",
			force:   true,
			track:   "track-id",
			seconds: true,
			run: func(f flags) error {
				return engine.SetDuration(readEnvOrFile, out, os.Stdin, version, commit, f.track, int32(f.seconds), f.force)
			},
		},
		{
			section: "metadata",
			name:    "set-mbid",
			usage:   "set the MusicBrainz ID of an artist, album or track",
			force:   true,
			id:      "id",
			idHelp:  "the id of the item",
			kind:    true,
			mbid:    true,
			run: func(f flags) error {
				return engine.SetMBID(readEnvOrFile, out, os.Stdin, version, commit, f.kind, f.id, f.mbid, f.force)
			},
		},
		{
			section: "metadata",
			name:    "set-various-artists",
			usage:   "mark an album as a various artists release",
			id:      "id",
			idHelp:  "the id of the album",
			various: true,
			run: func(f flags) error {
				return engine.SetVariousArtists(readEnvOrFile, out, version, commit, f.id, f.various)
			},
		},
		{
			section: "metadata",
			name:    "move-to-album",
			usage:   "move a track to another album",
			force:   true,
			id:      "album-id",
			idHelp:  "the album the track moves to",
			track:   "track-id",
			run: func(f flags) error {
				return engine.MoveToAlbum(readEnvOrFile, out, os.Stdin, version, commit, f.track, f.id, f.force)
			},
		},
		{
			section:   "listens",
			name:      "add-listen",
			usage:     "add one listen, needs -track-id and -timestamp",
			track:     "track-id",
			timestamp: "timestamp",
			client:    true,
			run: func(f flags) error {
				return engine.AddListen(readEnvOrFile, out, version, commit, f.track, f.timestamp, f.client)
			},
		},
		{
			section:   "listens",
			name:      "delete-listen",
			usage:     "delete one listen, needs -track-id and -timestamp",
			force:     true,
			track:     "track-id",
			timestamp: "timestamp",
			run: func(f flags) error {
				return engine.DeleteListen(readEnvOrFile, out, os.Stdin, version, commit, f.track, f.timestamp, f.force)
			},
		},
		{
			section: "listens",
			name:    "delete-listen-range",
			usage:   "delete the listens of a track in a range, needs -track-id, -after, -before",
			force:   true,
			track:   "track-id",
			after:   "after",
			before:  "before",
			run: func(f flags) error {
				return engine.DeleteListensInRange(readEnvOrFile, out, os.Stdin, version, commit, f.track, f.after, f.before, f.force)
			},
		},
		{
			section:    "delete",
			name:       "delete-artist",
			usage:      "delete an artist, its albums and their listens, needs -id",
			force:      true,
			id:         "id",
			idHelp:     "the id of the item, see the URL in the web interface",
			ignoreFlag: true,
			run: func(f flags) error {
				return engine.DeleteArtist(readEnvOrFile, out, os.Stdin, version, commit, f.id, f.force, f.ignore)
			},
		},
		{
			section: "delete",
			name:    "delete-album",
			usage:   "delete an album with its tracks and their listens, needs -id",
			force:   true,
			id:      "id",
			idHelp:  "the id of the item, see the URL in the web interface",
			run: func(f flags) error {
				return engine.DeleteAlbum(readEnvOrFile, out, os.Stdin, version, commit, f.id, f.force)
			},
		},
		{
			section: "delete",
			name:    "delete-track",
			usage:   "delete a track with its listens, needs -id",
			force:   true,
			id:      "id",
			idHelp:  "the id of the item, see the URL in the web interface",
			run: func(f flags) error {
				return engine.DeleteTrack(readEnvOrFile, out, os.Stdin, version, commit, f.id, f.force)
			},
		},
		{
			section: "merge",
			name:    "merge-artist",
			usage:   "merge the artist -from-id into -into-id and delete the former",
			force:   true,
			id:      "into-id",
			from:    "from-id",
			idHelp:  "the id of the item that survives (see the URL in the web interface)",
			image:   true,
			run: func(f flags) error {
				return engine.MergeArtist(readEnvOrFile, out, os.Stdin, version, commit, f.id, f.from, f.replaceImage, f.force)
			},
		},
		{
			section: "merge",
			name:    "merge-album",
			usage:   "merge the album -from-id into -into-id and delete the former",
			force:   true,
			id:      "into-id",
			from:    "from-id",
			idHelp:  "the id of the item that survives (see the URL in the web interface)",
			image:   true,
			run: func(f flags) error {
				return engine.MergeAlbum(readEnvOrFile, out, os.Stdin, version, commit, f.id, f.from, f.replaceImage, f.force)
			},
		},
		{
			section: "merge",
			name:    "merge-track",
			usage:   "merge the track -from-id into -into-id and delete the former",
			force:   true,
			id:      "into-id",
			from:    "from-id",
			idHelp:  "the id of the item that survives (see the URL in the web interface)",
			run: func(f flags) error {
				return engine.MergeTrack(readEnvOrFile, out, os.Stdin, version, commit, f.id, f.from, f.force)
			},
		},
		{
			section:        "cleanup",
			name:           "find-duplicates",
			usage:          "report entries that differ only in spelling",
			kind:           true,
			kinds:          "artist, album, track",
			loose:          true,
			fixBy:          true,
			force:          true,
			showAll:        true,
			includeVarious: true,
			mergeInto:      true,
			run: func(f flags) error {
				return engine.FindDuplicates(readEnvOrFile, out, os.Stdin, version, commit, f.kind, f.loose, f.fixBy, f.mergeInto, f.force, f.showAll, f.includeVarious)
			},
		},
		{
			section:    "cleanup",
			name:       "fix-album-titles",
			usage:      "correct album names that are only their track's name",
			force:      true,
			fixIt:      true,
			albumMerge: true,
			source:     true,
			limit:      true,
			limitHelp:  "look at this many albums at most, 0 means all",
			showAll:    true,
			run: func(f flags) error {
				return engine.FixAlbumTitles(readEnvOrFile, out, os.Stdin, version, commit, f.fixIt, f.albumMerge, f.source, f.force, f.showAll, f.limit)
			},
		},
		{
			section:    "cleanup",
			name:       "cleanup-by-subsonic",
			usage:      "delete entries without listens that the music server does not know",
			force:      true,
			kind:       true,
			kinds:      engine.CleanupKinds(),
			maxListens: true,
			loose:      true,
			showAll:    true,
			limit:      true,
			run: func(f flags) error {
				return engine.CleanupBySubsonic(readEnvOrFile, out, os.Stdin, version, commit, f.kind, f.maxListens, f.loose, f.limit, f.force, f.showAll)
			},
		},
		{
			section: "purge",
			name:    "purge-artist-images",
			usage:   "forget the stored artist pictures",
			force:   true,
			run: func(f flags) error {
				return engine.PurgeArtistImages(readEnvOrFile, out, os.Stdin, version, commit, f.force)
			},
		},
		{
			section: "purge",
			name:    "purge-album-images",
			usage:   "forget the stored album covers",
			force:   true,
			run: func(f flags) error {
				return engine.PurgeAlbumImages(readEnvOrFile, out, os.Stdin, version, commit, f.force)
			},
		},
		{
			section: "purge",
			name:    "purge-database",
			usage:   "delete all listening data, keep users and keys",
			force:   true,
			run: func(f flags) error {
				return engine.PurgeDatabase(readEnvOrFile, out, os.Stdin, version, commit, f.force)
			},
		},
	}
}

// missingFlag names the first flag the command cannot do without and did not get,
// in the order the call shows them, or the empty string when the call is complete.
// The id flags count as missing when they are not set, the string flags when they
// are empty.
func (c command) missingFlag(f flags) string {
	switch {
	case c.id != "" && f.id < 1:
		return c.id
	case c.from != "" && f.from < 1:
		return c.from
	case c.fileFlag != "" && strings.TrimSpace(f.file) == "":
		return c.fileFlag
	case c.source && strings.TrimSpace(f.source) == "":
		return "source"
	case c.kind && f.kind == "":
		return "kind"
	case c.mbid && f.mbid == "":
		return "mbid"
	case c.alias && strings.TrimSpace(f.alias) == "":
		return "alias"
	case c.labelRequired && strings.TrimSpace(f.label) == "":
		return "label"
	case c.rename && strings.TrimSpace(f.name) == "":
		return "name"
	case c.nameFlag != "" && strings.TrimSpace(f.name) == "":
		return c.nameFlag
	case c.track != "" && f.track < 1:
		return c.track
	case c.seconds && f.seconds < 1:
		return "seconds"
	case c.artists && len(f.artistIDs) == 0:
		return "artist-id"
	case c.artist != "" && f.artist < 1:
		return c.artist
	case c.timestamp != "" && f.timestamp < 1:
		return c.timestamp
	case c.after != "" && f.after.IsZero():
		return c.after
	case c.before != "" && f.before.IsZero():
		return c.before
	}
	return ""
}

// takeFlags lists the flags the command cannot work without, in the order the
// checks read them, under the name the FlagSet registered.
func (c command) takeFlags() []string {
	var names []string
	add := func(cond bool, name string) {
		if cond {
			names = append(names, name)
		}
	}
	add(c.id != "", c.id)
	add(c.from != "", c.from)
	add(c.fileFlag != "", c.fileFlag)
	add(c.source, "source")
	add(c.kind, "kind")
	add(c.mbid, "mbid")
	add(c.alias, "alias")
	add(c.labelRequired, "label")
	add(c.rename, "name")
	add(c.nameFlag != "", c.nameFlag)
	add(c.track != "", c.track)
	add(c.seconds, "seconds")
	add(c.artists, "artist-id")
	add(c.artist != "", c.artist)
	add(c.timestamp != "", c.timestamp)
	add(c.after != "", c.after)
	add(c.before != "", c.before)
	return names
}

// commandUsage prints what one command takes: the call with the flags it cannot
// do without, the line from the overview, and every flag with its meaning.
func commandUsage(w io.Writer, cmd command, fs *flag.FlagSet, version, commit string) {
	fmt.Fprintf(w, "%s\n\n", engine.VersionLine(version, commit))

	call := "  raigeki " + cmd.name
	for _, name := range cmd.takeFlags() {
		call += " -" + name + " <" + name + ">"
	}
	fmt.Fprint(w, "usage:\n")
	fmt.Fprintf(w, "%s\n\n", call)
	fmt.Fprintf(w, "%s\n\n", cmd.usage)

	fmt.Fprint(w, "flags:\n")
	previous := fs.Output()
	fs.SetOutput(w)
	fs.PrintDefaults()
	fs.SetOutput(previous)
}

// usage prints the overview of the binary.
func usage(w io.Writer, cmdList []command, version, commit string) {
	fmt.Fprintf(w, "%s\n\n", engine.VersionLine(version, commit))
	fmt.Fprint(w, "usage:\n")
	fmt.Fprint(w, "  raigeki server           start the server\n")
	fmt.Fprint(w, "  raigeki <command> [flags]\n\n")
	fmt.Fprint(w, "commands:\n")
	section := ""
	for _, cmd := range cmdList {
		// a blank line between the groups, so the overview stays readable
		if section != "" && cmd.section != section {
			fmt.Fprint(w, "\n")
		}
		section = cmd.section
		fmt.Fprintf(w, "  %-21s %s\n", cmd.name, cmd.usage)
	}
	fmt.Fprint(w, "\nA command with -force does not ask before it deletes.\n")
}

// idsFlag collects a flag that may be given more than once, the way one command
// can add several artists.
type idsFlag []int32

func (i *idsFlag) String() string {
	parts := make([]string, len(*i))
	for n, v := range *i {
		parts[n] = strconv.FormatInt(int64(v), 10)
	}
	return strings.Join(parts, ",")
}

func (i *idsFlag) Set(value string) error {
	id, err := strconv.ParseInt(value, 10, 32)
	if err != nil || id < 1 {
		return fmt.Errorf("%q is not an id", value)
	}
	*i = append(*i, int32(id))
	return nil
}

func readEnvOrFile(envName string) string {
	envContent := os.Getenv(envName)

	if envContent == "" {
		filename := os.Getenv(envName + "_FILE")

		if filename != "" {
			b, err := os.ReadFile(filename)

			if err != nil {
				log.Fatalf("Failed to load file for %s_FILE (%s): %s", envName, filename, err)
			}

			envContent = strings.TrimSpace(string(b))
		}
	}

	return envContent
}
