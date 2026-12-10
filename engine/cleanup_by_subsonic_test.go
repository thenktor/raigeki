package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/metasrc"
	"github.com/thenktor/raigeki/internal/models"
)

// serverStub is a music server that answers from three maps, remembers what it was
// asked and fails from the nth request on.
type serverStub struct {
	artists map[string][]string
	albums  map[string][]metasrc.SearchHit
	songs   map[string][]metasrc.SearchHit
	failAt  int
	asked   []string
}

func (s *serverStub) ArtistNames(ctx context.Context, name string) ([]string, error) {
	if err := s.record(name); err != nil {
		return nil, err
	}
	return s.artists[name], nil
}

func (s *serverStub) AlbumHits(ctx context.Context, name string) ([]metasrc.SearchHit, error) {
	if err := s.record(name); err != nil {
		return nil, err
	}
	return s.albums[name], nil
}

func (s *serverStub) SongHits(ctx context.Context, title string) ([]metasrc.SearchHit, error) {
	if err := s.record(title); err != nil {
		return nil, err
	}
	return s.songs[title], nil
}

func (s *serverStub) record(name string) error {
	s.asked = append(s.asked, name)
	if s.failAt > 0 && len(s.asked) >= s.failAt {
		return errors.New("the music server is down")
	}
	return nil
}

// fixture is one artist, one album and one track per name, each with a single
// listen, plus the user a listen needs.
type fixture struct {
	store   *sqlite.Sqlite
	artists []*models.Artist
	albums  []*models.Album
	tracks  []*models.Track
}

func newFixture(t *testing.T, names ...string) *fixture {
	t.Helper()
	ctx := context.Background()
	store, err := sqlite.NewInMemory()
	require.NoError(t, err)
	require.NoError(t, store.Exec(`INSERT INTO users (username, password) VALUES ('tester', 'x')`))

	f := &fixture{store: store}
	for i, name := range names {
		artist, err := store.SaveArtist(ctx, db.SaveArtistOpts{Name: name})
		require.NoError(t, err)
		album, err := store.SaveAlbum(ctx, db.SaveAlbumOpts{Title: name + " Album", ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		track, err := store.SaveTrack(ctx, db.SaveTrackOpts{Title: name + " Track", AlbumID: album.ID, ArtistIDs: []int32{artist.ID}})
		require.NoError(t, err)
		require.NoError(t, store.SaveListen(ctx, db.SaveListenOpts{
			TrackID: track.ID,
			Time:    time.Unix(int64(1700000000+i), 0),
			UserID:  1,
		}))
		f.artists = append(f.artists, artist)
		f.albums = append(f.albums, album)
		f.tracks = append(f.tracks, track)
	}
	return f
}

// run is the call every test makes: threshold 1, loose 0, no -limit, no -force.
func (f *fixture) run(t *testing.T, kind, answer string, stub *serverStub, maxListens int64, loose int) (string, error) {
	t.Helper()
	return f.runLimited(t, kind, answer, stub, maxListens, loose, 0)
}

// runLimited is the same call with -limit; 0 means all of them, like the flag.
func (f *fixture) runLimited(t *testing.T, kind, answer string, stub *serverStub, maxListens int64, loose int, limit int32) (string, error) {
	t.Helper()
	set := cleanupKinds[kind]
	var out bytes.Buffer
	l := zerolog.Nop()
	err := cleanupBySubsonicData(logger.NewContext(&l), &l, f.store, &out, strings.NewReader(answer), stub, kind, set, maxListens, loose, limit, false, false)
	return out.String(), err
}

// The artists the music server does not know are deleted, with the listens that hang
// on them; the ones it knows stay.
func TestCleanupBySubsonicArtist(t *testing.T) {
	f := newFixture(t, "Known", "Unknown")
	stub := &serverStub{artists: map[string][]string{"Known": {"Known"}}}

	out, err := f.run(t, "artist", "DELETE\n", stub, 1, 0)
	require.NoError(t, err)
	assert.Contains(t, out, "LISTENS  ID  ARTIST")
	assert.Contains(t, out, "Unknown")
	assert.Contains(t, out, "1 of 2 artists is unknown")
	assert.Contains(t, out, "Deleted 1 artist.")
	assert.ElementsMatch(t, []string{"Known", "Unknown"}, stub.asked, "the run did not ask about every artist")

	count, err := f.store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, f.artists[1].ID)
	require.NoError(t, err)
	assert.Zero(t, count, "the unknown artist was kept")
	count, err = f.store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, f.artists[0].ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "the known artist was deleted")
}

