package api

import (
	"net/http"

	"keryx-server/internal/ai"
)

// Daily token quota (DAILY_TOKEN_QUOTA env, 0 = unlimited): checked before
// a stream starts, recorded after it ends (including delegated sub-agent
// usage). Accounting is approximate by design (see store_usage.go).

func (s *Server) dailyQuotaExceeded(userID string) bool {
	if s.Cfg == nil || s.Cfg.DailyTokenQuota <= 0 || userID == "" {
		return false
	}
	used, err := s.Store.GetUserTokensToday(userID)
	return err == nil && used >= s.Cfg.DailyTokenQuota
}

func (s *Server) recordRunUsage(userID string, usage ai.Usage) {
	total := int64(usage.InputTokens + usage.OutputTokens)
	if total <= 0 || userID == "" {
		return
	}
	_ = s.Store.AddUserUsage(userID, total)
}

// handleGetUsageToday reports the caller's token usage today and the
// configured quota (0 = unlimited) for display in the UI.
func (s *Server) handleGetUsageToday(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	used, _ := s.Store.GetUserTokensToday(userID)
	var quota int64
	if s.Cfg != nil {
		quota = s.Cfg.DailyTokenQuota
	}
	jsonResponse(w, map[string]any{"tokens": used, "quota": quota}, http.StatusOK)
}
