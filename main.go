package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"runtime/debug"
	"strings"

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

// command is one subcommand of the binary.
type command struct {
	name string
	// usage is the one line in the overview.
	usage string
	// force registers -force and hands it to run.
	force bool
	// id registers -id and hands the value to run.
	id  bool
	run func(force bool, id int32) error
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

// run dispatches the arguments: no argument or "serve" starts the server, "help"
// prints the overview, everything else is a subcommand from commands.
func run(args []string, out io.Writer, version, commit string) error {
	cmdList := commands(version, commit, out)

	if len(args) == 0 || args[0] == "serve" {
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
		var force bool
		if cmd.force {
			fs.BoolVar(&force, "force", false, "delete without asking for confirmation")
		}
		var id int
		if cmd.id {
			fs.IntVar(&id, "id", 0, "the id of the item, see the URL in the web interface")
		}
		// flag exits with 2 on a wrong flag, which is what we want.
		_ = fs.Parse(args[1:])
		if cmd.id && id < 1 {
			return usageError{fmt.Sprintf("%s needs -id, run %q for an overview", cmd.name, "raigeki help")}
		}
		return cmd.run(force, int32(id))
	}

	return usageError{fmt.Sprintf("unknown command %q, run %q for an overview", args[0], "raigeki help")}
}

// commands is the list of subcommands, in the order the overview shows them.
func commands(version, commit string, out io.Writer) []command {
	return []command{
		{
			name:  "version",
			usage: "print the version and the commit it was built from",
			run: func(bool, int32) error {
				_, err := fmt.Fprintln(out, engine.VersionLine(version, commit))
				return err
			},
		},
		{
			name:  "reset-password",
			usage: "generate a new admin password and invalidate the sessions",
			run: func(bool, int32) error {
				return engine.ResetPassword(readEnvOrFile, out, version, commit)
			},
		},
		{
			name:  "delete-artist",
			usage: "delete an artist, its albums and their listens, needs -id",
			force: true,
			id:    true,
			run: func(force bool, id int32) error {
				return engine.DeleteArtist(readEnvOrFile, out, os.Stdin, version, commit, id, force)
			},
		},
		{
			name:  "delete-album",
			usage: "delete an album with its tracks and their listens, needs -id",
			force: true,
			id:    true,
			run: func(force bool, id int32) error {
				return engine.DeleteAlbum(readEnvOrFile, out, os.Stdin, version, commit, id, force)
			},
		},
		{
			name:  "delete-track",
			usage: "delete a track with its listens, needs -id",
			force: true,
			id:    true,
			run: func(force bool, id int32) error {
				return engine.DeleteTrack(readEnvOrFile, out, os.Stdin, version, commit, id, force)
			},
		},
		{
			name:  "purge-artist-images",
			usage: "forget the stored artist pictures",
			force: true,
			run: func(force bool, _ int32) error {
				return engine.PurgeArtistImages(readEnvOrFile, out, os.Stdin, version, commit, force)
			},
		},
		{
			name:  "purge-album-images",
			usage: "forget the stored album covers",
			force: true,
			run: func(force bool, _ int32) error {
				return engine.PurgeAlbumImages(readEnvOrFile, out, os.Stdin, version, commit, force)
			},
		},
		{
			name:  "purge-database",
			usage: "delete all listening data, keep users and keys",
			force: true,
			run: func(force bool, _ int32) error {
				return engine.PurgeDatabase(readEnvOrFile, out, os.Stdin, version, commit, force)
			},
		},
	}
}

// usage prints the overview of the binary.
func usage(w io.Writer, cmdList []command, version, commit string) {
	fmt.Fprintf(w, "%s\n\n", engine.VersionLine(version, commit))
	fmt.Fprint(w, "usage:\n")
	fmt.Fprint(w, "  raigeki [serve]          start the server\n")
	fmt.Fprint(w, "  raigeki <command> [flags]\n\n")
	fmt.Fprint(w, "commands:\n")
	for _, cmd := range cmdList {
		fmt.Fprintf(w, "  %-21s %s\n", cmd.name, cmd.usage)
	}
	fmt.Fprint(w, "\nA command with -force does not ask before it deletes.\n")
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
