package api

import (
	"log/slog"
	"net/http"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// compactionThreshold returns the configured compaction trigger fraction
// for chat runs, or the provider default when unset.
func (s *Server) compactionThreshold() float64 {
	pct, err := s.Store.GetCompactionThresholdPct()
	if err != nil {
		slog.Warn("context policy: failed to read compaction threshold; using default", "err", err)
		return ai.DefaultCompactionThreshold
	}
	return float64(pct) / 100
}

// handleAdminGetContextPolicy reports the effective compaction threshold.
func (s *Server) handleAdminGetContextPolicy(w http.ResponseWriter, r *http.Request) {
	pct, err := s.Store.GetCompactionThresholdPct()
	if err != nil {
		internalError(w, r, "Failed to load context policy", err)
		return
	}
	jsonResponse(w, map[string]any{"thresholdPct": pct}, http.StatusOK)
}

// handleAdminSetContextPolicy persists the compaction threshold percent.
func (s *Server) handleAdminSetContextPolicy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ThresholdPct *int `json:"thresholdPct"`
	}
	if err := readJSONBody(r, &req); err != nil || req.ThresholdPct == nil {
		errorResponse(w, "Invalid request body (thresholdPct required)", http.StatusBadRequest)
		return
	}
	if *req.ThresholdPct < store.MinCompactionThresholdPct || *req.ThresholdPct > store.MaxCompactionThresholdPct {
		errorResponse(w, "Invalid thresholdPct (50..95)", http.StatusBadRequest)
		return
	}
	if err := s.Store.SetCompactionThresholdPct(*req.ThresholdPct); err != nil {
		internalError(w, r, "Failed to save context policy", err)
		return
	}
	auditLog(r, "context_policy.set", "", "threshold_pct", *req.ThresholdPct)
	s.handleAdminGetContextPolicy(w, r)
}
