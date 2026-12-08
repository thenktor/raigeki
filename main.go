package main

import (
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

func main() {
	version, commit := buildInfo()

	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(engine.VersionLine(version, commit))
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "purge-database" {
		// A destructive command: without -force it asks for a typed confirmation.
		fs := flag.NewFlagSet("purge-database", flag.ExitOnError)
		force := fs.Bool("force", false, "delete without asking for confirmation")
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		if err := engine.PurgeDatabase(readEnvOrFile, os.Stdout, os.Stdin, version, commit, *force); err != nil {
			fmt.Fprintf(os.Stderr, "%s\n", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "purge-artist-images" {
		runImagePurge(os.Args[1], engine.PurgeArtistImages, version, commit)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "purge-album-images" {
		runImagePurge(os.Args[1], engine.PurgeAlbumImages, version, commit)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "reset-password" {
		if err := engine.ResetPassword(readEnvOrFile, os.Stdout, version, commit); err != nil {
			fmt.Fprintf(os.Stderr, "%s\n", err)
			os.Exit(1)
		}
		return
	}
	if err := engine.Run(readEnvOrFile, os.Stdout, version, commit); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		os.Exit(1)
	}
}

// runImagePurge parses -force for one of the image purge commands and runs it.
func runImagePurge(name string, purge func(getenv func(string) string, w io.Writer, confirm io.Reader, version, commit string, force bool) error, version, commit string) {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	force := fs.Bool("force", false, "delete without asking for confirmation")
	if err := fs.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}
	if err := purge(readEnvOrFile, os.Stdout, os.Stdin, version, commit, *force); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		os.Exit(1)
	}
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
