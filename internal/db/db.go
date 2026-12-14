// package db defines the database interface
package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/models"
)

type ArtistStore interface {
	GetArtist(ctx context.Context, opts GetArtistOpts) (*models.Artist, error)
	GetArtistsForAlbum(ctx context.Context, id int32) ([]*models.Artist, error)
	// GetArtistsForAlbumTracks lists the artists the tracks of an album credit,
	// without the album links: a move that takes the tracks along has to know
	// them before it removes them.
	GetArtistsForAlbumTracks(ctx context.Context, id int32) ([]*models.Artist, error)
	GetArtistsForTrack(ctx context.Context, id int32) ([]*models.Artist, error)
	GetTopArtistsPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[RankedItem[*models.Artist]], error)
	GetAllArtistAliases(ctx context.Context, id int32) ([]models.Alias, error)
	SaveArtist(ctx context.Context, opts SaveArtistOpts) (*models.Artist, error)
	SaveArtistAliases(ctx context.Context, id int32, aliases []string, source string) error
	UpdateArtist(ctx context.Context, opts UpdateArtistOpts) error
	SetPrimaryArtistAlias(ctx context.Context, id int32, alias string) error
	SetPrimaryAlbumArtist(ctx context.Context, id int32, artistId int32, value bool) error
	SetPrimaryTrackArtist(ctx context.Context, id int32, artistId int32, value bool) error
	// The two Move methods make one artist the only credit of an album or a
	// track and set it primary. MoveTrackToArtist also links the artist to the
	// album of the track, so a track never credits somebody its album does not
	// know. MoveAlbumToArtist takes every track of the album along unless
	// withTracks is false.
	MoveAlbumToArtist(ctx context.Context, id int32, artistId int32, withTracks bool) error
	MoveTrackToArtist(ctx context.Context, id int32, artistId int32) error
	DeleteArtist(ctx context.Context, id int32) error
	DeleteArtistAlias(ctx context.Context, id int32, alias string) error
	MergeArtists(ctx context.Context, fromId, toId int32, replaceImage bool) error
	SearchArtists(ctx context.Context, q string) ([]*models.Artist, error)
	CountArtists(ctx context.Context, timeframe Timeframe) (int64, error)
	CountNewArtists(ctx context.Context, timeframe Timeframe) (int64, error)
	ArtistsWithoutImages(ctx context.Context, from int32) ([]*models.Artist, error)
	// The three WithAtMostListens lists answer the entries of one kind that the
	// library credits with no more than max listens, fewest first: the ones a
	// cleanup can look at without losing much. Albums and tracks carry the artist
	// the comparison with the music server needs.
	ArtistsWithAtMostListens(ctx context.Context, max int64) ([]CleanupCandidate, error)
	AlbumsWithAtMostListens(ctx context.Context, max int64) ([]CleanupCandidate, error)
	TracksWithAtMostListens(ctx context.Context, max int64) ([]CleanupCandidate, error)
}

// CleanupCandidate is one entry a cleanup looks at: what it is called, the artist it
// is credited to (empty for an artist itself) and the listens that hang on it.
type CleanupCandidate struct {
	ID      int32
	Name    string
	Artist  string
	Listens int64
	// Compilation is set for albums that carry the various artists flag. Their
	// artist list is the many artists of the compilation, while a music server
	// credits the album to "Various Artists".
	Compilation bool
}

