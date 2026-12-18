package engine

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/models"
)

// seedListens fills an empty database with one artist, album, track and two
// listens, so a purge has something to delete.
func seedListens(t *testing.T, store db.DB) {
	t.Helper()
	ctx := context.Background()

	user, err := store.SaveUser(ctx, db.SaveUserOpts{Username: "test", Password: "hunter2hunter2"})
	require.NoError(t, err)
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Test Artist"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Test Album", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Test Track", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)
	for i := range 2 {
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{
			TrackID: track.ID,
			UserID:  user.ID,
			Client:  "test",
			Time:    time.Now().Add(-time.Duration(i) * time.Hour),
		}))
	}
}

// listenCount counts everything, the same way the purge does.
func listenCount(t *testing.T, store db.DB) int64 {
	t.Helper()
	n, err := store.CountListens(context.Background(), db.Timeframe{FromUnix: 1, ToUnix: time.Now().Unix()})
	require.NoError(t, err)
	return n
}

func TestPurgeDataNeedsTheWord(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answer  string
		force   bool
		purged  bool
		wantErr bool
	}{
		{name: "purge", answer: "PURGE\n", purged: true},
		{name: "purge without newline", answer: "PURGE", purged: true},
		{name: "force skips the question", answer: "", force: true, purged: true},
		{name: "no", answer: "no\n", wantErr: true},
		{name: "lower case", answer: "purge\n", wantErr: true},
		{name: "empty input", answer: "", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := sqlite.NewInMemory()
			require.NoError(t, err)
			seedListens(t, store)
			require.EqualValues(t, 2, listenCount(t, store))

			var out bytes.Buffer
			l := zerolog.Nop()
			err = purgeData(context.Background(), &l, store, &out, strings.NewReader(tc.answer), tc.force)

			if tc.wantErr {
				require.Error(t, err)
				assert.EqualValues(t, 2, listenCount(t, store), "nothing may be deleted")
				return
			}
			require.NoError(t, err)
			assert.EqualValues(t, 0, listenCount(t, store))
			if tc.force {
				assert.Empty(t, out.String(), "force asks nothing")
			} else {
				assert.Contains(t, out.String(), "This deletes 2 listens")
			}
		})
	}
}

// The question is the last chance to stop: it names how much is about to go.
func TestPurgeQuestionNamesTheAmount(t *testing.T) {
	var out bytes.Buffer
	question := "This deletes 18888 listens and with them every track, album and artist."
	ok, err := confirmed(&out, strings.NewReader("PURGE\n"), false, question, "PURGE")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Contains(t, out.String(), "This deletes 18888 listens and with them every track, album and artist.")
	assert.Contains(t, out.String(), "Type PURGE to continue:")
}

// An empty database is not an error, it is just nothing to do.
func TestPurgeEmptyDatabase(t *testing.T) {
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	var out bytes.Buffer
	l := zerolog.Nop()
	require.NoError(t, purgeData(context.Background(), &l, store, &out, strings.NewReader(""), false))
	assert.Empty(t, out.String(), "no question when there is nothing to delete")
}

// seedImages gives one artist and one album a stored picture.
func seedImages(t *testing.T, store db.DB) (artistID, albumID int32) {
	t.Helper()
	ctx := context.Background()

	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Test Artist"})
	require.NoError(t, err)
	album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Test Album", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)

	artistImage := uuid.MustParse("77777777-7777-7777-7777-777777777777")
	require.NoError(t, store.UpdateArtist(ctx, db.UpdateArtistOpts{ID: artist.ID, Image: artistImage, ImageSrc: "Test"}))
	albumImage := uuid.MustParse("88888888-8888-8888-8888-888888888888")
	require.NoError(t, store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: album.ID, Image: albumImage, ImageSrc: "Test"}))
	return artist.ID, album.ID
}

// hasImage reports whether the image list points at a real file. BuildImageList
// renders the nil UUID for an entity without a picture.
func hasImage(list models.ImageList) bool {
	return !strings.HasPrefix(list.Large, "/image/00000000-0000-0000-0000-000000000000/")
}

// The image purge forgets the pictures in the database and deletes the files in
// the cache — with a question, or without one when forced.
func TestPurgeImages(t *testing.T) {
	for _, tc := range []struct {
		name       string
		set        imageSet
		answer     string
		force      bool
		wantErr    bool
		wantArtist bool // artist image still there afterwards?
		wantAlbum  bool
	}{
		{name: "artists confirmed", set: artistImageSet, answer: "PURGE\n", wantAlbum: true},
		{name: "albums confirmed", set: albumImageSet, answer: "PURGE\n", wantArtist: true},
		{name: "artists forced", set: artistImageSet, force: true, wantAlbum: true},
		{name: "artists refused", set: artistImageSet, answer: "no\n", wantErr: true, wantArtist: true, wantAlbum: true},
		{name: "artists not confirmed", set: artistImageSet, answer: "", wantErr: true, wantArtist: true, wantAlbum: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store, err := sqlite.NewInMemory()
			require.NoError(t, err)
			artistID, albumID := seedImages(t, store)

			var removed []uuid.UUID
			var out bytes.Buffer
			l := zerolog.Nop()
			err = purgeImageSet(ctx, &l, store, &out, strings.NewReader(tc.answer), tc.force, tc.set,
				func(id uuid.UUID) error {
					removed = append(removed, id)
					return nil
				})

			if tc.wantErr {
				require.Error(t, err)
				assert.Empty(t, removed, "nothing may be removed from the cache")
			} else {
				require.NoError(t, err)
				assert.Len(t, removed, 1, "exactly one cache file per purged image")
				if tc.force {
					assert.Empty(t, out.String(), "force asks nothing")
				} else {
					assert.Contains(t, out.String(), "Type PURGE to continue:")
				}
			}

			artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: artistID})
			require.NoError(t, err)
			album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: albumID})
			require.NoError(t, err)
			assert.Equal(t, tc.wantArtist, hasImage(artist.Image), "artist image")
			assert.Equal(t, tc.wantAlbum, hasImage(album.Image), "album image")
		})
	}
}

// Nothing to purge is not a question and not an error.
func TestPurgeImagesWithoutImages(t *testing.T) {
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)

	var out bytes.Buffer
	l := zerolog.Nop()
	require.NoError(t, purgeImageSet(context.Background(), &l, store, &out, strings.NewReader(""), false,
		artistImageSet, func(uuid.UUID) error { return nil }))
	assert.Empty(t, out.String())
}

