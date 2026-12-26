package api

import (
	"context"
	"net/http"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/fr24"
)

func (s *Server) fr24Routes(read, admin func(string, http.HandlerFunc)) {
	if s.x.FR24 == nil {
		return
	}
	read("GET /api/fr24", s.handleFR24Status)
	admin("POST /api/fr24/install", s.handleFR24Install)
	admin("POST /api/fr24/uninstall", s.handleFR24Uninstall)
	admin("POST /api/fr24/import-key", s.handleFR24ImportKey)
	admin("POST /api/fr24/restart", s.handleFR24Restart)
}

func (s *Server) handleFR24Status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.x.FR24.Status())
}

func (s *Server) handleFR24Install(w http.ResponseWriter, r *http.Request) {
	if err := s.x.FR24.StartInstall(context.Background()); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.x.FR24.Status())
}

func (s *Server) handleFR24Uninstall(w http.ResponseWriter, r *http.Request) {
	if err := s.x.FR24.Uninstall(); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if s.orch.Status().Mode == "adsb" {
		s.orch.Restart()
	}
	writeJSON(w, http.StatusOK, s.x.FR24.Status())
}

func (s *Server) handleFR24ImportKey(w http.ResponseWriter, r *http.Request) {
	key, err := fr24.ImportKeyFromINI(s.x.FR24.ConfigPath())
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if err := s.cfg.Update(func(c *config.Config) {
		c.FR24.Key = key
	}); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	s.x.FR24.Wake()
	writeJSON(w, http.StatusOK, s.x.FR24.Status())
}

func (s *Server) handleFR24Restart(w http.ResponseWriter, r *http.Request) {
	s.x.FR24.Wake()
	writeJSON(w, http.StatusOK, s.x.FR24.Status())
}