type AlbumStore interface {
	GetAlbum(ctx context.Context, opts GetAlbumOpts) (*models.Album, error)
	GetAlbumWithNoMbzIDByTitles(ctx context.Context, artistId int32, titles []string) (*models.Album, error)
	GetTopAlbumsPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[RankedItem[*models.Album]], error)
	GetAllAlbumAliases(ctx context.Context, id int32) ([]models.Alias, error)
	SaveAlbum(ctx context.Context, opts SaveAlbumOpts) (*models.Album, error)
	SaveAlbumAliases(ctx context.Context, id int32, aliases []string, source string) error
	UpdateAlbum(ctx context.Context, opts UpdateAlbumOpts) error
	SetPrimaryAlbumAlias(ctx context.Context, id int32, alias string) error
	AddArtistsToAlbum(ctx context.Context, opts AddArtistsToAlbumOpts) error
	// ArtistOnAlbum counts the tracks of an album that credit an artist and
	// names the ones that credit them first: an album link cannot go while a
	// track of that album still points at the artist as its first.
	ArtistOnAlbum(ctx context.Context, albumID, artistID int32) (tracks int, primary []string, err error)
	DeleteAlbum(ctx context.Context, id int32) error
	DeleteAlbumAlias(ctx context.Context, id int32, alias string) error
	MergeAlbums(ctx context.Context, fromId, toId int32, replaceImage bool) error
	// MoveTrackToAlbum moves one track to another album, links its artists to
	// the target and cleans up the source album. A source album without a track
	// left is deleted.
	MoveTrackToAlbum(ctx context.Context, trackID, albumID int32) error
	SearchAlbums(ctx context.Context, q string) ([]*models.Album, error)
	CountAlbums(ctx context.Context, timeframe Timeframe) (int64, error)
	CountNewAlbums(ctx context.Context, timeframe Timeframe) (int64, error)
	AlbumsWithoutImages(ctx context.Context, from int32) ([]*models.Album, error)
	AlbumsWithoutReleaseGroupID(ctx context.Context, from int32) ([]AlbumMbzIDs, error)
	// AlbumsNamedAfterTheirTrack lists albums whose name is only the name of
	// their single track: an import without a release name produced them, so the
	// name is not a release name at all. requireMbz picks the ones MusicBrainz can
	// compare (they have a release ID) or the ones only a music server can help
	// with.
	AlbumsNamedAfterTheirTrack(ctx context.Context, limit int32, requireMbz bool) ([]AlbumNamedAfterTrack, error)
}

// AlbumNamedAfterTrack is one row of that list, with what the report needs.
type AlbumNamedAfterTrack struct {
	ID       int32
	Title    string
	MbzID    uuid.UUID
	ArtistID int32
	Artist   string
	Listens  int64
	// TrackTitle and TrackMbzID are the single track the album is named after;
	// the music server is asked for that recording.
	TrackTitle string
	TrackMbzID *uuid.UUID
}

type TrackStore interface {
	GetTrack(ctx context.Context, opts GetTrackOpts) (*models.Track, error)
	GetTracksWithNoDurationButHaveMbzID(ctx context.Context, from int32) ([]*models.Track, error)
	// GetTracksWithNoDuration lists every track without a duration, the input of
	// the music server lookup.
	GetTracksWithNoDuration(ctx context.Context, from int32) ([]*models.Track, error)
	// CountTracksWithoutDuration counts them, so a backfill can say what it leaves
	// behind for the next start. It counts the same view the backfill walks
	// (tracks_with_title), so the number cannot name a track the run could never
	// reach.
	CountTracksWithoutDuration(ctx context.Context) (int64, error)
	GetTopTracksPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[RankedItem[*models.Track]], error)
	GetAllTrackAliases(ctx context.Context, id int32) ([]models.Alias, error)
	SaveTrack(ctx context.Context, opts SaveTrackOpts) (*models.Track, error)
	SaveTrackAliases(ctx context.Context, id int32, aliases []string, source string) error
	UpdateTrack(ctx context.Context, opts UpdateTrackOpts) error
	SetPrimaryTrackAlias(ctx context.Context, id int32, alias string) error
	DeleteTrack(ctx context.Context, id int32) error
	DeleteTrackAlias(ctx context.Context, id int32, alias string) error
	MergeTracks(ctx context.Context, fromId, toId int32) error
	SearchTracks(ctx context.Context, q string) ([]*models.Track, error)
	CountTracks(ctx context.Context, timeframe Timeframe) (int64, error)
	CountNewTracks(ctx context.Context, timeframe Timeframe) (int64, error)
	AddArtistsToAlbum(ctx context.Context, opts AddArtistsToAlbumOpts) error
}