// The delete commands look the item up, name it together with what goes with it,
// and only delete after the word — or with -force.
func TestDeleteItem(t *testing.T) {
	for _, tc := range []struct {
		name    string
		set     deleteSet
		id      int32
		answer  string
		force   bool
		wantErr bool
	}{
		{name: "artist forced", set: artistDeleteSet, id: 1, force: true},
		{name: "album forced", set: albumDeleteSet, id: 1, force: true},
		{name: "track forced", set: trackDeleteSet, id: 1, force: true},
		{name: "artist confirmed", set: artistDeleteSet, id: 1, answer: "DELETE\n"},
		{name: "artist refused", set: artistDeleteSet, id: 1, answer: "no\n", wantErr: true},
		{name: "purge is not the word for a delete", set: artistDeleteSet, id: 1, answer: "PURGE\n", wantErr: true},
		{name: "artist not confirmed", set: artistDeleteSet, id: 1, wantErr: true},
		{name: "unknown id", set: artistDeleteSet, id: 99, force: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store, err := sqlite.NewInMemory()
			require.NoError(t, err)
			seedListens(t, store)

			var out bytes.Buffer
			l := zerolog.Nop()
			err = deleteData(ctx, &l, store, &out, strings.NewReader(tc.answer), tc.force, tc.id, false, tc.set)

			if tc.wantErr {
				require.Error(t, err)
				assert.EqualValues(t, 2, listenCount(t, store), "nothing may be deleted")
				return
			}
			require.NoError(t, err)
			assert.EqualValues(t, 0, listenCount(t, store))
			if !tc.force {
				assert.Contains(t, out.String(), `"Test`, "the question names the item")
				assert.Contains(t, out.String(), "Type DELETE to continue:")
			}
		})
	}
}

// A merge names both items, refuses to merge an item into itself, and only
// moves data after the word.
func TestMergeItem(t *testing.T) {
	newStore := func(t *testing.T) (db.DB, int32, int32) {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		seedListens(t, store)
		// a second artist with its own track and listen, to merge into the first
		other, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Other Artist"})
		require.NoError(t, err)
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Other Album", ArtistIDs: []int32{other.ID}})
		require.NoError(t, err)
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Other Track", AlbumID: album.ID, ArtistIDs: []int32{other.ID}})
		require.NoError(t, err)
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{TrackID: track.ID, UserID: 1, Time: time.Now()}))
		return store, 1, other.ID
	}

	t.Run("merged", func(t *testing.T) {
		ctx := context.Background()
		store, to, from := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.NoError(t, mergeData(ctx, &l, store, &out, strings.NewReader("MERGE\n"), to, from, false, false, artistMergeSet))
		assert.Contains(t, out.String(), `This merges the artist "Other Artist"`)
		assert.Contains(t, out.String(), "Type MERGE to continue:")

		_, err := store.GetArtist(ctx, db.GetArtistOpts{ID: from})
		require.Error(t, err, "the merged-in artist is gone")
		assert.EqualValues(t, 3, listenCount(t, store), "the listens moved over")
	})

	t.Run("refused", func(t *testing.T) {
		ctx := context.Background()
		store, to, from := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.Error(t, mergeData(ctx, &l, store, &out, strings.NewReader("no\n"), to, from, false, false, artistMergeSet))
		_, err := store.GetArtist(ctx, db.GetArtistOpts{ID: from})
		require.NoError(t, err, "nothing happened")
		assert.EqualValues(t, 3, listenCount(t, store))
	})

	t.Run("into itself", func(t *testing.T) {
		ctx := context.Background()
		store, to, _ := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := mergeData(ctx, &l, store, &out, strings.NewReader("MERGE\n"), to, to, false, false, artistMergeSet)
		require.Error(t, err)
		_, getErr := store.GetArtist(ctx, db.GetArtistOpts{ID: to})
		require.NoError(t, getErr, "the artist is still there")
	})

	t.Run("unknown source", func(t *testing.T) {
		ctx := context.Background()
		store, to, _ := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := mergeData(ctx, &l, store, &out, strings.NewReader("MERGE\n"), to, 999, false, false, artistMergeSet)
		require.ErrorContains(t, err, "no artist with id 999")
	})
}

// Deleting an alias names the owner and the alias, refuses the display name and
// an alias that is not there.
func TestDeleteAliasData(t *testing.T) {
	newStore := func(t *testing.T) db.DB {
		t.Helper()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		seedListens(t, store)
		require.NoError(t, store.SaveArtistAliases(context.Background(), 1, []string{"Alt Name"}, "MusicBrainz"))
		return store
	}

	t.Run("deleted", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.NoError(t, deleteAliasData(ctx, &l, store, &out, strings.NewReader("DELETE\n"), 1, "Alt Name", false, aliasSets["artist"]))
		assert.Contains(t, out.String(), `This deletes the alias "Alt Name" of the artist "Test Artist".`)
		assert.Contains(t, out.String(), "Type DELETE to continue:")

		aliases, err := store.GetAllArtistAliases(ctx, 1)
		require.NoError(t, err)
		assert.Len(t, aliases, 1, "only the canonical alias is left")
	})

	t.Run("refused", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.Error(t, deleteAliasData(ctx, &l, store, &out, strings.NewReader("no\n"), 1, "Alt Name", false, aliasSets["artist"]))
		aliases, err := store.GetAllArtistAliases(ctx, 1)
		require.NoError(t, err)
		assert.Len(t, aliases, 2)
	})

	t.Run("display name", func(t *testing.T) {
		store := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := deleteAliasData(context.Background(), &l, store, &out, strings.NewReader("DELETE\n"), 1, "Test Artist", true, aliasSets["artist"])
		require.ErrorContains(t, err, "is the display name")
	})

	t.Run("unknown alias", func(t *testing.T) {
		store := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := deleteAliasData(context.Background(), &l, store, &out, strings.NewReader("DELETE\n"), 1, "Alt name", true, aliasSets["artist"])
		require.ErrorContains(t, err, `has no alias "Alt name"`)
	})
}

