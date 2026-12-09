package catalog

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/mbz"
	"github.com/thenktor/raigeki/internal/models"
)

type AssociateTrackOpts struct {
	// SkipMbzTitleLookup skips the MusicBrainz lookup that resolves the
	// canonical recording title. Set when the release was just created.
	SkipMbzTitleLookup bool
	// TrackTitleAliases are alternative titles provided by the client. They are
	// matched against the database before MusicBrainz is asked for the title.
	TrackTitleAliases []string
	ArtistIDs         []int32
	AlbumID           int32
	TrackMbzID        uuid.UUID
	TrackName         string
	Duration          int32
	// DurationSource where Duration came from, see models.Duration*.
	DurationSource string
	Mbzc           mbz.MusicBrainzCaller
}

func AssociateTrack(ctx context.Context, d db.TrackStore, opts AssociateTrackOpts) (*models.Track, error) {
	l := logger.FromContext(ctx)
	if opts.TrackName == "" {
		return nil, errors.New("AssociateTrack: missing required parameter 'opts.TrackName'")
	}
	if len(opts.ArtistIDs) < 1 {
		return nil, errors.New("AssociateTrack: at least one artist id must be specified")
	}
	if opts.AlbumID == 0 {
		return nil, errors.New("AssociateTrack: release group id must be specified")
	}
	// first, try to match track Mbz ID
	if opts.TrackMbzID != uuid.Nil {
		l.Debug().Msgf("Associating track '%s' by MusicBrainz recording ID", opts.TrackName)
		return matchTrackByMbzID(ctx, d, opts)
	} else {
		l.Debug().Msgf("Associating track '%s' by title and artist", opts.TrackName)
		return matchTrackByTrackInfo(ctx, d, opts)
	}
}

// If no match is found, will call matchTrackByTitleAndArtist and associate the Mbz ID with the result
func matchTrackByMbzID(ctx context.Context, d db.TrackStore, opts AssociateTrackOpts) (*models.Track, error) {
	l := logger.FromContext(ctx)
	track, err := d.GetTrack(ctx, db.GetTrackOpts{
		MusicBrainzID: opts.TrackMbzID,
	})
	if err == nil {
		l.Debug().Msgf("Found track '%s' by MusicBrainz ID", track.Title)
		return track, nil
	} else if !errors.Is(err, db.ErrNotFound) {
		return nil, fmt.Errorf("matchTrackByMbzID: %w", err)
	} else {
		l.Debug().Msgf("Track '%s' could not be found by MusicBrainz ID", opts.TrackName)
		track, err := matchTrackByTrackInfo(ctx, d, opts)
		if err != nil {
			return nil, fmt.Errorf("matchTrackByMbzID: %w", err)
		}
		l.Debug().Msgf("Updating track '%s' with MusicBrainz ID %s", opts.TrackName, opts.TrackMbzID)
		if track.MbzID == nil || *track.MbzID == uuid.Nil {
			err := d.UpdateTrack(ctx, db.UpdateTrackOpts{
				ID:            track.ID,
				MusicBrainzID: opts.TrackMbzID,
			})
			if err != nil {
				l.Err(err).Msg("matchArtistsByMBIDMappings: failed to update track with MusicBrainz ID")
				return nil, fmt.Errorf("matchArtistsByMBIDMappings: %w", err)
			}
			l.Debug().Msgf("Updated track '%s' with MusicBrainz ID", track.Title)
		} else if *track.MbzID != opts.TrackMbzID {
			l.Warn().Msgf("Track '%s' already has MusicBrainz ID %s, keeping it instead of %s", track.Title, track.MbzID, opts.TrackMbzID)
		}
		track.MbzID = &opts.TrackMbzID
		return track, nil
	}
}

func matchTrackByTrackInfo(ctx context.Context, d db.TrackStore, opts AssociateTrackOpts) (*models.Track, error) {
	l := logger.FromContext(ctx)
	// try provided track title
	track, err := d.GetTrack(ctx, db.GetTrackOpts{
		Title:     opts.TrackName,
		ReleaseID: opts.AlbumID,
		ArtistIDs: opts.ArtistIDs,
	})
	if err == nil {
		l.Debug().Msgf("Track '%s' found by title, release and artist match", track.Title)
		return track, nil
	} else if !errors.Is(err, db.ErrNotFound) {
		return nil, fmt.Errorf("matchTrackByTrackInfo: %w", err)
	} else {
		// Titles the client already knows are free; only fall back to a
		// MusicBrainz lookup when they do not resolve the track either.
		aliases := opts.TrackTitleAliases
		if len(aliases) == 0 && opts.TrackMbzID != uuid.Nil && !opts.SkipMbzTitleLookup {
			if mbzTrack, err := opts.Mbzc.GetTrack(ctx, opts.TrackMbzID); err == nil {
				aliases = []string{mbzTrack.Title}
			}
		}
		for _, title := range aliases {
			if title == "" || title == opts.TrackName {
				continue
			}
			track, err := d.GetTrack(ctx, db.GetTrackOpts{
				Title:     title,
				ReleaseID: opts.AlbumID,
				ArtistIDs: opts.ArtistIDs,
			})
			if err != nil {
				continue
			}
			if track.MbzID == nil || *track.MbzID == uuid.Nil || *track.MbzID == opts.TrackMbzID {
				l.Debug().Msgf("Track '%s' found by alternative title '%s'", opts.TrackName, title)
				return track, nil
			}
		}
		l.Debug().Msgf("Track '%s' could not be found by title and artist match", opts.TrackName)
		t, err := d.SaveTrack(ctx, db.SaveTrackOpts{
			RecordingMbzID: opts.TrackMbzID,
			AlbumID:        opts.AlbumID,
			Title:          opts.TrackName,
			ArtistIDs:      opts.ArtistIDs,
			Duration:       opts.Duration,
			DurationSource: opts.DurationSource,
		})
		if err != nil {
			return nil, fmt.Errorf("matchTrackByTrackInfo: %w", err)
		}
		if opts.TrackMbzID == uuid.Nil {
			l.Info().Msgf("Created track '%s' with title and artist", opts.TrackName)
		} else {
			l.Info().Msgf("Created track '%s' with MusicBrainz Recording ID", opts.TrackName)
		}
		return t, nil
	}
}
