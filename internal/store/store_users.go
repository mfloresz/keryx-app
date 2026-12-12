package store

import (
	"errors"
	"io"
	"path/filepath"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
)

// GetUserByID returns a user by ID.
func (s *Store) GetUserByID(userID string) (*User, error) {
	record, err := s.App.FindRecordById(UsersCollection, userID)
	if err != nil {
		return nil, ErrNotFound
	}
	u := userFromRecord(record)
	return &u, nil
}

// GetUserByEmail returns a user by email address.
func (s *Store) GetUserByEmail(email string) (*User, error) {
	record, err := s.App.FindAuthRecordByEmail(UsersCollection, email)
	if err != nil {
		return nil, ErrNotFound
	}
	u := userFromRecord(record)
	return &u, nil
}

// ListUsers returns all users.
func (s *Store) ListUsers() ([]User, error) {
	records, err := s.App.FindRecordsByFilter(
		UsersCollection,
		"",
		"+created",
		200, 0,
	)
	if err != nil {
		return nil, err
	}
	out := make([]User, 0, len(records))
	for _, r := range records {
		u := userFromRecord(r)
		u.CreatedAt = r.GetString("created")
		u.UpdatedAt = r.GetString("updated")
		out = append(out, u)
	}
	return out, nil
}

// UpdateUserRole changes a user's role. Only admin and user are accepted —
// promotion to admin is an explicit operation, never something a request
// payload can slip past validation.
func (s *Store) UpdateUserRole(userID, role string) error {
	if role != RoleAdmin && role != RoleUser {
		return ErrInvalid
	}
	record, err := s.App.FindRecordById(UsersCollection, userID)
	if err != nil {
		return ErrNotFound
	}
	record.Set("role", role)
	return s.App.Save(record)
}

// RevokeSessions rotates the user's auth tokenKey so every previously issued
// session token stops validating (PocketBase checks the tokenKey claim on
// each auth token).
func (s *Store) RevokeSessions(userID string) error {
	record, err := s.App.FindRecordById(UsersCollection, userID)
	if err != nil {
		return ErrNotFound
	}
	record.RefreshTokenKey()
	return s.App.Save(record)
}

// CountUsers returns the number of registered users.
func (s *Store) CountUsers() (int, error) {
	records, err := s.App.FindRecordsByFilter(UsersCollection, "1=1", "", 200, 0)
	if err != nil {
		return 0, err
	}
	return len(records), nil
}

// CountAdmins returns the number of admin users.
func (s *Store) CountAdmins() (int, error) {
	records, err := s.App.FindRecordsByFilter(
		UsersCollection,
		"role = {:role}",
		"",
		200, 0,
		dbx.Params{"role": RoleAdmin},
	)
	if err != nil {
		return 0, err
	}
	return len(records), nil
}

// UpdateUserName changes a user's display name.
func (s *Store) UpdateUserName(userID, name string) (*User, error) {
	record, err := s.App.FindRecordById(UsersCollection, userID)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("name", name)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	u := userFromRecord(record)
	return &u, nil
}

// UpdateUserAvatar replaces a user's avatar image.
func (s *Store) UpdateUserAvatar(userID string, file *filesystem.File) (*User, error) {
	record, err := s.App.FindRecordById(UsersCollection, userID)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("avatar", file)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	u := userFromRecord(record)
	return &u, nil
}

// RemoveUserAvatar removes a user's avatar image.
func (s *Store) RemoveUserAvatar(userID string) (*User, error) {
	record, err := s.App.FindRecordById(UsersCollection, userID)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("avatar", nil)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	u := userFromRecord(record)
	return &u, nil
}

// GetUserAvatarData returns the avatar bytes and content type for a user.
func (s *Store) GetUserAvatarData(userID string) ([]byte, string, error) {
	record, err := s.App.FindRecordById(UsersCollection, userID)
	if err != nil {
		return nil, "", ErrNotFound
	}
	avatar := record.GetString("avatar")
	if avatar == "" {
		return nil, "", ErrNotFound
	}
	fsys, err := s.App.NewFilesystem()
	if err != nil {
		return nil, "", err
	}
	defer fsys.Close()
	reader, err := fsys.GetReader(record.BaseFilesPath() + "/" + avatar)
	if err != nil {
		return nil, "", err
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, "", err
	}
	mediaType := "image/webp"
	ext := strings.ToLower(filepath.Ext(avatar))
	switch ext {
	case ".jpg", ".jpeg":
		mediaType = "image/jpeg"
	case ".png":
		mediaType = "image/png"
	case ".gif":
		mediaType = "image/gif"
	case ".webp":
		mediaType = "image/webp"
	}
	return data, mediaType, nil
}

// ErrInvalidCurrentPassword is returned when the current password supplied
// to ChangePassword does not match the stored one.
var ErrInvalidCurrentPassword = errors.New("invalid current password")

// ChangePassword changes only the authenticated user's password. tokenKey
// is the key of the session that authenticated the request, rechecked
// inside the transaction so a request authenticated before a concurrent
// password change cannot revive a revoked session. The rotation also
// invalidates every outstanding session token, and any outstanding
// admin-issued password reset links for the user are consumed in the same
// transaction. It returns a fresh token for the calling session; all other
// devices must log in again.
func (s *Store) ChangePassword(userID, tokenKey, currentPassword, newPassword, confirmation string) (string, error) {
	if currentPassword == "" || newPassword == "" || newPassword != confirmation || currentPassword == newPassword || len(newPassword) < 8 || len(newPassword) > 72 {
		return "", ErrInvalid
	}
	err := s.App.RunInTransaction(func(tx core.App) error {
		user, err := tx.FindRecordById(UsersCollection, userID)
		if err != nil {
			return ErrNotFound
		}
		if user.TokenKey() != tokenKey {
			return ErrForbidden
		}
		if !user.ValidatePassword(currentPassword) {
			return ErrInvalidCurrentPassword
		}
		user.SetPassword(newPassword)
		// Apply the collection's actual password policy (min/max/pattern),
		// not just the length checks above.
		if err := user.Collection().Fields.GetByName(core.FieldNamePassword).ValidateValue(tx, user); err != nil {
			return ErrInvalid
		}
		user.RefreshTokenKey()
		if err := tx.Save(user); err != nil {
			return err
		}
		// Outstanding reset links must not restore access after a
		// self-service change. Consume only this user's unused links
		// atomically, always starting at offset zero as each batch leaves
		// the filter.
		for {
			resets, err := tx.FindRecordsByFilter(PasswordResetsCollection, "user = {:user} && used_at = ''", "", 500, 0, dbx.Params{"user": userID})
			if err != nil {
				return err
			}
			if len(resets) == 0 {
				break
			}
			for _, reset := range resets {
				reset.Set("used_at", time.Now().UTC())
				if err := tx.Save(reset); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	record, err := s.App.FindRecordById(UsersCollection, userID)
	if err != nil {
		return "", err
	}
	return record.NewAuthToken()
}