// Taking an artist off a track refuses the primary one and an artist that is not
// on the track, and it does what it says after the word.
func TestRemoveTrackArtistData(t *testing.T) {
	// A duet: artist 1 is the primary one, the guest is the one that can go.
	newStore := func(t *testing.T) (db.DB, int32, int32, int32) {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		seedListens(t, store)
		guest, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Guest"})
		require.NoError(t, err)
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{
			Title:     "Duet",
			AlbumID:   1,
			ArtistIDs: []int32{1, guest.ID},
		})
		require.NoError(t, err)
		// A track without listens is removed by the cleanup that runs after the
		// change, so the track under test needs one.
		user, err := store.GetUserByUsername(ctx, "test")
		require.NoError(t, err)
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{
			TrackID: track.ID, UserID: user.ID, Time: time.Now(),
		}))
		return store, track.ID, 1, guest.ID
	}

	t.Run("removed", func(t *testing.T) {
		ctx := context.Background()
		store, trackID, primary, guest := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.NoError(t, removeTrackArtistData(ctx, &l, store, &out, strings.NewReader("DELETE\n"), trackID, guest, false))
		assert.Contains(t, out.String(), `This removes the artist "Guest" from the track "Duet".`)
		assert.Contains(t, out.String(), "Type DELETE to continue:")

		artists, err := store.GetArtistsForTrack(ctx, trackID)
		require.NoError(t, err)
		require.Len(t, artists, 1)
		assert.EqualValues(t, primary, artists[0].ID)
	})

	t.Run("primary", func(t *testing.T) {
		store, trackID, primary, _ := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := removeTrackArtistData(context.Background(), &l, store, &out, strings.NewReader("DELETE\n"), trackID, primary, true)
		require.ErrorContains(t, err, "is the primary artist")
	})

	t.Run("not on the track", func(t *testing.T) {
		store, trackID, _, _ := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := removeTrackArtistData(context.Background(), &l, store, &out, strings.NewReader("DELETE\n"), trackID, 424242, true)
		require.ErrorContains(t, err, "no artist with id 424242")
	})

	t.Run("refused", func(t *testing.T) {
		ctx := context.Background()
		store, trackID, _, guest := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.Error(t, removeTrackArtistData(ctx, &l, store, &out, strings.NewReader("no\n"), trackID, guest, false))
		artists, err := store.GetArtistsForTrack(ctx, trackID)
		require.NoError(t, err)
		assert.Len(t, artists, 2)
	})
}

// A listen is identified by track and timestamp: an unknown one is an error, and
// the delete only happens after the word.
func TestDeleteListenData(t *testing.T) {
	newStore := func(t *testing.T) (db.DB, int32, int64) {
		t.Helper()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		seedListens(t, store)
		// seedListens writes two listens an hour apart for track 1
		all := db.Timeframe{FromUnix: 1, ToUnix: time.Now().Unix()}
		res, err := store.GetListensPaginated(context.Background(), db.GetItemsOpts{Page: 1, Limit: 1, Timeframe: all})
		require.NoError(t, err)
		require.NotNil(t, res)
		require.NotEmpty(t, res.Items)
		return store, 1, res.Items[0].Time.Unix()
	}

	t.Run("deleted", func(t *testing.T) {
		ctx := context.Background()
		store, trackID, unix := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.EqualValues(t, 2, listenCount(t, store))
		require.NoError(t, deleteListenData(ctx, &l, store, &out, strings.NewReader("DELETE\n"), trackID, unix, false))
		assert.Contains(t, out.String(), `This deletes the listen of the track "Test Track" at`)
		assert.Contains(t, out.String(), "Type DELETE to continue:")
		assert.EqualValues(t, 1, listenCount(t, store))
	})

	t.Run("refused", func(t *testing.T) {
		ctx := context.Background()
		store, trackID, unix := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.Error(t, deleteListenData(ctx, &l, store, &out, strings.NewReader("no\n"), trackID, unix, false))
		assert.EqualValues(t, 2, listenCount(t, store))
	})

	t.Run("no such listen", func(t *testing.T) {
		store, trackID, _ := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := deleteListenData(context.Background(), &l, store, &out, strings.NewReader("DELETE\n"), trackID, 1234567890, true)
		require.ErrorContains(t, err, "has no listen at")
	})

	t.Run("unknown track", func(t *testing.T) {
		store, _, unix := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := deleteListenData(context.Background(), &l, store, &out, strings.NewReader("DELETE\n"), 999, unix, true)
		require.ErrorContains(t, err, "no track with id 999")
	})
}

// A range delete counts what it is about to remove, deletes only inside the
// bounds, and refuses an empty or reversed range.
func TestDeleteListensInRangeData(t *testing.T) {
	// seedListens writes two listens for track 1: now and an hour before.
	newStore := func(t *testing.T) (db.DB, int32, time.Time, time.Time) {
		t.Helper()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		seedListens(t, store)
		now := time.Now()
		return store, 1, now.Add(-2 * time.Hour), now.Add(time.Hour)
	}

	t.Run("deleted", func(t *testing.T) {
		ctx := context.Background()
		store, trackID, from, to := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.EqualValues(t, 2, listenCount(t, store))
		require.NoError(t, deleteListensInRangeData(ctx, &l, store, &out, strings.NewReader("DELETE\n"), trackID, from, to, false))
		assert.Contains(t, out.String(), `This deletes 2 listens of the track "Test Track" between`)
		assert.Contains(t, out.String(), "both included")
		assert.Contains(t, out.String(), "Type DELETE to continue:")
		assert.EqualValues(t, 0, listenCount(t, store))
	})

	t.Run("only inside the bounds", func(t *testing.T) {
		ctx := context.Background()
		store, trackID, _, _ := newStore(t)

		// everything up to an hour ago: the newest listen stays
		from := time.Unix(1, 0)
		to := time.Now().Add(-30 * time.Minute)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.NoError(t, deleteListensInRangeData(ctx, &l, store, &out, strings.NewReader("DELETE\n"), trackID, from, to, false))
		assert.EqualValues(t, 1, listenCount(t, store))
	})

	t.Run("nothing in the range", func(t *testing.T) {
		store, trackID, _, _ := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := deleteListensInRangeData(context.Background(), &l, store, &out, strings.NewReader("DELETE\n"), trackID,
			time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC), true)
		require.ErrorContains(t, err, "has no listen between")
	})

	t.Run("reversed range", func(t *testing.T) {
		store, trackID, from, to := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := deleteListensInRangeData(context.Background(), &l, store, &out, strings.NewReader("DELETE\n"), trackID, to, from, true)
		require.ErrorContains(t, err, "ends before it starts")
	})

	t.Run("refused", func(t *testing.T) {
		ctx := context.Background()
		store, trackID, from, to := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.Error(t, deleteListensInRangeData(ctx, &l, store, &out, strings.NewReader("no\n"), trackID, from, to, false))
		assert.EqualValues(t, 2, listenCount(t, store))
	})
}

