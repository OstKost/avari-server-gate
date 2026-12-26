package http

import (
	"net/http"
)

func (s *Server) handleGetUsage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.UsageCtl == nil {
		writeError(w, http.StatusServiceUnavailable, "USAGE_UNAVAILABLE", "usage counters are unavailable")
		return
	}
	snap, err := s.cfg.UsageCtl.Snapshot(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "USAGE_UNAVAILABLE", "usage counters are unavailable")
		return
	}
	writeJSON(w, http.StatusOK, snap)
}
