package handlers

import (
	"net/http"

	"github.com/thenktor/raigeki/engine/middleware"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/export"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/utils"
)

func ExportHandler(store db.ExportStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="raigeki_export.json"`)
		ctx := r.Context()
		l := logger.FromContext(ctx)
		l.Debug().Msg("ExportHandler: Received request for export file")
		u := middleware.GetUserFromContext(ctx)
		if u == nil {
			l.Debug().Msg("ExportHandler: Unauthorized access")
			utils.WriteError(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		err := export.ExportData(ctx, u, store, w)
		if err != nil {
			l.Err(err).Msg("ExportHandler: Failed to create export file")
			utils.WriteError(w, "failed to create export file", http.StatusInternalServerError)
			return
		}
	}
}
