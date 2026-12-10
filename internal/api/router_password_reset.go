package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"keryx-server/internal/store"
)

// Public (unauthenticated) password-reset endpoints under
// /api/auth/password-reset/*. Mirror the invitation surface: validate never
// explains WHY a token is invalid, bodies are capped (readJSONBody) and
// rate-limited by the invitation limiter.

// handlePasswordResetValidate reports whether a reset token is still
// redeemable, without revealing why an invalid one failed.
func (s *Server) handlePasswordResetValidate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if strings.TrimSpace(req.Token) == "" {
		errorResponse(w, "Missing token", http.StatusBadRequest)
		return
	}

	reset, err := s.Store.FindPasswordResetByTokenHash(sha256Hex(req.Token))
	if err != nil {
		jsonResponse(w, map[string]bool{"valid": false}, http.StatusOK)
		return
	}

	jsonResponse(w, map[string]any{
		"valid":     true,
		"email":     reset.Email,
		"expiresAt": reset.ExpiresAt,
	}, http.StatusOK)
}

// handlePasswordResetAccept consumes the token and sets the new password,
// killing every existing session via the store's tokenKey rotation.
func (s *Server) handlePasswordResetAccept(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	req.Token = strings.TrimSpace(req.Token)
	req.Password = strings.TrimSpace(req.Password)

	if req.Token == "" || req.Password == "" {
		errorResponse(w, "Missing reset token or password", http.StatusBadRequest)
		return
	}

	if len(req.Password) < 8 {
		errorResponse(w, "Password must be at least 8 characters", http.StatusBadRequest)
		return
	}

	// Serialize the check-then-use sequence so the same reset link can't be
	// consumed by two concurrent requests (same guard as invitations).
	s.invitationMu.Lock()
	defer s.invitationMu.Unlock()

	user, err := s.Store.RedeemPasswordReset(sha256Hex(req.Token), req.Password)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound),
			errors.Is(err, store.ErrPasswordResetUsed),
			errors.Is(err, store.ErrPasswordResetExpired):
			errorResponse(w, "Reset link is invalid, already used or expired", http.StatusBadRequest)
		case errors.Is(err, store.ErrInvalid):
			errorResponse(w, "Password must be at least 8 characters", http.StatusBadRequest)
		default:
			internalError(w, r, "Failed to reset password", err)
		}
		return
	}

	slog.Info("password reset redeemed", "userId", user.ID)
	clearAuthCookie(w, r)
	jsonResponse(w, map[string]any{"email": user.Email}, http.StatusOK)
}

// handleAdminCreatePasswordReset issues a single-use reset link for a user
// and returns the plaintext URL once, for the admin to share out of band
// (same flow as invitations). Only the token hash is stored.
func (s *Server) handleAdminCreatePasswordReset(w http.ResponseWriter, r *http.Request) {
	adminID, _ := userIDFromContext(r)
	userID := r.PathValue("id")

	if _, err := s.Store.GetUserByID(userID); err != nil {
		errorResponse(w, "User not found", http.StatusNotFound)
		return
	}

	rawToken := uuid.New().String() + uuid.New().String()
	reset, err := s.Store.CreatePasswordReset(adminID, userID, sha256Hex(rawToken))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			errorResponse(w, "User not found", http.StatusNotFound)
			return
		}
		internalError(w, r, "Failed to create password reset", err)
		return
	}
	auditLog(r, "password-reset.create", userID)

	resetURL := passwordResetURLFor(s, r, rawToken)
	jsonResponse(w, map[string]any{
		"resetUrl":  resetURL,
		"expiresAt": reset.ExpiresAt,
	}, http.StatusCreated)
}

func passwordResetURLFor(s *Server, r *http.Request, rawToken string) string {
	if base := strings.TrimSuffix(strings.TrimSpace(s.Cfg.AppBaseURL), "/"); base != "" {
		return base + "/reset-password/" + rawToken
	}
	scheme := "http"
	if isSecureRequest(r) {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s/reset-password/%s", scheme, r.Host, rawToken)
}
