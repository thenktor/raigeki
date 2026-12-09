package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/export"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/utils"
)

func ImportRaigekiFile(ctx context.Context, store importStore, filename string) error {
	l := logger.FromContext(ctx)
	l.Info().Msgf("Beginning Raigeki import on file: %s", filename)
	data := new(export.RaigekiExport)
	f, err := os.Open(path.Join(cfg.DBDir(), "import", filename))
	if err != nil {
		return fmt.Errorf("ImportRaigekiFile: os.Open: %w", err)
	}
	defer f.Close()
	err = json.NewDecoder(f).Decode(data)
	if err != nil {
		return fmt.Errorf("ImportRaigekiFile: Decode: %w", err)
	}

	if data.Version != "1" {
		return fmt.Errorf("ImportRaigekiFile: unupported version: %s", data.Version)
	}

	l.Info().Msgf("Beginning data import for user: %s", data.User)

	count := 0

	for i := range data.Listens {
		if !inImportTimeWindow(data.Listens[i].ListenedAt) {
			l.Debug().Msgf("Skipping import due to import time rules")
			continue
		}
		// use this for save/get mbid for all artist/album/track
		var mbid uuid.UUID

		artistIds := make([]int32, 0)
		for _, ia := range data.Listens[i].Artists {
			mbid = uuid.Nil
			if ia.MBID != nil {
				mbid = *ia.MBID
			}
			artist, err := store.GetArtist(ctx, db.GetArtistOpts{
				MusicBrainzID: mbid,
				Name:          getPrimaryAliasFromAliasSlice(ia.Aliases),
			})
			if errors.Is(err, db.ErrNotFound) {
				var imgid = uuid.Nil
				// not a perfect way to check if the image url is an actual source vs manual upload but
				// im like 99% sure it will work perfectly
				if strings.HasPrefix(ia.ImageUrl, "http") {
					imgid = uuid.New()
				}
				// save artist
				artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{
					Name:          getPrimaryAliasFromAliasSlice(ia.Aliases),
					Image:         imgid,
					ImageSrc:      ia.ImageUrl,
					MusicBrainzID: mbid,
					Aliases:       utils.FlattenAliases(ia.Aliases),
				})
				if err != nil {
					return fmt.Errorf("ImportRaigekiFile: %w", err)
				}
				artistIds = append(artistIds, artist.ID)
			} else if err != nil {
				return fmt.Errorf("ImportRaigekiFile: %w", err)
			} else {
				artistIds = append(artistIds, artist.ID)
			}
		}
		// call associate album
		albumId := int32(0)
		mbid = uuid.Nil
		if data.Listens[i].Album.MBID != nil {
			mbid = *data.Listens[i].Album.MBID
		}
		var rgMbid uuid.UUID
		if data.Listens[i].Album.ReleaseGroupMBID != nil {
			rgMbid = *data.Listens[i].Album.ReleaseGroupMBID
		}
		album, err := store.GetAlbum(ctx, db.GetAlbumOpts{
			MusicBrainzID: mbid,
			Title:         getPrimaryAliasFromAliasSlice(data.Listens[i].Album.Aliases),
			ArtistID:      artistIds[0],
		})
		if errors.Is(err, db.ErrNotFound) {
			var imgid = uuid.Nil
			// not a perfect way to check if the image url is an actual source vs manual upload but
			// im like 99% sure it will work perfectly
			if strings.HasPrefix(data.Listens[i].Album.ImageUrl, "http") {
				imgid = uuid.New()
			}
			// save album
			album, err = store.SaveAlbum(ctx, db.SaveAlbumOpts{
				Title:             getPrimaryAliasFromAliasSlice(data.Listens[i].Album.Aliases),
				Image:             imgid,
				ImageSrc:          data.Listens[i].Album.ImageUrl,
				MusicBrainzID:     mbid,
				ReleaseGroupMbzID: rgMbid,
				Aliases:           utils.FlattenAliases(data.Listens[i].Album.Aliases),
				ArtistIDs:         artistIds,
				VariousArtists:    data.Listens[i].Album.VariousArtists,
			})
			if err != nil {
				return fmt.Errorf("ImportRaigekiFile: %w", err)
			}
			albumId = album.ID
		} else if err != nil {
			return fmt.Errorf("ImportRaigekiFile: %w", err)
		} else {
			albumId = album.ID
			// the album exists already, but the export may know the release
			// group that the stored row is still missing
			if rgMbid != uuid.Nil && album.ReleaseGroupMbzID == nil {
				if err := store.UpdateAlbum(ctx, db.UpdateAlbumOpts{
					ID:                albumId,
					ReleaseGroupMbzID: rgMbid,
				}); err != nil {
					l.Err(err).Msg("ImportRaigekiFile: failed to store the release group")
				}
			}
		}

		// call associate track
		mbid = uuid.Nil
		if data.Listens[i].Track.MBID != nil {
			mbid = *data.Listens[i].Track.MBID
		}
		track, err := store.GetTrack(ctx, db.GetTrackOpts{
			MusicBrainzID: mbid,
			Title:         getPrimaryAliasFromAliasSlice(data.Listens[i].Track.Aliases),
			ReleaseID:     albumId,
			ArtistIDs:     artistIds,
		})
		if errors.Is(err, db.ErrNotFound) {
			// save track
			track, err = store.SaveTrack(ctx, db.SaveTrackOpts{
				Title:          getPrimaryAliasFromAliasSlice(data.Listens[i].Track.Aliases),
				RecordingMbzID: mbid,
				Duration:       int32(data.Listens[i].Track.Duration),
				// The export names the source when it knows it; older files do
				// not, and then the value is the best we have.
				DurationSource: durationSourceOrImport(data.Listens[i].Track.DurationSource),
				ArtistIDs:      artistIds,
				AlbumID:        albumId,
			})
			if err != nil {
				return fmt.Errorf("ImportRaigekiFile: %w", err)
			}
			// save track aliases
			err = store.SaveTrackAliases(ctx, track.ID, utils.FlattenAliases(data.Listens[i].Track.Aliases), "Import")
			if err != nil {
				return fmt.Errorf("ImportRaigekiFile: %w", err)
			}
		} else if err != nil {
			return fmt.Errorf("ImportRaigekiFile: %w", err)
		}

		// save listen
		err = store.SaveListen(ctx, db.SaveListenOpts{
			TrackID: track.ID,
			Time:    data.Listens[i].ListenedAt,
			Client:  data.Listens[i].Client,
			UserID:  1,
		})
		if err != nil {
			return fmt.Errorf("ImportRaigekiFile: %w", err)
		}

		l.Info().Msgf("ImportRaigekiFile: Imported listen for track %s", track.Title)
		count++
	}

	return finishImport(ctx, filename, count)
}
func getPrimaryAliasFromAliasSlice(aliases []models.Alias) string {
	for _, a := range aliases {
		if a.Primary {
			return a.Alias
		}
	}
	return ""
}

// durationSourceOrImport keeps the source an export recorded. Older exports do not
// have one, and then the number is all we know.
func durationSourceOrImport(source string) string {
	if source == "" {
		return models.DurationImport
	}
	return source
}