// An album title alone is no evidence: an album counts as known only when the server
// has the title with that artist.
func TestCleanupBySubsonicAlbum(t *testing.T) {
	f := newFixture(t, "Same Title", "Other")
	album := f.albums[0]
	// the server knows the title, but under another artist
	stub := &serverStub{albums: map[string][]metasrc.SearchHit{
		album.Title:       {{Title: album.Title, Artist: "Somebody Else"}},
		f.albums[1].Title: {{Title: f.albums[1].Title, Artist: f.artists[1].Name}},
	}}

	out, err := f.run(t, "album", "nein\n", stub, 1, 0)
	require.ErrorContains(t, err, "nothing was deleted")
	assert.Contains(t, out, "1 of 2 albums is unknown")
	assert.Contains(t, out, album.Title)

	// the same title by the right artist keeps it
	stub = &serverStub{albums: map[string][]metasrc.SearchHit{
		album.Title: {{Title: album.Title, Artist: f.artists[0].Name}},
	}}
	out, err = f.run(t, "album", "DELETE\n", stub, 1, 0)
	require.NoError(t, err)
	assert.Contains(t, out, "Deleted 1 album.")

	count, err := f.store.Count(`SELECT COUNT(*) FROM releases WHERE id = $1`, album.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "the album the server knows was deleted")
	count, err = f.store.Count(`SELECT COUNT(*) FROM releases WHERE id = $1`, f.albums[1].ID)
	require.NoError(t, err)
	assert.Zero(t, count, "the unknown album was kept")
}

// A compilation is credited to "Various Artists" on the server while Raigeki holds
// its many artists: the title alone keeps it, since comparing the artist would mark
// every compilation unknown and delete it.
func TestCleanupBySubsonicAlbumKeepsCompilations(t *testing.T) {
	f := newFixture(t, "Mixed")
	album := f.albums[0]
	require.NoError(t, f.store.UpdateAlbum(context.Background(), db.UpdateAlbumOpts{
		ID:                   album.ID,
		VariousArtistsUpdate: true,
		VariousArtistsValue:  true,
	}))
	stub := &serverStub{albums: map[string][]metasrc.SearchHit{
		album.Title: {{Title: album.Title, Artist: "Various Artists"}},
	}}

	out, err := f.run(t, "album", "nein\n", stub, 1, 0)
	require.NoError(t, err)
	assert.Contains(t, out, "The music server knows all of them (1 album).")
}

// The same for a track: title and artist decide.
func TestCleanupBySubsonicTrack(t *testing.T) {
	f := newFixture(t, "Song", "Other")
	track := f.tracks[1]
	stub := &serverStub{songs: map[string][]metasrc.SearchHit{
		track.Title: {
			{Title: track.Title, Artist: "Someone Else"},
			{Title: "Another Song", Artist: f.artists[1].Name},
		},
	}}

	out, err := f.run(t, "track", "DELETE\n", stub, 1, 0)
	require.NoError(t, err)
	assert.Contains(t, out, "Deleted 2 tracks.")

	count, err := f.store.Count(`SELECT COUNT(*) FROM tracks WHERE id = $1`, track.ID)
	require.NoError(t, err)
	assert.Zero(t, count, "the unknown track was kept")
	count, err = f.store.Count(`SELECT COUNT(*) FROM listens`)
	require.NoError(t, err)
	assert.Zero(t, count, "the listens of the deleted tracks survived")
}

