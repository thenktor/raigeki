package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/export"
	"github.com/thenktor/raigeki/internal/mbz"
)

// An export has to carry the release group of an album, otherwise an import into
// a fresh instance loses it and the cover lookup cannot fall back to it.
func TestExportIncludesReleaseGroup(t *testing.T) {
	store := newTestDB()
	ctx := context.Background()

	releaseGroupMbzID := uuid.MustParse("00000000-0000-0000-0000-000000000011")

	// no MusicBrainz lookups here: the group comes from the client, the release
	// ID may stay unknown
	require.NoError(t, catalog.SubmitListen(ctx, store, catalog.SubmitListenOpts{
		MbzCaller:         &mbz.MbzErrorCaller{},
		ArtistNames:       []string{"ATARASHII GAKKO!"},
		Artist:            "ATARASHII GAKKO!",
		TrackTitle:        "Tokyo Calling",
		ReleaseTitle:      "AG! Calling",
		ReleaseGroupMbzID: releaseGroupMbzID,
		Time:              time.Now().Add(-time.Hour),
		UserID:            1,
	}))

	user, err := store.GetUserByUsername(ctx, "test")
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, export.ExportData(ctx, user, store, &buf))

	var out export.RaigekiExport
	require.NoError(t, json.Unmarshal(buf.Bytes(), &out))
	require.Len(t, out.Listens, 1)
	require.NotNil(t, out.Listens[0].Album.ReleaseGroupMBID)
	assert.Equal(t, releaseGroupMbzID, *out.Listens[0].Album.ReleaseGroupMBID)
}
