package store

import (
	"errors"
	"fmt"
	"log/slog"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// ErrPasswordResetUsed and ErrPasswordResetExpired distinguish the two
// non-not-found ways a reset link can be unredeemable. API handlers map all
// three to the same generic "invalid link" response so they never reveal
// which one applied.
var (
	ErrPasswordResetUsed    = errors.New("password reset already used")
	ErrPasswordResetExpired = errors.New("password reset expired")
)

// DefaultPasswordResetTTL is how long an admin-issued password reset link
// stays redeemable. Single use: marked used before the password change.
const DefaultPasswordResetTTL = 24 * time.Hour

// CreatePasswordReset issues a single-use reset token for an existing user.
// The caller supplies the SHA-256 hash of the plaintext token (only the
// hash is stored); the plaintext is returned once by the API layer in the
// reset URL for the admin to share.
func (s *Store) CreatePasswordReset(createdBy, userID, tokenHash string) (*PasswordResetRecord, error) {
	user, err := s.App.FindRecordById(UsersCollection, userID)
	if err != nil {
		return nil, ErrNotFound
	}
	collection, err := s.App.FindCollectionByNameOrId(PasswordResetsCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("user", userID)
	record.Set("token_hash", tokenHash)
	record.Set("expires_at", time.Now().UTC().Add(DefaultPasswordResetTTL))
	if createdBy != "" {
		record.Set("created_by", createdBy)
	}
	if err := s.App.Save(record); err != nil {
		return nil, fmt.Errorf("save password reset: %w", err)
	}
	return passwordResetFromRecord(record, user.Email()), nil
}

// FindPasswordResetByTokenHash resolves a reset by the hash of its raw
// token. Used and expired links return ErrPasswordResetUsed /
// ErrPasswordResetExpired instead of the record.
func (s *Store) FindPasswordResetByTokenHash(tokenHash string) (*PasswordResetRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(PasswordResetsCollection, "token_hash = {:hash}", dbx.Params{"hash": tokenHash})
	if err != nil {
		return nil, ErrNotFound
	}
	if !record.GetDateTime("used_at").IsZero() {
		return nil, ErrPasswordResetUsed
	}
	if expiresAt := record.GetDateTime("expires_at"); !expiresAt.IsZero() && time.Now().UTC().After(expiresAt.Time()) {
		return nil, ErrPasswordResetExpired
	}
	email := ""
	if user, err := s.App.FindRecordById(UsersCollection, record.GetString("user")); err == nil {
		email = user.Email()
	}
	return passwordResetFromRecord(record, email), nil
}

// RedeemPasswordReset consumes the token and sets the new password. The
// token is marked used BEFORE the change so a failure cannot leave it
// reusable; on user-save failure the mark is rolled back best-effort.
// Sessions are killed via RefreshTokenKey (Keryx has no long-lived worker
// credentials beyond the session JWTs, so tokenKey rotation is the full
// revocation lever).
func (s *Store) RedeemPasswordReset(tokenHash, password string) (*User, error) {
	if len(password) < 8 {
		return nil, ErrInvalid
	}
	reset, err := s.FindPasswordResetByTokenHash(tokenHash)
	if err != nil {
		return nil, err
	}
	record, err := s.App.FindRecordById(PasswordResetsCollection, reset.ID)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("used_at", time.Now().UTC())
	if err := s.App.Save(record); err != nil {
		return nil, fmt.Errorf("mark reset used: %w", err)
	}
	reopen := func() {
		rec, recErr := s.App.FindRecordById(PasswordResetsCollection, reset.ID)
		if recErr != nil {
			slog.Warn("password reset: failed to reload reset for reopen", "err", recErr)
			return
		}
		rec.Set("used_at", "")
		if saveErr := s.App.Save(rec); saveErr != nil {
			slog.Warn("password reset: failed to reopen reset after failed consume", "err", saveErr)
		}
	}
	user, err := s.App.FindRecordById(UsersCollection, reset.UserID)
	if err != nil {
		reopen()
		return nil, ErrNotFound
	}
	user.SetPassword(password)
	user.RefreshTokenKey()
	if err := s.App.Save(user); err != nil {
		reopen()
		return nil, fmt.Errorf("set new password: %w", err)
	}
	out := userFromRecord(user)
	return &out, nil
}

func passwordResetFromRecord(record *core.Record, email string) *PasswordResetRecord {
	out := &PasswordResetRecord{
		ID:        record.Id,
		UserID:    record.GetString("user"),
		Email:     email,
		TokenHash: record.GetString("token_hash"),
		ExpiresAt: record.GetString("expires_at"),
		CreatedBy: record.GetString("created_by"),
		CreatedAt: record.GetString("created"),
	}
	if usedAt := record.GetString("used_at"); usedAt != "" {
		out.UsedAt = &usedAt
	}
	return out
}
