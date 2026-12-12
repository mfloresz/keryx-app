package api

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"keryx-server/internal/ai"
)

// Daily token quota: the admin UI setting (persisted in DB) wins when
// present; the DAILY_TOKEN_QUOTA env var is the fallback. 0 = unlimited.
// Checked before a stream starts, recorded after it ends (including
// delegated sub-agent usage). Accounting is approximate by design (see
// store_usage.go).

func (s *Server) dailyQuotaLimit() int64 {
	tokens, configured, err := s.Store.GetDailyQuota()
	if err != nil {
		slog.Warn("daily quota: failed to read configured quota; falling back to env", "err", err)
	} else if configured {
		return tokens
	}
	if s.Cfg != nil {
		return s.Cfg.DailyTokenQuota
	}
	return 0
}

func (s *Server) dailyQuotaExceeded(userID string) bool {
	limit := s.dailyQuotaLimit()
	if limit <= 0 || userID == "" {
		return false
	}
	used, err := s.Store.GetUserTokensToday(userID)
	if err != nil {
		// Fail-open by design (see header), but observable: a broken usage
		// store must not silently disable the quota.
		slog.Warn("daily quota: failed to read today's usage; treating as not exceeded", "err", err, "user", userID)
		return false
	}
	return used >= limit
}

// recordRunUsage accounts a finished run: it adds the tokens to the
// caller's daily quota and stores the breakdown as the chat's last usage
// (when a chat is attached) for the title bar's context display, along
// with the context window size the run targeted so the frontend can
// show usage as a percentage. Both writes are best-effort — a failure
// must never fail a completed turn.
func (s *Server) recordRunUsage(chatID, userID string, usage ai.Usage, contextLimitTokens int) {
	total := int64(usage.InputTokens + usage.OutputTokens)
	if total <= 0 || userID == "" {
		return
	}
	if err := s.Store.AddUserUsage(userID, total); err != nil {
		slog.Error("daily quota: failed to record run usage", "err", err, "user", userID, "tokens", total)
	}
	if chatID == "" {
		return
	}
	raw, err := json.Marshal(struct {
		ai.Usage
		ContextLimitTokens int `json:"contextLimitTokens,omitempty"`
	}{Usage: usage, ContextLimitTokens: contextLimitTokens})
	if err != nil {
		slog.Error("daily quota: failed to encode run usage for chat", "err", err, "chat", chatID)
		return
	}
	if _, err := s.Store.UpdateChatLastUsage(chatID, userID, raw); err != nil {
		slog.Error("daily quota: failed to store last usage on chat", "err", err, "chat", chatID, "user", userID)
	}
}

// handleGetUsageToday reports the caller's token usage today and the
// configured quota (0 = unlimited) for display in the UI.
func (s *Server) handleGetUsageToday(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	used, err := s.Store.GetUserTokensToday(userID)
	if err != nil {
		slog.Warn("daily quota: failed to read today's usage for display", "err", err, "user", userID)
	}
	jsonResponse(w, map[string]any{"tokens": used, "quota": s.dailyQuotaLimit()}, http.StatusOK)
}

// handleAdminGetDailyQuota reports the effective daily quota and where it
// comes from (database setting or environment fallback).
func (s *Server) handleAdminGetDailyQuota(w http.ResponseWriter, r *http.Request) {
	_, configured, qerr := s.Store.GetDailyQuota()
	if qerr != nil {
		slog.Warn("daily quota: failed to read configured quota", "err", qerr)
	}
	source := "environment"
	if configured {
		source = "database"
	}
	var envTokens int64
	if s.Cfg != nil {
		envTokens = s.Cfg.DailyTokenQuota
	}
	jsonResponse(w, map[string]any{
		"tokens":    s.dailyQuotaLimit(),
		"source":    source,
		"envTokens": envTokens,
	}, http.StatusOK)
}

// handleAdminSetDailyQuota persists the daily quota (0 = unlimited).
func (s *Server) handleAdminSetDailyQuota(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tokens *int64 `json:"tokens"`
	}
	if err := readJSONBody(r, &req); err != nil || req.Tokens == nil {
		errorResponse(w, "Invalid request body (tokens required)", http.StatusBadRequest)
		return
	}
	if *req.Tokens < 0 || *req.Tokens > 1_000_000_000_000 {
		errorResponse(w, "Invalid tokens (0..1000000000000)", http.StatusBadRequest)
		return
	}
	if err := s.Store.UpsertDailyQuota(*req.Tokens); err != nil {
		internalError(w, r, "Failed to save daily quota", err)
		return
	}
	auditLog(r, "daily_quota.set", "", "tokens", *req.Tokens)
	s.handleAdminGetDailyQuota(w, r)
}
