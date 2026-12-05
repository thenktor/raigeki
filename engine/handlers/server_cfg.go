package handlers

import (
	"net/http"

	"github.com/thenktor/raigeki/internal/cfg"
	"github.com/thenktor/raigeki/internal/utils"
)

type ServerConfig struct {
	DefaultTheme string `json:"default_theme"`
}

func GetCfgHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		utils.WriteJSON(w, http.StatusOK, ServerConfig{DefaultTheme: cfg.DefaultTheme()})
	}
}
