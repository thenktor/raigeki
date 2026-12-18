package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/thenktor/raigeki/engine/middleware"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

type failingExportStore struct {
	db.DB
}

func (failingExportStore) GetExportPage(context.Context, db.GetExportPageOpts) ([]*db.ExportItem, error) {
	return nil, errors.New("read export page")
}

func TestExportFailureDoesNotReturnPartialDownload(t *testing.T) {
	s := &Server{store: failingExportStore{}}
	req := httptest.NewRequest(http.MethodGet, "/private/export", nil)
	user := &models.User{ID: 1, Username: "admin"}
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserContextKey, user))
	rec := httptest.NewRecorder()

	s.exportData(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if got := rec.Header().Get("Content-Disposition"); got != "" {
		t.Errorf("Content-Disposition = %q, want no download header on failure", got)
	}
	if strings.Contains(rec.Body.String(), `"listens"`) {
		t.Errorf("failed export returned partial JSON: %q", rec.Body.String())
	}
}
