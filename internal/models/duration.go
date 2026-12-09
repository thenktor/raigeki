package models

// Where a track duration came from. The values are stored in
// tracks.duration_source, so they are part of the database and cannot be renamed
// without a migration.
const (
	// DurationUnknown is what rows written before the column existed carry, and
	// the default for anything that does not state a source.
	DurationUnknown = "unknown"
	// DurationScrobble is a value the client reported with the listen, from
	// additional_info.duration or duration_ms.
	DurationScrobble = "scrobble"
	// DurationMusicBrainz is the length of the recording in MusicBrainz.
	DurationMusicBrainz = "musicbrainz"
	// DurationSubsonic is the length the music server knows for its file.
	DurationSubsonic = "subsonic"
	// DurationImport is a value from an export file: Raigeki's own, a
	// ListenBrainz or a Spotify export. Where the number originally came from is
	// not in the file, so it stays "import".
	DurationImport = "import"
	// DurationManual is what an admin set with "raigeki set-duration".
	DurationManual = "manual"
)
