package importer

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/engine/handlers"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/models"
)

func ImportListenBrainzExport(ctx context.Context, store importStore, mbzc mbz.MusicBrainzCaller, filename string) error {
	l := logger.FromContext(ctx)

	r, err := zip.OpenReader(path.Join(path.Join(cfg.DBDir(), "import", filename)))
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {

		if f.FileInfo().IsDir() {
			l.Debug().Msgf("File %s is dir, skipping...", f.Name)
			continue
		}

		if strings.HasPrefix(f.Name, "listens/") && strings.HasSuffix(f.Name, ".jsonl") {
			l.Info().Msgf("Found: %s\n", f.Name)

			rc, err := f.Open()
			if err != nil {
				l.Err(err).Msgf("Failed to open %s\n", f.Name)
				continue
			}

			err = ImportListenBrainzFile(ctx, store, mbzc, rc, f.Name)
			if err != nil {
				l.Err(err).Msgf("Failed to import listens from file: %s", f.Name)
			}

			rc.Close()
		}
	}
	return finishImport(ctx, filename, 0)
}

func ImportListenBrainzFile(ctx context.Context, store importStore, mbzc mbz.MusicBrainzCaller, r io.Reader, filename string) error {
	l := logger.FromContext(ctx)
	l.Info().Msgf("Beginning ListenBrainz import on file: %s", filename)

	scanner := bufio.NewScanner(r)

	var throttleFunc = func() {}
	if ms := cfg.ThrottleImportMs(); ms > 0 {
		throttleFunc = func() {
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}
	}
	count := 0
	for scanner.Scan() {
		line := scanner.Bytes()
		payload := new(handlers.LbzSubmitListenPayload)
		err := json.Unmarshal(line, payload)
		if err != nil {
			l.Err(err).Msg("Error unmarshaling JSON")
			continue
		}
		ts := time.Unix(int64(payload.ListenedAt), 0)
		if !inImportTimeWindow(ts) {
			l.Debug().Msgf("Skipping import due to import time rules")
			continue
		}
		artistMbzIDs := handlers.ArtistMbzIDsFromTrackMeta(payload.TrackMeta)
		rgMbzID, err := uuid.Parse(payload.TrackMeta.AdditionalInfo.ReleaseGroupMBID)
		if err != nil {
			rgMbzID = uuid.Nil
		}
		releaseMbzID, err := uuid.Parse(payload.TrackMeta.AdditionalInfo.ReleaseMBID)
		if err != nil {
			releaseMbzID, err = uuid.Parse(payload.TrackMeta.MBIDMapping.ReleaseMBID)
			if err != nil {
				releaseMbzID = uuid.Nil
			}
		}
		recordingMbzID, err := uuid.Parse(payload.TrackMeta.AdditionalInfo.RecordingMBID)
		if err != nil {
			recordingMbzID, err = uuid.Parse(payload.TrackMeta.MBIDMapping.RecordingMBID)
			if err != nil {
				recordingMbzID = uuid.Nil
			}
		}

		var client string
		if payload.TrackMeta.AdditionalInfo.MediaPlayer != "" {
			client = payload.TrackMeta.AdditionalInfo.MediaPlayer
		} else if payload.TrackMeta.AdditionalInfo.SubmissionClient != "" {
			client = payload.TrackMeta.AdditionalInfo.SubmissionClient
		}

		duration := handlers.DurationSeconds(payload.TrackMeta.AdditionalInfo)

		var artistMbidMap []catalog.ArtistMbidMap
		for _, a := range payload.TrackMeta.MBIDMapping.Artists {
			if a.ArtistMBID == "" || a.ArtistName == "" {
				continue
			}
			mbid, err := uuid.Parse(a.ArtistMBID)
			if err != nil {
				l.Err(err).Msgf("LbzSubmitListenHandler: Failed to parse UUID for artist '%s'", a.ArtistName)
			}
			artistMbidMap = append(artistMbidMap, catalog.ArtistMbidMap{Artist: a.ArtistName, Mbid: mbid})
		}

		opts := catalog.SubmitListenOpts{
			MbzCaller:          mbzc,
			ArtistNames:        payload.TrackMeta.AdditionalInfo.ArtistNames,
			Artist:             payload.TrackMeta.ArtistName,
			ArtistMbzIDs:       artistMbzIDs,
			TrackTitle:         payload.TrackMeta.TrackName,
			TrackTitleAliases:  handlers.TrackTitleAliasesFromTrackMeta(payload.TrackMeta),
			RecordingMbzID:     recordingMbzID,
			ReleaseTitle:       payload.TrackMeta.ReleaseName,
			ReleaseMbzID:       releaseMbzID,
			ReleaseGroupMbzID:  rgMbzID,
			ArtistMbidMappings: artistMbidMap,
			Duration:           duration,
			DurationSource:     models.DurationImport,
			Time:               ts,
			UserID:             1,
			Client:             client,
			SkipCacheImage:     !cfg.FetchImagesDuringImport(),
			SkipDurationLookup: true,
		}
		err = catalog.SubmitListen(ctx, store, opts)
		if err != nil {
			l.Err(err).Msg("Failed to import LastFM playback item")
			return fmt.Errorf("ImportListenBrainzFile: %w", err)
		}
		count++
		throttleFunc()
	}
	l.Info().Msgf("Finished importing %s; imported %d items", filename, count)
	return nil
}