// The api keys can be listed and deleted by id; an unknown id is an error.
func TestApiKeys(t *testing.T) {
	firstKey := "key-one" + strings.Repeat("x", db.MinAPIKeyLength-len("key-one"))
	secondKey := "key-two" + strings.Repeat("x", db.MinAPIKeyLength-len("key-two"))
	newStore := func(t *testing.T) db.DB {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		user, err := store.SaveUser(ctx, db.SaveUserOpts{Username: "test", Password: "hunter2hunter2"})
		require.NoError(t, err)
		_, err = store.SaveApiKey(ctx, db.SaveApiKeyOpts{UserID: user.ID, Key: firstKey, Label: "scrobbler"})
		require.NoError(t, err)
		_, err = store.SaveApiKey(ctx, db.SaveApiKeyOpts{UserID: user.ID, Key: secondKey, Label: "script"})
		require.NoError(t, err)
		return store
	}

	t.Run("listed", func(t *testing.T) {
		var out bytes.Buffer
		keys, err := newStore(t).GetAllApiKeys(context.Background())
		require.NoError(t, err)
		require.NoError(t, writeApiKeys(&out, keys))

		assert.Contains(t, out.String(), "ID")
		assert.Contains(t, out.String(), "scrobbler")
		assert.Contains(t, out.String(), "script")
		assert.Contains(t, out.String(), firstKey)
		assert.Contains(t, out.String(), secondKey)
	})

	t.Run("deleted", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		keys, err := store.GetAllApiKeys(ctx)
		require.NoError(t, err)
		require.Len(t, keys, 2)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.NoError(t, deleteApiKeyData(ctx, &l, store, &out, strings.NewReader("DELETE\n"), keys[0].ID, false))
		assert.Contains(t, out.String(), `This deletes the api key "scrobbler"`)
		assert.Contains(t, out.String(), "Type DELETE to continue:")

		left, err := store.GetAllApiKeys(ctx)
		require.NoError(t, err)
		require.Len(t, left, 1)
		assert.Equal(t, "script", left[0].Label)
	})

	t.Run("refused", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		keys, err := store.GetAllApiKeys(ctx)
		require.NoError(t, err)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.Error(t, deleteApiKeyData(ctx, &l, store, &out, strings.NewReader("no\n"), keys[0].ID, false))
		left, err := store.GetAllApiKeys(ctx)
		require.NoError(t, err)
		assert.Len(t, left, 2)
	})

	t.Run("unknown id", func(t *testing.T) {
		store := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		err := deleteApiKeyData(context.Background(), &l, store, &out, strings.NewReader("DELETE\n"), 999, true)
		require.ErrorContains(t, err, "no api key with id 999")
	})
}

// Setting a MusicBrainz ID overwrites the old one, refuses a duplicate and an
// unchanged value, and drops the release group of an album.
func TestSetMbidData(t *testing.T) {
	newStore := func(t *testing.T) db.DB {
		t.Helper()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		seedListens(t, store)
		return store
	}
	first := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	second := uuid.MustParse("22222222-2222-2222-2222-222222222222")

	t.Run("artist", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)

		var out bytes.Buffer
		l := zerolog.Nop()
		require.NoError(t, setMbidData(ctx, &l, store, &out, strings.NewReader("SET\n"), 1, first, false, mbidSets["artist"]))
		assert.Contains(t, out.String(), `This sets the MusicBrainz ID of the artist "Test Artist" (1) from none to 11111111-1111-1111-1111-111111111111.`)
		assert.Contains(t, out.String(), "Type SET to continue:")

		artist, err := store.GetArtist(ctx, db.GetArtistOpts{ID: 1})
		require.NoError(t, err)
		require.NotNil(t, artist.MbzID)
		assert.Equal(t, first, *artist.MbzID)
	})

	t.Run("unchanged", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()
		var out bytes.Buffer
		require.NoError(t, setMbidData(ctx, &l, store, &out, strings.NewReader("SET\n"), 1, first, true, mbidSets["artist"]))

		err := setMbidData(ctx, &l, store, &out, strings.NewReader("SET\n"), 1, first, true, mbidSets["artist"])
		require.ErrorContains(t, err, "already has this MusicBrainz ID")
	})

	t.Run("taken", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()
		var out bytes.Buffer
		require.NoError(t, setMbidData(ctx, &l, store, &out, strings.NewReader("SET\n"), 1, first, true, mbidSets["artist"]))

		other, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Other"})
		require.NoError(t, err)
		err = setMbidData(ctx, &l, store, &out, strings.NewReader("SET\n"), other.ID, first, true, mbidSets["artist"])
		require.ErrorContains(t, err, "already has this MusicBrainz ID")
	})

	t.Run("album drops the release group", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()
		require.NoError(t, store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: 1, ReleaseGroupMbzID: second}))

		album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: 1})
		require.NoError(t, err)
		require.NotNil(t, album.ReleaseGroupMbzID, "the group is stored")

		var out bytes.Buffer
		require.NoError(t, setMbidData(ctx, &l, store, &out, strings.NewReader("SET\n"), 1, first, false, mbidSets["album"]))
		assert.Contains(t, out.String(), "The stored release group is dropped")

		album, err = store.GetAlbum(ctx, db.GetAlbumOpts{ID: 1})
		require.NoError(t, err)
		assert.Nil(t, album.ReleaseGroupMbzID, "the old group belonged to the old release")
	})

	t.Run("album keeps the group when the id does not change", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()
		var out bytes.Buffer
		require.NoError(t, setMbidData(ctx, &l, store, &out, strings.NewReader("SET\n"), 1, first, true, mbidSets["album"]))
		require.NoError(t, store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: 1, ReleaseGroupMbzID: second}))

		// the same id again: nothing changes, so the group stays
		require.NoError(t, store.UpdateAlbum(ctx, db.UpdateAlbumOpts{ID: 1, MusicBrainzID: first}))
		album, err := store.GetAlbum(ctx, db.GetAlbumOpts{ID: 1})
		require.NoError(t, err)
		require.NotNil(t, album.ReleaseGroupMbzID)
		assert.Equal(t, second, *album.ReleaseGroupMbzID)
	})

	t.Run("refused", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()
		var out bytes.Buffer
		require.Error(t, setMbidData(ctx, &l, store, &out, strings.NewReader("no\n"), 1, first, false, mbidSets["track"]))
		track, err := store.GetTrack(ctx, db.GetTrackOpts{ID: 1})
		require.NoError(t, err)
		assert.Nil(t, track.MbzID)
	})
}

