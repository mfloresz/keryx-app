package api

import (
	"bytes"
	"crypto/subtle"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
	"github.com/disintegration/imaging"

	"keryx-server/internal/store"
)

// invitationExpired reports whether an invitation is past its expiry.
// An empty expiry means non-expiring by design; an unparseable one is
// treated as expired (fail-closed) so corrupt data cannot mint a
// never-expiring invitation. Sentinel far-future dates parse fine.
func invitationExpired(inv *store.InvitationRecord) bool {
	if inv == nil || inv.ExpiresAt == "" {
		return false
	}
	sx, err := parseStoredTime(inv.ExpiresAt)
	if err != nil {
		return true
	}
	return time.Now().After(sx)
}

const (
	avatarMaxBytes = 5 << 20
	avatarSize     = 512
	avatarQuality  = 80
)

func optimizeAvatar(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	img = imaging.Fill(img, avatarSize, avatarSize, imaging.Center, imaging.Lanczos)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: avatarQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type registerRequest struct {
	Email      string `json:"email"`
	Password   string `json:"password"`
	Name       string `json:"name"`
	SetupToken string `json:"setupToken"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	req.Email = strings.TrimSpace(req.Email)
	req.Password = strings.TrimSpace(req.Password)

	if req.Email == "" || req.Password == "" {
		errorResponse(w, "Email and password are required", http.StatusBadRequest)
		return
	}

	result, err := s.Store.AuthenticateUser(req.Email, req.Password)
	if err != nil {
		errorResponse(w, "Invalid credentials", http.StatusUnauthorized)
		return
	}

	setAuthCookie(w, r, result.Token)
	jsonResponse(w, result, http.StatusOK)
}

// handleSetupStatus reports whether the instance has no users yet, i.e. the
// first-run setup screen should be shown. Public but rate-limited like
// login; it only reveals a boolean an attacker could infer anyway.
func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	count, err := s.Store.CountUsers()
	if err != nil {
		internalError(w, r, "Failed to check setup status", err)
		return
	}
	jsonResponse(w, map[string]bool{"needsSetup": count == 0}, http.StatusOK)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	req.Email = strings.TrimSpace(req.Email)
	req.Password = strings.TrimSpace(req.Password)
	req.Name = strings.TrimSpace(req.Name)
	req.SetupToken = strings.TrimSpace(req.SetupToken)

	if req.Email == "" || req.Password == "" {
		errorResponse(w, "Email and password are required", http.StatusBadRequest)
		return
	}
	if !validEmail(req.Email) {
		errorResponse(w, "Invalid email address", http.StatusBadRequest)
		return
	}

	// Registration is invite-only. Only the very first user (bootstrap admin)
	// may register without an invitation, and only by presenting the setup
	// token resolved at startup (-bootstrap-secret / BOOTSTRAP_SECRET >
	// <data-dir>/setup.key > generated); after that, use
	// /api/invitations/accept. The mutex closes the race where two concurrent
	// first registrations both observe an empty users table and both become
	// admin.
	s.bootstrapMu.Lock()
	defer s.bootstrapMu.Unlock()

	userCount, err := s.Store.CountUsers()
	if err != nil {
		errorResponse(w, "Failed to check users", http.StatusInternalServerError)
		return
	}
	if userCount > 0 {
		errorResponse(w, "Registration requires an invitation link", http.StatusForbidden)
		return
	}
	if !s.bootstrapSecretMatches(req.SetupToken) {
		errorResponse(w, "A valid setup token is required for the first registration", http.StatusForbidden)
		return
	}

	if len(req.Password) < 8 {
		errorResponse(w, "Password must be at least 8 characters", http.StatusBadRequest)
		return
	}

	// Check if user already exists
	if _, err := s.Store.GetUserByEmail(req.Email); err == nil {
		errorResponse(w, "A user with this email already exists", http.StatusConflict)
		return
	}

	result, err := s.Store.CreateUser(req.Email, req.Password, req.Name)
	if err != nil {
		internalError(w, r, "Failed to create user", err)
		return
	}

	// This user is the first one (bootstrap admin).
	if err := s.Store.UpdateUserRole(result.User.ID, store.RoleAdmin); err == nil {
		result.User.Role = store.RoleAdmin
		s.removeSetupKey()
		// Refresh token to include updated role
		fresh, err := s.Store.RefreshAuth(result.Token)
		if err == nil {
			result = fresh
		}
	}

	setAuthCookie(w, r, result.Token)
	jsonResponse(w, result, http.StatusCreated)
}

// bootstrapSecretMatches reports whether the submitted setup token matches
// the configured one, in constant time. An empty configured secret fails
// closed.
func (s *Server) bootstrapSecretMatches(token string) bool {
	secret := ""
	if s.Cfg != nil {
		secret = s.Cfg.BootstrapSecret
	}
	if secret == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(secret)) == 1
}

// removeSetupKey consumes the bootstrap token once the first admin exists:
// it drops the in-memory secret and deletes the persisted setup.key (if
// any). Best-effort — the admin account already exists, so a removal
// failure is logged, never surfaced to the client. Unaffected: app.key,
// which encrypts provider API keys, is a different secret.
func (s *Server) removeSetupKey() {
	if s.Cfg == nil {
		return
	}
	s.Cfg.BootstrapSecret = ""
	if s.Cfg.DataDir == "" {
		return
	}
	path := filepath.Join(s.Cfg.DataDir, "setup.key")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("failed to remove setup key", "path", path, "err", err)
	}
}

// handleLogout clears the session cookie and rotates the user's auth
// tokenKey, invalidating every outstanding token for the account. JWTs are
// stateless, so per-session revocation isn't possible: logout ends them all.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if token := getBearerToken(r); token != "" {
		if record, err := s.Store.FindAuthRecord(token); err == nil && record != nil {
			if err := s.Store.RevokeSessions(record.Id); err != nil {
				slog.Error("failed to revoke sessions on logout", "err", err, "user", record.Id)
			}
		}
	}
	clearAuthCookie(w, r)
	jsonResponse(w, map[string]bool{"ok": true}, http.StatusOK)
}

func (s *Server) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r)
	if !ok {
		errorResponse(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	user, err := s.Store.GetUserByID(userID)
	if err != nil {
		errorResponse(w, "User not found", http.StatusNotFound)
		return
	}

	jsonResponse(w, user, http.StatusOK)
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r)
	if !ok {
		errorResponse(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	contentType := r.Header.Get("Content-Type")
	if strings.HasPrefix(contentType, "multipart/form-data") {
		// Multipart form: may include name and/or avatar. Cap the whole
		// body (ParseMultipartForm's argument is only maxMemory, not a
		// limit) and reject oversized avatars instead of truncating.
		r.Body = http.MaxBytesReader(w, r.Body, avatarMaxBytes+(1<<20))
		if err := r.ParseMultipartForm(avatarMaxBytes); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				errorResponse(w, "Avatar too large", http.StatusRequestEntityTooLarge)
				return
			}
			errorResponse(w, "Invalid form data", http.StatusBadRequest)
			return
		}

		var user *store.User

		// Update name if provided
		if name := strings.TrimSpace(r.FormValue("name")); name != "" {
			u, err := s.Store.UpdateUserName(userID, name)
			if err != nil {
				errorResponse(w, "Failed to update name", http.StatusInternalServerError)
				return
			}
			user = u
		}

		// Update avatar if provided
		file, _, err := r.FormFile("avatar")
		if err == nil {
			defer file.Close()
			data, err := io.ReadAll(io.LimitReader(file, avatarMaxBytes+1))
			if err != nil {
				errorResponse(w, "Failed to read avatar", http.StatusBadRequest)
				return
			}
			if len(data) > avatarMaxBytes {
				errorResponse(w, "Avatar too large", http.StatusRequestEntityTooLarge)
				return
			}
			optimized, err := optimizeAvatar(data)
			if err != nil {
				errorResponse(w, "Invalid image file", http.StatusBadRequest)
				return
			}
			pbfile, err := filesystem.NewFileFromBytes(optimized, "avatar.jpg")
			if err != nil {
				errorResponse(w, "Invalid file", http.StatusBadRequest)
				return
			}
			u, err := s.Store.UpdateUserAvatar(userID, pbfile)
			if err != nil {
				errorResponse(w, "Failed to update avatar", http.StatusInternalServerError)
				return
			}
			user = u
		} else if r.FormValue("removeAvatar") == "true" {
			u, err := s.Store.RemoveUserAvatar(userID)
			if err != nil {
				errorResponse(w, "Failed to remove avatar", http.StatusInternalServerError)
				return
			}
			user = u
		}

		// If no user was returned, fetch current
		if user == nil {
			u, err := s.Store.GetUserByID(userID)
			if err != nil {
				errorResponse(w, "User not found", http.StatusNotFound)
				return
			}
			user = u
		}

		jsonResponse(w, user, http.StatusOK)
		return
	}

	// JSON fallback: only name update
	var req struct {
		Name string `json:"name,omitempty"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		errorResponse(w, "Name is required", http.StatusBadRequest)
		return
	}

	user, err := s.Store.UpdateUserName(userID, req.Name)
	if err != nil {
		errorResponse(w, "Failed to update profile", http.StatusInternalServerError)
		return
	}

	jsonResponse(w, user, http.StatusOK)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	userID, ok := userIDFromContext(r)
	if !ok {
		errorResponse(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	var req struct {
		CurrentPassword    string `json:"currentPassword"`
		NewPassword        string `json:"newPassword"`
		NewPasswordConfirm string `json:"newPasswordConfirm"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	req.CurrentPassword = strings.TrimSpace(req.CurrentPassword)
	req.NewPassword = strings.TrimSpace(req.NewPassword)
	req.NewPasswordConfirm = strings.TrimSpace(req.NewPasswordConfirm)

	if req.CurrentPassword == "" || req.NewPassword == "" || req.NewPasswordConfirm == "" {
		errorResponse(w, "Current, new and confirming passwords are required", http.StatusBadRequest)
		return
	}

	// The tokenKey recheck inside the store transaction prevents a request
	// authenticated before a concurrent password change from reviving a
	// revoked session.
	tokenKey, _ := r.Context().Value(contextKeyUserTokenKey).(string)
	token, err := s.Store.ChangePassword(userID, tokenKey, req.CurrentPassword, req.NewPassword, req.NewPasswordConfirm)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrInvalidCurrentPassword):
			errorResponse(w, "Current password is incorrect", http.StatusForbidden)
		case errors.Is(err, store.ErrInvalid):
			errorResponse(w, "New password must be at least 8 characters, different from the current one, and match its confirmation", http.StatusBadRequest)
		case errors.Is(err, store.ErrForbidden), errors.Is(err, store.ErrNotFound):
			errorResponse(w, "Session is no longer valid, sign in again", http.StatusUnauthorized)
		default:
			internalError(w, r, "Failed to change password", err)
		}
		return
	}

	// The tokenKey rotation revoked every existing session, including this
	// one; re-issue a fresh token in the session cookie so the current device
	// stays logged in (tokens never travel in JSON bodies).
	setAuthCookie(w, r, token)
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

func (s *Server) handleGetAvatar(w http.ResponseWriter, r *http.Request) {
	userID := r.PathValue("id")
	if userID == "" {
		errorResponse(w, "User ID is required", http.StatusBadRequest)
		return
	}

	data, mediaType, err := s.Store.GetUserAvatarData(userID)
	if err != nil {
		// Return 204 No Content when no avatar is set
		w.WriteHeader(http.StatusNoContent)
		return
	}

	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}

func (s *Server) handleInvitationValidate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.Token == "" {
		errorResponse(w, "Missing token", http.StatusBadRequest)
		return
	}

	tokenHash := sha256Hex(req.Token)
	invitation, err := s.Store.GetInvitationByTokenHash(tokenHash)
	if err != nil {
		jsonResponse(w, map[string]bool{"valid": false}, http.StatusOK)
		return
	}

	if invitation.UsedAt != nil || invitationExpired(invitation) {
		jsonResponse(w, map[string]bool{"valid": false}, http.StatusOK)
		return
	}

	jsonResponse(w, map[string]any{
		"valid":     true,
		"email":     invitation.Email,
		"role":      invitation.Role,
		"expiresAt": invitation.ExpiresAt,
		"modelIds":  invitation.InitialModelAccess,
	}, http.StatusOK)
}

func (s *Server) handleInvitationAccept(w http.ResponseWriter, r *http.Request) {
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
		errorResponse(w, "Missing invitation token or password", http.StatusBadRequest)
		return
	}

	if len(req.Password) < 8 {
		errorResponse(w, "Password must be at least 8 characters", http.StatusBadRequest)
		return
	}

	// Serialize the check-then-use sequence so the same invitation can't be
	// consumed by two concurrent requests.
	s.invitationMu.Lock()
	defer s.invitationMu.Unlock()

	tokenHash := sha256Hex(req.Token)
	invitation, err := s.Store.GetInvitationByTokenHash(tokenHash)
	if err != nil {
		errorResponse(w, "Invitation is invalid or expired", http.StatusBadRequest)
		return
	}

	if invitation.UsedAt != nil {
		errorResponse(w, "Invitation has already been used", http.StatusBadRequest)
		return
	}

	if invitationExpired(invitation) {
		errorResponse(w, "Invitation is invalid or expired", http.StatusBadRequest)
		return
	}

	if _, err := s.Store.GetUserByEmail(invitation.Email); err == nil {
		errorResponse(w, "A user with this email already exists", http.StatusConflict)
		return
	}

	result, err := s.Store.CreateUser(invitation.Email, req.Password, "")
	if err != nil {
		internalError(w, r, "Failed to create user", err)
		return
	}

	// Set the role chosen at invitation time (defaults to member). These
	// steps are part of accepting the invitation: failing any of them is
	// reported as an error instead of silently succeeding with the wrong
	// role, missing model access, or a still-reusable invitation. The
	// user row already exists at this point, so an admin can repair it.
	if invitation.Role != "" {
		if err := s.Store.UpdateUserRole(result.User.ID, invitation.Role); err != nil {
			internalError(w, r, "Failed to set user role", err)
			return
		}
	}

	// Set initial model access if configured
	if len(invitation.InitialModelAccess) > 0 {
		if err := s.Store.SetUserModelAccess(result.User.ID, invitation.InitialModelAccess); err != nil {
			internalError(w, r, "Failed to set user model access", err)
			return
		}
	}

	// Mark invitation as used (with the actual time, not the creation date).
	if err := s.Store.MarkInvitationUsed(invitation.ID, time.Now().UTC().Format("2006-01-02 15:04:05.000Z")); err != nil {
		internalError(w, r, "Failed to mark invitation as used", err)
		return
	}

	jsonResponse(w, map[string]any{
		"success": true,
		"email":   invitation.Email,
	}, http.StatusOK)
}
