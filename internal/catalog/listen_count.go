package catalog

import (
	"context"
	"fmt"

	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
)

// ValidateListenCounts checks that tracks.listen_count still says how many
// listens each track has, and repairs the rows that do not. The triggers keep
// the counter right, so a difference means a bug or a hand edit in the database:
// worth a warning, not just a silent fix.
//
// The check is cheap — two aggregates — and only the repair walks the tracks, so
// it can run on every start and periodically.
func ValidateListenCounts(ctx context.Context, store db.DB) error {
	l := logger.FromContext(ctx)

	counted, total, err := store.ListenCountTotals(ctx)
	if err != nil {
		return fmt.Errorf("ValidateListenCounts: %w", err)
	}
	if counted == total {
		l.Debug().Msgf("ValidateListenCounts: %d listens, the counters agree", total)
		return nil
	}

	l.Warn().Msgf("ValidateListenCounts: the counters say %d listens, there are %d; repairing", counted, total)
	repaired, err := store.RepairListenCounts(ctx)
	if err != nil {
		return fmt.Errorf("ValidateListenCounts: repair: %w", err)
	}
	l.Warn().Msgf("ValidateListenCounts: repaired %d tracks", repaired)
	return nil
}