// The counter on tracks follows every write path: insert, delete and the update
// a merge does. Seconds are derived from the current durations, so a duration
// that arrives later corrects the sum by itself.
func TestListenCount(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		seedListens(t, store)
		return store
	}
	allTime := db.Timeframe{Period: db.PeriodAllTime}
	countOf := func(t *testing.T, store db.DB) (counted, total int64) {
		t.Helper()
		counted, total, err := store.ListenCountTotals(context.Background())
		require.NoError(t, err)
		return counted, total
	}

	t.Run("seed", func(t *testing.T) {
		store := newStore(t)
		counted, total := countOf(t, store)
		assert.EqualValues(t, 2, total)
		assert.Equal(t, total, counted, "the trigger kept the counter right")
	})

	t.Run("counts match the listens query", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)

		listens, err := store.CountListens(ctx, allTime)
		require.NoError(t, err)
		tracks, err := store.CountTracks(ctx, allTime)
		require.NoError(t, err)
		albums, err := store.CountAlbums(ctx, allTime)
		require.NoError(t, err)
		artists, err := store.CountArtists(ctx, allTime)
		require.NoError(t, err)
		seconds, err := store.CountTimeListened(ctx, allTime)
		require.NoError(t, err)

		assert.EqualValues(t, 2, listens)
		assert.EqualValues(t, 1, tracks)
		assert.EqualValues(t, 1, albums)
		assert.EqualValues(t, 1, artists)
		assert.EqualValues(t, 0, seconds, "the seeded tracks carry no duration")
	})

	t.Run("delete", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		res, err := store.GetListensPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: 1, Timeframe: db.Timeframe{FromUnix: 1, ToUnix: time.Now().Unix()}})
		require.NoError(t, err)
		require.NoError(t, store.DeleteListen(ctx, 1, res.Items[0].Time))
		counted, total := countOf(t, store)
		assert.EqualValues(t, 1, total)
		assert.Equal(t, total, counted)
	})

	t.Run("merge moves the listens", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		// a second track on the same album, so the merge has somewhere to go
		other, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Other", AlbumID: 1, ArtistIDs: []int32{1}})
		require.NoError(t, err)
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{TrackID: other.ID, UserID: 1, Time: time.Now().Add(-3 * time.Hour)}))

		require.NoError(t, store.MergeTracks(ctx, 1, other.ID))
		counted, total := countOf(t, store)
		assert.EqualValues(t, 3, total, "the listens moved, none got lost")
		assert.Equal(t, total, counted, "the UPDATE trigger followed")
	})

	t.Run("duration arrives later", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		// a track without a duration, with listens on it
		bare, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "No Duration", AlbumID: 1, ArtistIDs: []int32{1}})
		require.NoError(t, err)
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{TrackID: bare.ID, UserID: 1, Time: time.Now().Add(-4 * time.Hour)}))

		before, err := store.CountTimeListened(ctx, allTime)
		require.NoError(t, err)
		assert.EqualValues(t, 0, before, "the new listen adds nothing yet")

		require.NoError(t, store.UpdateTrack(ctx, db.UpdateTrackOpts{ID: bare.ID, Duration: 245, DurationSource: models.DurationManual}))
		after, err := store.CountTimeListened(ctx, allTime)
		require.NoError(t, err)
		assert.EqualValues(t, 245, after, "the sum picks the duration up without any rewrite")
	})

	t.Run("validator repairs drift", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)

		// simulate a bug: a listen that got past the trigger
		require.NoError(t, store.Exec(`DROP TRIGGER trg_listens_insert`))
		require.NoError(t, store.Exec(`INSERT INTO listens (track_id, listened_at, user_id, client) VALUES (1, 999999999, 1, 'drift')`))
		counted, total := countOf(t, store)
		assert.EqualValues(t, 3, total)
		assert.EqualValues(t, 2, counted, "the counter missed the row")

		require.NoError(t, catalog.ValidateListenCounts(ctx, store))
		counted, total = countOf(t, store)
		assert.Equal(t, total, counted, "repaired")
	})
}

// Adding an alias names the owner, trims the spelling and says so when nothing
// had to be done.
func TestAddAliasData(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		seedListens(t, store)
		return store
	}

	t.Run("added", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, addAliasData(ctx, &l, store, 1, "Alt Name", false, aliasSets["artist"]))
		aliases, err := store.GetAllArtistAliases(ctx, 1)
		require.NoError(t, err)
		require.Len(t, aliases, 2)

		var found *models.Alias
		for i := range aliases {
			if aliases[i].Alias == "Alt Name" {
				found = &aliases[i]
			}
		}
		require.NotNil(t, found)
		assert.Equal(t, "Manual", found.Source)
		assert.False(t, found.Primary, "an added alias does not become the display name")
	})

	t.Run("already there", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()
		require.NoError(t, addAliasData(ctx, &l, store, 1, "Alt Name", false, aliasSets["artist"]))
		require.NoError(t, addAliasData(ctx, &l, store, 1, "Alt Name", false, aliasSets["artist"]))

		aliases, err := store.GetAllArtistAliases(ctx, 1)
		require.NoError(t, err)
		assert.Len(t, aliases, 2, "no duplicate")
	})

	t.Run("unknown item", func(t *testing.T) {
		store := newStore(t)
		l := zerolog.Nop()
		err := addAliasData(context.Background(), &l, store, 999, "X", false, aliasSets["artist"])
		require.ErrorContains(t, err, "no artist with id 999")
	})

	// -primary is the rename: the new spelling is shown, the old one stays an
	// alias, so a client that still sends it does not create a second artist.
	t.Run("primary renames and keeps the old name", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, addAliasData(ctx, &l, store, 1, "New Name", true, aliasSets["artist"]))

		aliases, err := store.GetAllArtistAliases(ctx, 1)
		require.NoError(t, err)
		require.Len(t, aliases, 2)
		primary := map[string]bool{}
		for _, a := range aliases {
			primary[a.Alias] = a.Primary
		}
		assert.Equal(t, map[string]bool{"Test Artist": false, "New Name": true}, primary)
	})

	t.Run("primary on an existing alias", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, addAliasData(ctx, &l, store, 1, "Alt Name", false, aliasSets["artist"]))
		require.NoError(t, addAliasData(ctx, &l, store, 1, "Alt Name", true, aliasSets["artist"]))

		aliases, err := store.GetAllArtistAliases(ctx, 1)
		require.NoError(t, err)
		require.Len(t, aliases, 2, "the alias is not added twice")
		for _, a := range aliases {
			assert.Equal(t, a.Alias == "Alt Name", a.Primary)
		}
	})

	t.Run("primary on the display name changes nothing", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		// the display name is already this alias: nothing to do, nothing added
		require.NoError(t, addAliasData(ctx, &l, store, 1, "Test Artist", true, aliasSets["artist"]))
		aliases, err := store.GetAllArtistAliases(ctx, 1)
		require.NoError(t, err)
		require.Len(t, aliases, 1)
		assert.True(t, aliases[0].Primary)
	})
}