// -loose decides whether a spelling difference counts as a difference. The level
// can only keep an entry, never delete one: it makes the comparison weaker.
func TestCleanupBySubsonicLooseKeepsSpellings(t *testing.T) {
	f := newFixture(t, "Oomph!")
	stub := &serverStub{artists: map[string][]string{"Oomph!": {"Oomph"}}}

	// level 0: punctuation is part of the name, so the artist looks unknown
	out, err := f.run(t, "artist", "nein\n", stub, 1, 0)
	require.ErrorContains(t, err, "nothing was deleted")
	assert.Contains(t, out, "1 of 1 artist is unknown")

	// level 1: "Oomph!" and "Oomph" are the same name
	out, err = f.run(t, "artist", "nein\n", stub, 1, 1)
	require.NoError(t, err)
	assert.Contains(t, out, "The music server knows all of them (1 artist).")
}

// Above ten listens the word gets longer: the same DELETE is no longer enough for
// what a mistake would take.
func TestCleanupBySubsonicAsksForALongerWordAboveTenListens(t *testing.T) {
	f := newFixture(t, "Unknown")
	stub := &serverStub{}

	out, err := f.run(t, "artist", "DELETE\n", stub, 11, 0)
	require.ErrorContains(t, err, "nothing was deleted")
	assert.Contains(t, out, "Type DELETE_MORE_THAN_10 to continue")

	out, err = f.run(t, "artist", "DELETE_MORE_THAN_10\n", stub, 11, 0)
	require.NoError(t, err)
	assert.Contains(t, out, "Deleted 1 artist.")
}

// A server that stops answering ends the run before anything is deleted: after a
// broken server every remaining entry would look unknown.
func TestCleanupBySubsonicStopsWhenTheServerFails(t *testing.T) {
	f := newFixture(t, "One", "Two", "Three", "Four", "Five", "Six")
	stub := &serverStub{failAt: 2}

	out, err := f.run(t, "artist", "DELETE\n", stub, 1, 0)
	require.ErrorContains(t, err, "the music server keeps failing")
	assert.NotContains(t, out, "Deleted", "something was deleted although the server failed")

	for _, a := range f.artists {
		count, err := f.store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, a.ID)
		require.NoError(t, err)
		assert.EqualValues(t, 1, count, "artist %q was deleted", a.Name)
	}
}

// Nothing to do is not a failure, and the server is not asked about anything.
func TestCleanupBySubsonicWithNothingToDo(t *testing.T) {
	f := newFixture(t, "Known")
	stub := &serverStub{artists: map[string][]string{"Known": {"Known"}}}

	out, err := f.run(t, "artist", "DELETE\n", stub, 0, 0)
	require.NoError(t, err)
	assert.Contains(t, out, "No artist has 0 listens or fewer.")
	assert.Empty(t, stub.asked, "the server was asked although nothing qualified")
}

// A kind or a level that does not exist is refused before the database is opened,
// which is where the command line meets the engine. The kind is required, so the
// empty string is refused like any other value that is not one of the three.
func TestCleanupBySubsonicRejectsUnknownSettings(t *testing.T) {
	noop := func(string) string { return "" }
	require.ErrorContains(t,
		CleanupBySubsonic(noop, io.Discard, strings.NewReader(""), "v", "c", "", 1, 0, 0, false, false),
		`unknown kind "", use one of album, artist, track`)
	require.ErrorContains(t,
		CleanupBySubsonic(noop, io.Discard, strings.NewReader(""), "v", "c", "release", 1, 0, 0, false, false),
		`unknown kind "release"`)
	require.ErrorContains(t,
		CleanupBySubsonic(noop, io.Discard, strings.NewReader(""), "v", "c", "artist", 1, 3, 0, false, false),
		"unknown loose level 3")
	require.ErrorContains(t,
		CleanupBySubsonic(noop, io.Discard, strings.NewReader(""), "v", "c", "artist", -1, 0, 0, false, false),
		"negative number of listens")
	require.ErrorContains(t,
		CleanupBySubsonic(noop, io.Discard, strings.NewReader(""), "v", "c", "artist", 1, 0, -5, false, false),
		"negative limit")
}

