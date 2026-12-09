package db

import (
	"time"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/models"
)

type InformationSource string

const (
	InformationSourceInferred     InformationSource = "Inferred"
	InformationSourceMusicBrainz  InformationSource = "MusicBrainz"
	InformationSourceUserProvided InformationSource = "User"
)

type ListenActivityItem struct {
	Start   time.Time `json:"start_time"`
	Listens int64     `json:"listens"`
}

type PaginatedResponse[T any] struct {
	Items        []T   `json:"items"`
	TotalCount   int64 `json:"total_record_count"`
	ItemsPerPage int32 `json:"items_per_page"`
	HasNextPage  bool  `json:"has_next_page"`
	CurrentPage  int32 `json:"current_page"`
}

type RankedItem[T any] struct {
	Item T     `json:"item"`
	Rank int64 `json:"rank"`
}

// AlbumMbzIDs is the MusicBrainz part of a release, used by the backfills that
// resolve missing metadata without loading whole albums.
type AlbumMbzIDs struct {
	ID           int32
	ReleaseMbzID uuid.UUID
}

type ExportItem struct {
	ListenedAt          time.Time
	UserID              int32
	Client              *string
	TrackID             int32
	TrackMbid           *uuid.UUID
	TrackDuration       int32
	TrackDurationSource string
	TrackAliases        []models.Alias
	ReleaseID           int32
	ReleaseMbid         *uuid.UUID
	ReleaseGroupMbid    *uuid.UUID
	ReleaseImage        *uuid.UUID
	ReleaseImageSource  string
	VariousArtists      bool
	ReleaseAliases      []models.Alias
	Artists             []models.ArtistWithFullAliases
}

type InterestBucket struct {
	BucketStart time.Time `json:"bucket_start"`
	BucketEnd   time.Time `json:"bucket_end"`
	ListenCount int64     `json:"listen_count"`
}