// Creating a key prints it and stores it for the admin user.
func TestAddApiKeyData(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		_, err = store.SaveUser(ctx, db.SaveUserOpts{Username: "admin", Password: "hunter2hunter2", Role: models.UserRoleAdmin})
		require.NoError(t, err)
		return store
	}

	t.Run("created", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		var out bytes.Buffer
		require.NoError(t, addApiKeyData(ctx, &l, store, &out, "navidrome"))

		keys, err := store.GetAllApiKeys(ctx)
		require.NoError(t, err)
		require.Len(t, keys, 1)
		assert.Equal(t, "navidrome", keys[0].Label)
		assert.Len(t, keys[0].Key, 48, "same length the server generates")

		// the key is printed, with its id, so it can be copied and later deleted
		assert.Contains(t, out.String(), "navidrome")
		assert.Contains(t, out.String(), keys[0].Key)
		assert.Contains(t, out.String(), "1")
	})

	t.Run("default label", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		var out bytes.Buffer
		require.NoError(t, addApiKeyData(ctx, &l, store, &out, "   "))
		keys, err := store.GetAllApiKeys(ctx)
		require.NoError(t, err)
		require.Len(t, keys, 1)
		assert.Equal(t, "API key", keys[0].Label)
	})

	t.Run("no admin user", func(t *testing.T) {
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		l := zerolog.Nop()

		var out bytes.Buffer
		err = addApiKeyData(ctx, &l, store, &out, "x")
		require.ErrorContains(t, err, "no admin user found")
	})
}

// Renaming the admin user, including what must be refused.
func TestRenameUserData(t *testing.T) {
	save := func(t *testing.T, store *sqlite.Sqlite, name string, role models.UserRole) {
		t.Helper()
		_, err := store.SaveUser(context.Background(), db.SaveUserOpts{Username: name, Password: "hunter2hunter2", Role: role})
		require.NoError(t, err)
	}
	userName := func(t *testing.T, store *sqlite.Sqlite) string {
		t.Helper()
		user, err := store.GetAdminUser(context.Background())
		require.NoError(t, err)
		require.NotNil(t, user)
		return user.Username
	}

	t.Run("renamed", func(t *testing.T) {
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		save(t, store, "admin", models.UserRoleAdmin)
		l := zerolog.Nop()

		require.NoError(t, renameUserData(ctx, &l, store, "  Thenktor  "))
		// names are stored in lower case, same as the login looks them up
		assert.Equal(t, "thenktor", userName(t, store))
	})

	t.Run("same name", func(t *testing.T) {
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		save(t, store, "admin", models.UserRoleAdmin)
		l := zerolog.Nop()

		// case does not matter, the stored name is lower case either way
		require.ErrorContains(t, renameUserData(ctx, &l, store, "Admin"), `already called "admin"`)
	})

	t.Run("name taken", func(t *testing.T) {
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		save(t, store, "admin", models.UserRoleAdmin)
		save(t, store, "other", models.UserRoleUser)
		l := zerolog.Nop()

		require.ErrorContains(t, renameUserData(ctx, &l, store, "other"), `a user named "other" already exists`)
		assert.Equal(t, "admin", userName(t, store))
	})

	t.Run("blank name", func(t *testing.T) {
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		save(t, store, "admin", models.UserRoleAdmin)
		l := zerolog.Nop()

		require.ErrorContains(t, renameUserData(ctx, &l, store, "   "), "must not be blank")
		assert.Equal(t, "admin", userName(t, store))
	})

	t.Run("no admin user", func(t *testing.T) {
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		l := zerolog.Nop()

		require.ErrorContains(t, renameUserData(ctx, &l, store, "thenktor"), "no admin user found")
	})
}

// Choosing the display name, which the API used to answer 500 for.
func TestSetPrimaryAliasData(t *testing.T) {
	newArtist := func(t *testing.T) (*sqlite.Sqlite, *zerolog.Logger) {
		t.Helper()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		ctx := context.Background()
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Ozzy Osbourne"})
		require.NoError(t, err)
		require.NoError(t, store.SaveArtistAliases(ctx, artist.ID, []string{"オジー・オズボーン"}, "Manual"))
		l := zerolog.Nop()
		return store, &l
	}
	aliases := func(t *testing.T, store *sqlite.Sqlite, id int32) map[string]bool {
		t.Helper()
		all, err := store.GetAllArtistAliases(context.Background(), id)
		require.NoError(t, err)
		out := map[string]bool{}
		for _, a := range all {
			out[a.Alias] = a.Primary
		}
		return out
	}

	store, l := newArtist(t)
	ctx := context.Background()
	require.NoError(t, setPrimaryAliasData(ctx, l, store, 1, "オジー・オズボーン", aliasSets["artist"]))

	// exactly one alias is the display name: the old one lost it
	assert.Equal(t, map[string]bool{"Ozzy Osbourne": false, "オジー・オズボーン": true}, aliases(t, store, 1))

	// asking again changes nothing and is not an error
	require.NoError(t, setPrimaryAliasData(ctx, l, store, 1, "オジー・オズボーン", aliasSets["artist"]))
	assert.Equal(t, map[string]bool{"Ozzy Osbourne": false, "オジー・オズボーン": true}, aliases(t, store, 1))

	// an alias that does not exist is named, not swallowed
	err := setPrimaryAliasData(ctx, l, store, 1, "Nope", aliasSets["artist"])
	require.ErrorContains(t, err, `the artist "オジー・オズボーン" has no alias "Nope"`)

	// the alias is not created on the way
	assert.Equal(t, map[string]bool{"Ozzy Osbourne": false, "オジー・オズボーン": true}, aliases(t, store, 1))
}

// Relabelling a key: the store scopes the update to a user id, which the command
// takes from the key itself since there is no session.
func TestRenameApiKeyData(t *testing.T) {
	key := "secret123" + strings.Repeat("x", db.MinAPIKeyLength-len("secret123"))
	newStore := func(t *testing.T) (*sqlite.Sqlite, int32) {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		user, err := store.SaveUser(ctx, db.SaveUserOpts{Username: "admin", Password: "hunter2hunter2", Role: models.UserRoleAdmin})
		require.NoError(t, err)
		_, err = store.SaveApiKey(ctx, db.SaveApiKeyOpts{UserID: user.ID, Key: key, Label: "Navidrome"})
		require.NoError(t, err)
		return store, user.ID
	}

	t.Run("renamed", func(t *testing.T) {
		ctx := context.Background()
		store, _ := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, renameApiKeyData(ctx, &l, store, 1, "  Navidrome Küche  "))
		keys, err := store.GetAllApiKeys(ctx)
		require.NoError(t, err)
		require.Len(t, keys, 1)
		assert.Equal(t, "Navidrome Küche", keys[0].Label)
		assert.Equal(t, key, keys[0].Key, "the secret does not change with the label")
	})

	t.Run("same label", func(t *testing.T) {
		ctx := context.Background()
		store, _ := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, renameApiKeyData(ctx, &l, store, 1, "Navidrome"))
		keys, err := store.GetAllApiKeys(ctx)
		require.NoError(t, err)
		assert.Equal(t, "Navidrome", keys[0].Label)
	})

	t.Run("unknown id", func(t *testing.T) {
		ctx := context.Background()
		store, _ := newStore(t)
		l := zerolog.Nop()

		require.ErrorContains(t, renameApiKeyData(ctx, &l, store, 999, "x"), "no api key with id 999")
	})

	t.Run("blank label", func(t *testing.T) {
		ctx := context.Background()
		store, _ := newStore(t)
		l := zerolog.Nop()

		require.ErrorContains(t, renameApiKeyData(ctx, &l, store, 1, "   "), "must not be blank")
	})
}

