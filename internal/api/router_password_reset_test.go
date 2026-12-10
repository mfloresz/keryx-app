package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"keryx-server/internal/store"
)

func mustJSON(t *testing.T, body []byte, out any) {
	t.Helper()
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("decode response %q: %v", body, err)
	}
}

func adminUser(t *testing.T, env *apiTestEnv, email string) *store.AuthResult {
	t.Helper()
	admin := testUser(t, env, email)
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	return admin
}

func TestPasswordResetLifecycle(t *testing.T) {
	env := newAPITestEnv(t)
	admin := adminUser(t, env, "admin@example.com")
	bob := testUser(t, env, "bob@example.com")

	created := doJSONRequest(t, env.handler, "POST", "/api/admin/users/"+bob.User.ID+"/password-resets", admin.Token, map[string]any{})
	assertStatus(t, created, http.StatusCreated)
	var out struct {
		ResetURL string `json:"resetUrl"`
	}
	mustJSON(t, created.Body.Bytes(), &out)
	idx := strings.LastIndex(out.ResetURL, "/reset-password/")
	if idx < 0 {
		t.Fatalf("reset URL missing token: %q", out.ResetURL)
	}
	rawToken := out.ResetURL[idx+len("/reset-password/"):]

	validate := doJSONRequest(t, env.handler, "POST", "/api/auth/password-reset/validate", "", map[string]any{"token": rawToken})
	assertStatus(t, validate, http.StatusOK)
	var validated struct {
		Valid bool   `json:"valid"`
		Email string `json:"email"`
	}
	mustJSON(t, validate.Body.Bytes(), &validated)
	if !validated.Valid || validated.Email != "bob@example.com" {
		t.Fatalf("expected valid reset for bob@example.com, got %+v", validated)
	}

	accept := doJSONRequest(t, env.handler, "POST", "/api/auth/password-reset/accept", "", map[string]any{
		"token": rawToken, "password": "newsecret456",
	})
	assertStatus(t, accept, http.StatusOK)

	// Old password stops working, new one works.
	if _, err := env.store.AuthenticateUser("bob@example.com", "secret123"); err == nil {
		t.Fatal("old password still authenticates after reset")
	}
	if _, err := env.store.AuthenticateUser("bob@example.com", "newsecret456"); err != nil {
		t.Fatalf("login with reset password: %v", err)
	}

	// Old session was killed by the tokenKey rotation.
	assertStatus(t, doJSONRequest(t, env.handler, "GET", "/api/auth/me", bob.Token, nil), http.StatusUnauthorized)

	// Single use: a second accept (and validate) fail.
	reuse := doJSONRequest(t, env.handler, "POST", "/api/auth/password-reset/accept", "", map[string]any{
		"token": rawToken, "password": "another12345",
	})
	assertStatus(t, reuse, http.StatusBadRequest)

	revalidate := doJSONRequest(t, env.handler, "POST", "/api/auth/password-reset/validate", "", map[string]any{"token": rawToken})
	assertStatus(t, revalidate, http.StatusOK)
	var revalidated struct {
		Valid bool `json:"valid"`
	}
	mustJSON(t, revalidate.Body.Bytes(), &revalidated)
	if revalidated.Valid {
		t.Fatal("used reset token still validates")
	}
}

func TestPasswordResetUnknownUser(t *testing.T) {
	env := newAPITestEnv(t)
	admin := adminUser(t, env, "admin@example.com")

	created := doJSONRequest(t, env.handler, "POST", "/api/admin/users/nonexistentid00/password-resets", admin.Token, map[string]any{})
	assertStatus(t, created, http.StatusNotFound)
}

func TestChangePasswordValidation(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "passwd@example.com")

	cases := []struct {
		name string
		body map[string]string
		want int
	}{
		{
			name: "wrong confirmation",
			body: map[string]string{
				"currentPassword": "secret123", "newPassword": "newsecret456", "newPasswordConfirm": "different456",
			},
			want: http.StatusBadRequest,
		},
		{
			name: "new equals current",
			body: map[string]string{
				"currentPassword": "secret123", "newPassword": "secret123", "newPasswordConfirm": "secret123",
			},
			want: http.StatusBadRequest,
		},
		{
			name: "missing confirmation",
			body: map[string]string{
				"currentPassword": "secret123", "newPassword": "newsecret456",
			},
			want: http.StatusBadRequest,
		},
		{
			name: "wrong current password",
			body: map[string]string{
				"currentPassword": "notsecret123", "newPassword": "newsecret456", "newPasswordConfirm": "newsecret456",
			},
			want: http.StatusForbidden,
		},
		{
			name: "over bcrypt limit",
			body: map[string]string{
				"currentPassword": "secret123", "newPassword": strings.Repeat("a", 73), "newPasswordConfirm": strings.Repeat("a", 73),
			},
			want: http.StatusBadRequest,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertStatus(t, doJSONRequest(t, env.handler, "POST", "/api/auth/password", u.Token, tc.body), tc.want)
		})
	}

	// None of the rejected attempts changed the password.
	if _, err := env.store.AuthenticateUser("passwd@example.com", "secret123"); err != nil {
		t.Fatalf("password changed by a rejected attempt: %v", err)
	}
}

// A self-service password change must consume the user's outstanding
// admin-issued reset links (and only theirs), so a leaked link cannot
// restore access after the owner already changed their password.
func TestChangePasswordConsumesOwnResetLinks(t *testing.T) {
	env := newAPITestEnv(t)
	alice := testUser(t, env, "alice@example.com")
	bob := testUser(t, env, "bob@example.com")

	if _, err := env.store.CreatePasswordReset("", alice.User.ID, sha256Hex("alice-reset-token")); err != nil {
		t.Fatalf("create alice reset: %v", err)
	}
	if _, err := env.store.CreatePasswordReset("", bob.User.ID, sha256Hex("bob-reset-token")); err != nil {
		t.Fatalf("create bob reset: %v", err)
	}

	assertStatus(t, doJSONRequest(t, env.handler, "POST", "/api/auth/password", alice.Token, map[string]string{
		"currentPassword":    "secret123",
		"newPassword":        "newsecret456",
		"newPasswordConfirm": "newsecret456",
	}), http.StatusOK)

	// Alice's link is dead.
	accept := doJSONRequest(t, env.handler, "POST", "/api/auth/password-reset/accept", "", map[string]any{
		"token": "alice-reset-token", "password": "reset-secret789",
	})
	assertStatus(t, accept, http.StatusBadRequest)

	// Bob's link is untouched.
	validate := doJSONRequest(t, env.handler, "POST", "/api/auth/password-reset/validate", "", map[string]any{"token": "bob-reset-token"})
	assertStatus(t, validate, http.StatusOK)
	var validated struct {
		Valid bool `json:"valid"`
	}
	mustJSON(t, validate.Body.Bytes(), &validated)
	if !validated.Valid {
		t.Fatal("bob's reset link was consumed by alice's password change")
	}
}
