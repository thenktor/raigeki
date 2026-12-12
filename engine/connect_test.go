package engine

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/db/sqlite"
)

func testLogger() *zerolog.Logger {
	l := zerolog.Nop()
	return &l
}

// A database that belongs to another user does not change no matter how often it
// is opened, so the start stops instead of waiting five seconds at a time.
func TestRetryConnectStopsOnAWrongOwner(t *testing.T) {
	calls := 0
	open := func() (db.DB, error) {
		calls++
		return nil, sqlite.ErrWrongOwner
	}

	started := time.Now()
	_, err := retryConnect(testLogger(), make(chan os.Signal, 1), time.Hour, open)

	require.Error(t, err)
	assert.ErrorIs(t, err, sqlite.ErrWrongOwner)
	assert.Equal(t, 1, calls, "the owner cannot change, so a second attempt is pointless")
	assert.Less(t, time.Since(started), time.Second, "the start must not wait")
}

// A shutdown signal ends the wait: retrying a locked database is fine, ignoring
// Ctrl-C is not.
func TestRetryConnectStopsOnSignal(t *testing.T) {
	quit := make(chan os.Signal, 1)
	open := func() (db.DB, error) { return nil, errors.New("database is locked") }

	done := make(chan error, 1)
	go func() {
		_, err := retryConnect(testLogger(), quit, time.Hour, open)
		done <- err
	}()

	quit <- syscall.SIGTERM

	select {
	case err := <-done:
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stopped while waiting")
	case <-time.After(2 * time.Second):
		t.Fatal("the retry loop ignored the shutdown signal")
	}
}

// A failure a wait can cure is retried: the mount comes up, the copy ends.
func TestRetryConnectKeepsTryingATransientFailure(t *testing.T) {
	calls := 0
	open := func() (db.DB, error) {
		calls++
		if calls < 3 {
			return nil, errors.New("unable to open database file")
		}
		return nil, nil
	}

	store, err := retryConnect(testLogger(), make(chan os.Signal, 1), time.Millisecond, open)

	require.NoError(t, err)
	assert.Nil(t, store)
	assert.Equal(t, 3, calls)
}