type ListenStore interface {
	GetListensPaginated(ctx context.Context, opts GetItemsOpts) (*PaginatedResponse[*models.Listen], error)
	GetListenActivity(ctx context.Context, opts ListenActivityOpts) ([]ListenActivityItem, error)
	GetInterest(ctx context.Context, opts GetInterestOpts) ([]InterestBucket, error)
	SaveListen(ctx context.Context, opts SaveListenOpts) error
	DeleteListen(ctx context.Context, trackId int32, listenedAt time.Time) error
	// DeleteListensInRange deletes every listen of a track between the two
	// timestamps (both included) and reports how many rows it removed.
	DeleteListensInRange(ctx context.Context, trackID int32, from, to time.Time) (int64, error)
	CountListens(ctx context.Context, timeframe Timeframe) (int64, error)
	// ListenCountTotals compares the per-track counters with the listens table,
	// RepairListenCounts rewrites them. Both exist for the validation task.
	ListenCountTotals(ctx context.Context) (counted, total int64, err error)
	RepairListenCounts(ctx context.Context) (int64, error)
	CountTimeListened(ctx context.Context, timeframe Timeframe) (int64, error)
	GetFirstListenUnix(ctx context.Context) (int64, error)
	// GetListenYears returns the calendar years that contain listens, newest
	// first, using tz for the year boundaries.
	GetListenYears(ctx context.Context, tz *time.Location) ([]int, error)
}

type UserStore interface {
	GetUserBySession(ctx context.Context, sessionId uuid.UUID) (*models.User, error)
	GetUserByUsername(ctx context.Context, username string) (*models.User, error)
	GetUserByApiKey(ctx context.Context, key string) (*models.User, error)
	GetAdminUser(ctx context.Context) (*models.User, error)
	GetApiKeysByUserID(ctx context.Context, id int32) ([]models.ApiKey, error)
	// GetAllApiKeys lists the keys of every user, for the command line, where
	// there is no session to take a user from.
	GetAllApiKeys(ctx context.Context) ([]models.ApiKey, error)
	SaveUser(ctx context.Context, opts SaveUserOpts) (*models.User, error)
	SaveApiKey(ctx context.Context, opts SaveApiKeyOpts) (*models.ApiKey, error)
	SaveSession(ctx context.Context, userId int32, expiresAt time.Time, persistent bool) (*models.Session, error)
	UpdateUser(ctx context.Context, opts UpdateUserOpts) error
	UpdateApiKeyLabel(ctx context.Context, opts UpdateApiKeyLabelOpts) error
	RefreshSession(ctx context.Context, sessionId uuid.UUID, expiresAt time.Time) error
	DeleteSession(ctx context.Context, sessionId uuid.UUID) error
	// DeleteUserSessions removes all sessions of a user. The session with the
	// given id is kept when except is not uuid.Nil, so a password change does
	// not log the acting client out.
	DeleteUserSessions(ctx context.Context, userID int32, except uuid.UUID) error
	DeleteApiKey(ctx context.Context, id int32) error
	CountUsers(ctx context.Context) (int64, error)
}

type ImageStore interface {
	ImageHasAssociation(ctx context.Context, image uuid.UUID) (bool, error)
	GetImageSource(ctx context.Context, image uuid.UUID) (string, error)
	GetUserUploadedImageIDs(ctx context.Context) ([]uuid.UUID, error)
	// The two pairs below wipe the stored pictures of every artist or album and
	// report what was there, so a caller can delete the files from the cache.
	GetArtistImageIDs(ctx context.Context) ([]uuid.UUID, error)
	GetAlbumImageIDs(ctx context.Context) ([]uuid.UUID, error)
	ClearArtistImages(ctx context.Context) (int64, error)
	ClearAlbumImages(ctx context.Context) (int64, error)
}

type ExportStore interface {
	GetExportPage(ctx context.Context, opts GetExportPageOpts) ([]*ExportItem, error)
}

// DuplicateStore answers the names the duplicate report compares: entries that are
// spelled differently and may still be the same thing.
type DuplicateStore interface {
	DuplicateArtists(ctx context.Context) ([]DuplicateItem, error)
	DuplicateAlbums(ctx context.Context) ([]DuplicateItem, error)
	DuplicateTracks(ctx context.Context) ([]DuplicateItem, error)
}

