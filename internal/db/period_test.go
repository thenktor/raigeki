package db_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thenktor/raigeki/internal/db"
)

func TestPeriodUnset(t *testing.T) {
	var p db.Period
	require.True(t, p.IsZero())
}
