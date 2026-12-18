package db

import (
	"time"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/models"
)

type GetAlbumOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	ArtistID      int32
	Title         string
	Titles        []string
	Image         uuid.UUID
}

type GetArtistOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	Name          string
	Image         uuid.UUID
}

type GetTrackOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	Title         string
	ReleaseID     int32
	ArtistIDs     []int32
}

type SaveTrackOpts struct {
	Title          string
	AlbumID        int32
	ArtistIDs      []int32
	RecordingMbzID uuid.UUID
	Duration       int32
	// DurationSource says where Duration came from, see models.Duration*.
	DurationSource string
}

type SaveAlbumOpts struct {
	Title         string
	MusicBrainzID uuid.UUID
	// ReleaseGroupMbzID groups all releases of an album. Optional, zero value
	// means unknown.
	ReleaseGroupMbzID uuid.UUID
	Type              string
	ArtistIDs         []int32
	VariousArtists    bool
	Image             uuid.UUID
	ImageSrc          string
	Aliases           []string
}

type SaveArtistOpts struct {
	Name          string
	MusicBrainzID uuid.UUID
	Aliases       []string
	Image         uuid.UUID
	ImageSrc      string
}

type UpdateApiKeyLabelOpts struct {
	UserID int32
	ID     int32
	Label  string
}

type SaveUserOpts struct {
	Username string
	Password string
	Role     models.UserRole
}

// MinAPIKeyLength is the minimum number of characters in a newly stored API key.
const MinAPIKeyLength = 32

type SaveApiKeyOpts struct {
	Key    string
	UserID int32
	Label  string
}

type SaveListenOpts struct {
	TrackID int32
	Time    time.Time
	UserID  int32
	Client  string
}

type UpdateTrackOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	Duration      int32
	// DurationSource says where Duration came from, see models.Duration*. It is
	// required whenever Duration is set, so the column never gets a value
	// without an origin.
	DurationSource string
	AddArtists     []int32
	RemoveArtists  []int32
}

type UpdateArtistOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	Image         uuid.UUID
	ImageSrc      string
	// ClearImage removes the stored image and its source. Takes precedence
	// unless Image is set as well.
	ClearImage bool
}

type UpdateAlbumOpts struct {
	ID            int32
	MusicBrainzID uuid.UUID
	// ReleaseGroupMbzID is stored only if the album does not have one yet:
	// releases of one group must not overwrite each other's value.
	ReleaseGroupMbzID uuid.UUID
	Image             uuid.UUID
	ImageSrc          string
	// ClearImage removes the stored image and its source. Takes precedence
	// unless Image is set as well.
	ClearImage           bool
	VariousArtistsUpdate bool
	VariousArtistsValue  bool
	// RemoveArtists takes album artists off the release and off every track of
	// it. Primary links are left alone: the caller refuses those before it gets
	// here.
	RemoveArtists []int32
}

type UpdateUserOpts struct {
	ID       int32
	Username string
	Password string
}

type AddArtistsToAlbumOpts struct {
	AlbumID   int32
	ArtistIDs []int32
}

type GetItemsOpts struct {
	Limit     int
	Page      int
	Timeframe Timeframe

	// Used only for getting top tracks
	ArtistID int
	AlbumID  int

	// Used for getting listens
	TrackID int
}

type ListenActivityOpts struct {
	Step     StepInterval
	Range    int
	Month    int
	Year     int
	Timezone *time.Location
	AlbumID  int32
	ArtistID int32
	TrackID  int32
}

type GetExportPageOpts struct {
	UserID     int32
	ListenedAt time.Time
	TrackID    int32
	Limit      int32
}

type SaveIgnoredArtistOpts struct {
	// Name is the spelling to match, as the reader entered it.
	Name string
	// Note says why the artist is ignored; optional.
	Note string
}
