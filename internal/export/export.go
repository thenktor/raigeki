package export

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
)

type RaigekiExport struct {
	Version    string          `json:"version"`
	ExportedAt time.Time       `json:"exported_at"` // RFC3339
	User       string          `json:"user"`        // username
	Listens    []RaigekiListen `json:"listens"`
}
type RaigekiListen struct {
	ListenedAt time.Time       `json:"listened_at"`
	Client     string          `json:"client"`
	Track      RaigekiTrack    `json:"track"`
	Album      RaigekiAlbum    `json:"album"`
	Artists    []RaigekiArtist `json:"artists"`
}
type RaigekiTrack struct {
	MBID     *uuid.UUID `json:"mbid"`
	Duration int        `json:"duration"`
	// DurationSource says where Duration came from. Older exports do not contain
	// it; the importer treats a missing value as "unknown".
	DurationSource string         `json:"duration_source,omitempty"`
	Aliases        []models.Alias `json:"aliases"`
}
type RaigekiAlbum struct {
	ImageUrl string     `json:"image_url"`
	MBID     *uuid.UUID `json:"mbid"`
	// ReleaseGroupMBID groups the releases of an album. Older exports do not
	// contain it, the importer treats a missing value as unknown.
	ReleaseGroupMBID *uuid.UUID     `json:"release_group_mbid"`
	Aliases          []models.Alias `json:"aliases"`
	VariousArtists   bool           `json:"various_artists"`
}
type RaigekiArtist struct {
	ImageUrl  string         `json:"image_url"`
	MBID      *uuid.UUID     `json:"mbid"`
	IsPrimary bool           `json:"is_primary"`
	Aliases   []models.Alias `json:"aliases"`
}

func ExportData(ctx context.Context, user *models.User, store db.ExportStore, out io.Writer) error {
	lastTime := time.Unix(0, 0)
	lastTrackId := int32(0)
	pageSize := int32(1000)

	l := logger.FromContext(ctx)
	l.Info().Msg("ExportData: Generating Raigeki export file...")

	exportedAt := time.Now()
	// exportFile := path.Join(cfg.DBDir(), fmt.Sprintf("raigeki_export_%d.json", exportedAt.Unix()))
	// f, err := os.Create(exportFile)
	// if err != nil {
	// 	return fmt.Errorf("ExportData: %w", err)
	// }
	// defer f.Close()

	// Write the opening of the JSON manually
	_, err := fmt.Fprintf(out, "{\n  \"version\": \"1\",\n  \"exported_at\": \"%s\",\n  \"user\": \"%s\",\n  \"listens\": [\n", exportedAt.UTC().Format(time.RFC3339), user.Username)
	if err != nil {
		return fmt.Errorf("ExportData: %w", err)
	}

	first := true
	for {
		rows, err := store.GetExportPage(ctx, db.GetExportPageOpts{
			UserID:     user.ID,
			ListenedAt: lastTime,
			TrackID:    lastTrackId,
			Limit:      pageSize,
		})
		if err != nil {
			return fmt.Errorf("ExportData: %w", err)
		}
		if len(rows) == 0 {
			break
		}

		for _, r := range rows {
			// Adds a comma after each listen item
			if !first {
				_, _ = out.Write([]byte(",\n"))
			}
			first = false

			exported := convertToExportFormat(r)

			raw, err := json.MarshalIndent(exported, "    ", "  ")

			// needed to make the listen item start at the right indent level
			out.Write([]byte("    "))

			if err != nil {
				return fmt.Errorf("ExportData: marshal: %w", err)
			}
			_, _ = out.Write(raw)

			if r.TrackID > lastTrackId {
				lastTrackId = r.TrackID
			}
			if r.ListenedAt.After(lastTime) {
				lastTime = r.ListenedAt
			}
		}
	}

	// Write closing of the JSON array and object
	_, err = out.Write([]byte("\n  ]\n}\n"))
	if err != nil {
		return fmt.Errorf("ExportData: f.Write: %w", err)
	}

	l.Info().Msgf("Export successfully created")
	return nil
}

func convertToExportFormat(item *db.ExportItem) *RaigekiListen {
	var client string
	if item.Client != nil {
		client = *item.Client
	}
	ret := &RaigekiListen{
		ListenedAt: item.ListenedAt.UTC(),
		Track: RaigekiTrack{
			MBID:     item.TrackMbid,
			Duration: int(item.TrackDuration),
			// An export keeps the origin it recorded, so a round trip does not
			// turn a known source into an unknown one.
			DurationSource: item.TrackDurationSource,
			Aliases:        item.TrackAliases,
		},
		Client: client,
		Album: RaigekiAlbum{
			MBID:             item.ReleaseMbid,
			ReleaseGroupMBID: item.ReleaseGroupMbid,
			ImageUrl:         item.ReleaseImageSource,
			VariousArtists:   item.VariousArtists,
			Aliases:          item.ReleaseAliases,
		},
	}
	for i := range item.Artists {
		ret.Artists = append(ret.Artists, RaigekiArtist{
			IsPrimary: item.Artists[i].IsPrimary,
			MBID:      item.Artists[i].MbzID,
			Aliases:   item.Artists[i].Aliases,
			ImageUrl:  item.Artists[i].ImageSource,
		})
	}
	return ret
}
