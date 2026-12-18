package sqlite

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/db"
)

func apiKeyStore(t *testing.T) (*Sqlite, int32) {
	t.Helper()
	store, err := NewInMemory()
	require.NoError(t, err)
	user, err := store.SaveUser(context.Background(), db.SaveUserOpts{
		Username: "test",
		Password: "hunter2hunter2",
	})
	require.NoError(t, err)
	return store, user.ID
}

func TestSaveApiKeyRejectsKeysBelowTheMinimumLength(t *testing.T) {
	store, userID := apiKeyStore(t)
	for _, key := range []string{"", "short", strings.Repeat("x", db.MinAPIKeyLength-1)} {
		_, err := store.SaveApiKey(context.Background(), db.SaveApiKeyOpts{UserID: userID, Key: key})
		assert.ErrorContains(t, err, "at least 32 characters")
	}

	keys, err := store.GetAllApiKeys(context.Background())
	require.NoError(t, err)
	assert.Empty(t, keys)
}

func TestSaveApiKeyAcceptsTheMinimumLength(t *testing.T) {
	store, userID := apiKeyStore(t)
	key := strings.Repeat("x", db.MinAPIKeyLength)

	saved, err := store.SaveApiKey(context.Background(), db.SaveApiKeyOpts{UserID: userID, Key: key})
	require.NoError(t, err)
	assert.Equal(t, key, saved.Key)
	assert.Len(t, saved.Key, db.MinAPIKeyLength)
}