// Adding a listen by hand, which POST /listens still does over HTTP.
func TestAddListenData(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		_, err = store.SaveUser(ctx, db.SaveUserOpts{Username: "admin", Password: "hunter2hunter2", Role: models.UserRoleAdmin})
		require.NoError(t, err)
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Sayuri"})
		require.NoError(t, err)
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Sanketsu Girl", ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Tower of Flower", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		return store
	}
	count := func(t *testing.T, store *sqlite.Sqlite) int {
		t.Helper()
		n, err := store.Count(`SELECT COUNT(*) FROM listens`, 0, 0)
		require.NoError(t, err)
		return int(n)
	}

	t.Run("added", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, addListenData(ctx, &l, store, 1, 1700000000, ""))
		require.Equal(t, 1, count(t, store))

		// the client falls back to the command line, so the feed says where it
		// came from
		var client string
		require.NoError(t, store.QueryRow(`SELECT client FROM listens`).Scan(&client))
		assert.Equal(t, "Command line", client)
	})

	t.Run("own client", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, addListenData(ctx, &l, store, 1, 1700000000, "  Turntable  "))
		var client string
		require.NoError(t, store.QueryRow(`SELECT client FROM listens`).Scan(&client))
		assert.Equal(t, "Turntable", client)
	})

	t.Run("twice is not an error and not a second listen", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, addListenData(ctx, &l, store, 1, 1700000000, ""))
		require.NoError(t, addListenData(ctx, &l, store, 1, 1700000000, ""))
		assert.Equal(t, 1, count(t, store))
	})

	t.Run("no track", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.ErrorContains(t, addListenData(ctx, &l, store, 99, 1700000000, ""), "no track with id 99")
		assert.Equal(t, 0, count(t, store))
	})

	t.Run("future timestamp", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		future := time.Now().Add(24 * time.Hour).Unix()
		require.ErrorContains(t, addListenData(ctx, &l, store, 1, future, ""), "in the future")
		assert.Equal(t, 0, count(t, store))
	})
}

// Marking an album as a compilation, the one field PATCH /album/{id} had.
func TestSetVariousArtistsData(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Various Artists"})
		require.NoError(t, err)
		_, err = store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Metallic Assault", ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		return store
	}
	flag := func(t *testing.T, store *sqlite.Sqlite) bool {
		t.Helper()
		album, err := store.GetAlbum(context.Background(), db.GetAlbumOpts{ID: 1})
		require.NoError(t, err)
		return album.VariousArtists
	}

	t.Run("set and clear", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, setVariousArtistsData(ctx, &l, store, 1, true))
		assert.True(t, flag(t, store))

		// asking again changes nothing and is not an error
		require.NoError(t, setVariousArtistsData(ctx, &l, store, 1, true))
		assert.True(t, flag(t, store))

		require.NoError(t, setVariousArtistsData(ctx, &l, store, 1, false))
		assert.False(t, flag(t, store))
	})

	t.Run("no album", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.ErrorContains(t, setVariousArtistsData(ctx, &l, store, 99, true), "no album with id 99")
	})
}

// Crediting an artist first on a track or an album.
func TestSetPrimaryArtistData(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		a, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Rat Tally"})
		require.NoError(t, err)
		b, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Madeline Kenney"})
		require.NoError(t, err)
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "In My Car", ArtistIDs: []int32{a.ID, b.ID}})
		require.NoError(t, err)
		_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "In My Car", AlbumID: album.ID, ArtistIDs: []int32{a.ID, b.ID}})
		require.NoError(t, err)
		return store
	}
	primary := func(t *testing.T, store *sqlite.Sqlite, kind string, id int32) []int32 {
		t.Helper()
		var artists []*models.Artist
		var err error
		if kind == "track" {
			artists, err = store.GetArtistsForTrack(context.Background(), id)
		} else {
			artists, err = store.GetArtistsForAlbum(context.Background(), id)
		}
		require.NoError(t, err)
		var out []int32
		for _, a := range artists {
			if a.IsPrimary {
				out = append(out, a.ID)
			}
		}
		return out
	}

	for _, kind := range []string{"track", "album"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			store := newStore(t)
			l := zerolog.Nop()

			// one primary at a time: the second artist takes the place
			require.NoError(t, setPrimaryArtistData(ctx, &l, store, kind, 1, 2, true))
			assert.Equal(t, []int32{2}, primary(t, store, kind, 1))

			// asking again is not an error
			require.NoError(t, setPrimaryArtistData(ctx, &l, store, kind, 1, 2, true))
			assert.Equal(t, []int32{2}, primary(t, store, kind, 1))

			// clearing leaves nobody primary
			require.NoError(t, setPrimaryArtistData(ctx, &l, store, kind, 1, 2, false))
			assert.Empty(t, primary(t, store, kind, 1))
		})
	}

	t.Run("artist not linked", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.ErrorContains(t, setPrimaryArtistData(ctx, &l, store, "track", 1, 99, true), "no artist with id 99")
	})

	t.Run("unknown id", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.ErrorContains(t, setPrimaryArtistData(ctx, &l, store, "album", 99, 1, true), "no album with id 99")
	})
}

// Linking artists to a track also links them to its album.
func TestAddTrackArtistData(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		a, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Rat Tally"})
		require.NoError(t, err)
		// artist 2 is the one the tests add; artist 1 is already on track and
		// album
		_, err = store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Madeline Kenney"})
		require.NoError(t, err)
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "In My Car", ArtistIDs: []int32{a.ID}})
		require.NoError(t, err)
		_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "In My Car", AlbumID: album.ID, ArtistIDs: []int32{a.ID}})
		require.NoError(t, err)
		return store
	}

	// The write reads the release through the transaction that writes both links,
	// so the path runs against the in-memory store like everything else here.
	t.Run("track and album get the artist", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, addTrackArtistData(ctx, &l, store, 1, []int32{2}))

		trackArtists, err := store.GetArtistsForTrack(ctx, 1)
		require.NoError(t, err)
		require.Len(t, trackArtists, 2)

		albumID, err := store.Count(`SELECT release_id FROM tracks WHERE id = 1`)
		require.NoError(t, err)
		linked, err := store.RowExists(
			`SELECT EXISTS (SELECT 1 FROM artist_releases WHERE release_id = ? AND artist_id = 2 AND is_primary = false)`,
			albumID)
		require.NoError(t, err)
		assert.True(t, linked, "the album got the artist too, not as the primary one")
	})

	t.Run("already linked", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, addTrackArtistData(ctx, &l, store, 1, []int32{1}))
		trackArtists, err := store.GetArtistsForTrack(ctx, 1)
		require.NoError(t, err)
		assert.Len(t, trackArtists, 1)
	})

	t.Run("one unknown id writes nothing", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.ErrorContains(t, addTrackArtistData(ctx, &l, store, 1, []int32{2, 999999}), "no artist with id 999999")
		trackArtists, err := store.GetArtistsForTrack(ctx, 1)
		require.NoError(t, err)
		assert.Len(t, trackArtists, 1, "the known id was not written either")
	})

	t.Run("no track", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.ErrorContains(t, addTrackArtistData(ctx, &l, store, 99, []int32{2}), "no track with id 99")
	})
}