// DuplicateItem is one entry of that report. All three of Artist, Group and Name
// belong to the key: the same title under another artist, or on another album, is
// another track. Group is the album for a track and empty otherwise, Artist is empty
// for an artist.
type DuplicateItem struct {
	ID      int32
	Name    string
	Artist  string
	Group   string
	HasMbz  bool
	Listens int64
	// VariousArtists marks a release that is a compilation. Its primary artist is
	// an artefact of how the release was built, not a name the reader would look
	// for, which is why find-duplicates can compare such a release by its title.
	VariousArtists bool
}

// OrphanStore reports the rows the cleanup after a merge or a delete is meant to
// remove. Nothing prunes them on its own, so they accumulate silently.
type OrphanStore interface {
	// OrphanCounts returns tracks without any artist, albums without any artist
	// link, albums without any track, artists without any track and tracks
	// without a listen.
	OrphanCounts(ctx context.Context) (Orphans, error)
	// OrphanRows lists the same rows with the little a reader needs to decide
	// what to do with them; check prints them with -verbose.
	OrphanRows(ctx context.Context) (OrphanRows, error)
}

// OrphanRows is that list, grouped the way the report counts.
type OrphanRows struct {
	TracksWithoutArtists []OrphanRow
	AlbumsWithoutArtists []OrphanRow
	AlbumsWithoutTracks  []OrphanRow
	ArtistsWithoutTracks []OrphanRow
	TracksWithoutListens []OrphanRow
}

// OrphanRow is one row behind a count: what it is called, where it belongs and the
// number that says what hangs on it.
type OrphanRow struct {
	ID   int32
	Name string
	// Group is the album of a track, empty for the other kinds.
	Group string
	// Count is the listens of a track, the tracks of a release, 0 for an artist.
	Count int64
}

// Orphans is what a check counts. The names are the ones the report prints.
type Orphans struct {
	TracksWithoutArtists int64
	AlbumsWithoutArtists int64
	// AlbumsWithoutTracks counts albums nothing was ever filed into: a scrobble
	// created one and its track ended up on another release, which is what a
	// submission that names one release and carries the recording of another
	// leaves behind.
	AlbumsWithoutTracks  int64
	ArtistsWithoutTracks int64
	TracksWithoutListens int64
}

// String returns the number of rows that are actually broken: a track without a
// listen is allowed, it is only waiting for one.
func (o Orphans) String() string {
	return fmt.Sprintf("%d", o.Broken())
}

// Broken is every count except the tracks that have no listen yet.
func (o Orphans) Broken() int64 {
	return o.TracksWithoutArtists + o.AlbumsWithoutArtists + o.AlbumsWithoutTracks + o.ArtistsWithoutTracks
}

// IgnoredArtistStore holds the artists whose scrobbles the server drops. The rules
// live in the database rather than in the configuration, so a command can write
// them: `delete-artist -ignore` makes one while it deletes the artist the rule is
// about.
type IgnoredArtistStore interface {
	// ListIgnoredArtists returns every rule, for the comparison a submission runs
	// and for the command that prints them.
	ListIgnoredArtists(ctx context.Context) ([]models.IgnoredArtist, error)
	// SaveIgnoredArtist stores a rule and returns it with its id. A rule that
	// already exists for the same artist is returned as it is.
	SaveIgnoredArtist(ctx context.Context, opts SaveIgnoredArtistOpts) (*models.IgnoredArtist, error)
	// DeleteIgnoredArtist removes one rule and returns it, so the command can
	// say what it removed. A nil rule means there was none with that id.
	DeleteIgnoredArtist(ctx context.Context, id int32) (*models.IgnoredArtist, error)
}

type DB interface {
	ArtistStore
	AlbumStore
	TrackStore
	ListenStore
	UserStore
	ImageStore
	ExportStore
	OrphanStore
	DuplicateStore
	IgnoredArtistStore
	Ping(ctx context.Context) error
	Close(ctx context.Context)
	PurgeAllData(ctx context.Context) error
}