// -show-all lists what the run keeps as well, so the reader can see what the music
// server answered for the entries that stay. Without it the report is the deletion
// list.
func TestCleanupBySubsonicShowAll(t *testing.T) {
	run := func(t *testing.T, showAll bool) string {
		t.Helper()
		f := newFixture(t, "Kept Artist", "Gone Artist")
		stub := &serverStub{artists: map[string][]string{"Kept Artist": {"Kept Artist"}}}

		set := cleanupKinds["artist"]
		var out bytes.Buffer
		l := zerolog.Nop()
		err := cleanupBySubsonicData(logger.NewContext(&l), &l, f.store, &out, strings.NewReader("DELETE\n"), stub, "artist", set, 1, 0, 0, false, showAll)
		require.NoError(t, err)
		return out.String()
	}

	report := run(t, false)
	assert.Contains(t, report, "Gone Artist")
	assert.NotContains(t, report, "Kept Artist", "the deletion list holds only what goes")
	assert.NotContains(t, report, "STATE")

	report = run(t, true)
	assert.Contains(t, report, "Kept Artist")
	assert.Contains(t, report, "Gone Artist")
	assert.Contains(t, report, "STATE")
	assert.Contains(t, report, "delete")
	assert.Contains(t, report, "kept, the music server knows it")
}

// -limit stops after the first entries of the list, so a library with thousands of
// leftovers can be looked at in pieces: the server is only asked about the ones that
// are listed, and the run says what it left for the next one.
func TestCleanupBySubsonicLimit(t *testing.T) {
	f := newFixture(t, "Ghost", "Goblin", "Gremlin")
	stub := &serverStub{}

	out, err := f.runLimited(t, "artist", "DELETE\n", stub, 1, 0, 2)
	require.NoError(t, err)

	// the candidates come ordered by listens and name, so the first two are asked
	assert.Equal(t, []string{"Ghost", "Goblin"}, stub.asked)
	assert.Contains(t, out, "at most 2 artists")
	assert.Contains(t, out, "the first 2 artists of 3 artists")
	assert.Contains(t, out, "Deleted 2 artists.")
	assert.Contains(t, out, "1 artist not checked, -limit; run the command again for them.")

	count, err := f.store.Count(`SELECT COUNT(*) FROM artists`)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "more was deleted than -limit allows")
	count, err = f.store.Count(`SELECT COUNT(*) FROM artists WHERE id = $1`, f.artists[2].ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "the artist behind the limit was deleted")
}

// Without -limit nothing is held back, and the run does not mention a limit.
func TestCleanupBySubsonicLimitZeroChecksAll(t *testing.T) {
	f := newFixture(t, "Ghost", "Goblin")
	stub := &serverStub{}

	out, err := f.runLimited(t, "artist", "DELETE\n", stub, 1, 0, 0)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"Ghost", "Goblin"}, stub.asked)
	assert.Contains(t, out, "no limit, all of them")
	assert.NotContains(t, out, "not checked")
}

// A run whose limited candidates are all known still says how many it did not reach,
// instead of ending on "the music server knows all of them".
func TestCleanupBySubsonicLimitCountsWhatItDidNotReach(t *testing.T) {
	f := newFixture(t, "Ghost", "Goblin")
	stub := &serverStub{artists: map[string][]string{"Ghost": {"Ghost"}}}

	out, err := f.runLimited(t, "artist", "DELETE\n", stub, 1, 0, 1)
	require.NoError(t, err)
	assert.Contains(t, out, "The music server knows all of them (1 artist).")
	assert.Contains(t, out, "1 artist not checked, -limit; run the command again for them.")
	assert.NotContains(t, out, "Deleted")
}
