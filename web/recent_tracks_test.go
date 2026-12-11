package web

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/thenktor/raigeki/internal/models"
)

// playingTrack is a track of 200 s, which is how far back a listen may lie and
// still belong to the play that is running.
func playingTrack() *models.Track {
	return &models.Track{
		ID:       1,
		Title:    "Test Track",
		Duration: 200,
		Artists:  []models.SimpleArtist{{ID: 7, Name: "Test Artist"}},
	}
}

func listenRowOf(id int32, title, artist string, ago time.Duration) listenRow {
	return listenRow{
		TrackID: id,
		Track:   title,
		Artists: []artistLink{{Name: artist}},
		When:    time.Now().Add(-ago),
	}
}

// A client sends the listen of a play half way through, so the same play is on
// the list twice while it runs: live on top and dated underneath.
func TestWithoutThisPlayHidesTheListenOfTheRunningPlay(t *testing.T) {
	rows := []listenRow{
		listenRowOf(1, "Test Track", "Test Artist", 30*time.Second),
		listenRowOf(2, "Other Track", "Test Artist", 10*time.Minute),
	}
	got := withoutThisPlay(rows, playingTrack())
	assert.Len(t, got, 1, "the listen of the running play is hidden, the other listen stays")
	assert.Equal(t, int32(2), got[0].TrackID)
}

// The play before this one ended more than a track length ago, so its listen is
// a different play of the same track and belongs in the list.
func TestWithoutThisPlayKeepsAnEarlierPlayOfTheSameTrack(t *testing.T) {
	rows := []listenRow{listenRowOf(1, "Test Track", "Test Artist", 500*time.Second)}
	assert.Len(t, withoutThisPlay(rows, playingTrack()), 1)
}

// A track played twice in a row: the listen of the play that just ended and the
// listen of the play that is running both fit in one track length. The older one
// is history the reader keeps, the newer one belongs to the play on top.
func TestWithoutThisPlayKeepsThePlayBeforeASeamlessRepeat(t *testing.T) {
	rows := []listenRow{
		listenRowOf(1, "Test Track", "Test Artist", 20*time.Second),
		listenRowOf(1, "Test Track", "Test Artist", 150*time.Second),
	}
	got := withoutThisPlay(rows, playingTrack())
	if assert.Len(t, got, 1, "the repeat hides one listen, not both") {
		assert.WithinDuration(t, got[0].When, rows[1].When, time.Second,
			"the older play stays visible")
	}
}

// Repeated three times in a row: still one row hidden, the newest.
func TestWithoutThisPlayHidesOneRowOfManyRepeats(t *testing.T) {
	rows := []listenRow{
		listenRowOf(1, "Test Track", "Test Artist", 10*time.Second),
		listenRowOf(1, "Test Track", "Test Artist", 25*time.Second),
		listenRowOf(1, "Test Track", "Test Artist", 40*time.Second),
	}
	got := withoutThisPlay(rows, playingTrack())
	if assert.Len(t, got, 2) {
		assert.WithinDuration(t, rows[1].When, got[0].When, time.Second)
		assert.WithinDuration(t, rows[2].When, got[1].When, time.Second)
	}
}

// A client that sends playing_now without a release name gets its track filed
// under a release named after the track; the listen it sends later carries the
// release and lands on another track. Two ids, one play.
func TestWithoutThisPlayHidesTheListenUnderAnotherTrackID(t *testing.T) {
	rows := []listenRow{listenRowOf(99, "Test Track", "Test Artist", 20*time.Second)}
	assert.Empty(t, withoutThisPlay(rows, playingTrack()),
		"artist and title identify the play when the ids differ")
}

// Same title, other artist: a different track, however recent.
func TestWithoutThisPlayKeepsTheListenOfAnotherArtist(t *testing.T) {
	rows := []listenRow{listenRowOf(99, "Test Track", "Other Artist", 20*time.Second)}
	assert.Len(t, withoutThisPlay(rows, playingTrack()), 1)
}

// Without a duration the entry lives for memkv's default, so that is how far
// back a listen still counts as part of the play.
func TestWithoutThisPlayFallsBackToTheEntryLifetime(t *testing.T) {
	track := playingTrack()
	track.Duration = 0
	rows := []listenRow{listenRowOf(1, "Test Track", "Test Artist", 5*time.Minute)}
	assert.Empty(t, withoutThisPlay(rows, track))
}