// The check command reports what nothing prunes on its own, and says nothing when
// the library is in order.
func TestCheckData(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		_, err = store.SaveUser(ctx, db.SaveUserOpts{Username: "admin", Password: "hunter2hunter2", Role: models.UserRoleAdmin})
		require.NoError(t, err)
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Sayuri"})
		require.NoError(t, err)
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Sanketsu Girl", ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Tower of Flower", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		return store
	}

	t.Run("clean", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		var out bytes.Buffer
		require.NoError(t, checkData(ctx, &l, store, &out, false))
		assert.Contains(t, out.String(), "Nothing to report.")
	})

	t.Run("orphans", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		// an artist that never got a track: what delete-artist leaves behind
		_, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Endhammer"})
		require.NoError(t, err)

		var out bytes.Buffer
		err = checkData(ctx, &l, store, &out, false)
		require.ErrorContains(t, err, "1 orphaned rows")
		assert.Contains(t, out.String(), "artists without a track")
		assert.Contains(t, out.String(), "nothing removes them on its own")
	})

	t.Run("verbose", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		// a track that lost its only artist: the case the list exists for
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Lost Track", AlbumID: 1, ArtistIDs: []int32{1}})
		require.NoError(t, err)
		require.NoError(t, store.Exec(`DELETE FROM artist_tracks WHERE track_id = ?`, track.ID))

		var out bytes.Buffer
		err = checkData(ctx, &l, store, &out, true)
		require.ErrorContains(t, err, "1 orphaned rows")
		assert.Contains(t, out.String(), "TRACKS WITHOUT AN ARTIST")
		assert.Contains(t, out.String(), "Lost Track")
		assert.Contains(t, out.String(), "Sanketsu Girl")
		// an empty kind is not printed: the list is there to act on
		assert.NotContains(t, out.String(), "RELEASES WITHOUT AN ARTIST")

		var quiet bytes.Buffer
		err = checkData(ctx, &l, store, &quiet, false)
		require.ErrorContains(t, err, "1 orphaned rows")
		assert.NotContains(t, quiet.String(), "Lost Track")
	})

	t.Run("counters off", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		require.NoError(t, store.Exec(`UPDATE tracks SET listen_count = 5 WHERE id = 1`))

		var out bytes.Buffer
		err := checkData(ctx, &l, store, &out, false)
		require.ErrorContains(t, err, "5 listens counted against 0 stored")
		assert.Contains(t, out.String(), "off by 5")
	})
}

// Overwriting a duration is the correction path: the write paths only ever fill a
// duration that is still 0, so a wrong value would stay wrong forever.
func TestSetDurationData(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Sqlite {
		t.Helper()
		ctx := context.Background()
		store, err := sqlite.NewInMemory()
		require.NoError(t, err)
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Sayuri"})
		require.NoError(t, err)
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Sanketsu Girl", ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		_, err = store.SaveTrack(ctx, db.SaveTrackOpts{Title: "Tower of Flower", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		require.NoError(t, store.UpdateTrack(ctx, db.UpdateTrackOpts{ID: 1, Duration: 240, DurationSource: models.DurationScrobble}))
		return store
	}
	duration := func(t *testing.T, store *sqlite.Sqlite) (int32, string) {
		t.Helper()
		track, err := store.GetTrack(context.Background(), db.GetTrackOpts{ID: 1})
		require.NoError(t, err)
		return track.Duration, track.DurationSource
	}

	t.Run("overwritten", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		var out bytes.Buffer
		require.NoError(t, setDurationData(ctx, &l, store, &out, strings.NewReader("SET\n"), 1, 300, false))

		// the question names what is replaced and where it came from
		assert.Contains(t, out.String(), "4m 0s from a scrobble")
		assert.Contains(t, out.String(), "it becomes 5m 0s")

		d, source := duration(t, store)
		assert.EqualValues(t, 300, d)
		assert.Equal(t, models.DurationManual, source, "a hand-made value says so")
	})

	t.Run("cancelled", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		var out bytes.Buffer
		require.ErrorIs(t, setDurationData(ctx, &l, store, &out, strings.NewReader("no\n"), 1, 300, false), errNothingChanged)
		d, _ := duration(t, store)
		assert.EqualValues(t, 240, d)
	})

	t.Run("force skips the question", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		var out bytes.Buffer
		require.NoError(t, setDurationData(ctx, &l, store, &out, nil, 1, 300, true))
		d, _ := duration(t, store)
		assert.EqualValues(t, 300, d)
	})

	t.Run("same value", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		var out bytes.Buffer
		require.ErrorContains(t, setDurationData(ctx, &l, store, &out, nil, 1, 240, true), "already 4m 0s long")
	})

	t.Run("not a duration", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		var out bytes.Buffer
		require.ErrorContains(t, setDurationData(ctx, &l, store, &out, nil, 1, 0, true), "positive number of seconds")
	})

	t.Run("no track", func(t *testing.T) {
		ctx := context.Background()
		store := newStore(t)
		l := zerolog.Nop()

		var out bytes.Buffer
		require.ErrorContains(t, setDurationData(ctx, &l, store, &out, nil, 99, 300, true), "no track with id 99")
	})
}

// An album that no track was ever filed into is a leftover like the others: a
// scrobble created it, and its track went to another release.
func TestCheckDataReportsAlbumsWithoutATrack(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: "Adam Faith"})
	require.NoError(t, err)
	_, err = store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: "Rockin' Around the Christmas Tree", ArtistIDs: []int32{artist.ID}})
	require.NoError(t, err)

	l := zerolog.Nop()
	var out bytes.Buffer
	err = checkData(ctx, &l, store, &out, true)
	// the artist that never got a track counts as well
	require.ErrorContains(t, err, "2 orphaned rows")
	assert.Contains(t, out.String(), "albums without a track")
	assert.Contains(t, out.String(), "ALBUMS WITHOUT A TRACK")
	assert.Contains(t, out.String(), "Rockin' Around the Christmas Tree")
	assert.Contains(t, out.String(), "Adam Faith")
}
