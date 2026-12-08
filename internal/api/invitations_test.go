package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"keryx-server/internal/store"
)

// Creating an invitation must return a usable link: the admin UI displays
// invitationUrl verbatim, so it has to carry the raw token (the regression
// where the UI read `url`/`token` fields the API never sent produced a bare
// "/invite/" link that 404s).
func TestAdminCreateInvitationReturnsUsableLink(t *testing.T) {
	env := newAPITestEnv(t)
	admin := testUser(t, env, "inv-admin@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	// Re-authenticate so the token carries the admin role claim resolution
	// from the store (role is read from the record, but keep it simple).
	fresh, err := env.store.AuthenticateUser("inv-admin@example.com", "secret123")
	if err != nil {
		t.Fatalf("re-authenticate admin: %v", err)
	}

	rec := doJSONRequest(t, env.handler, "POST", "/api/admin/invitations", fresh.Token,
		map[string]string{"email": "Invited@Example.com", "role": "user"})
	assertStatus(t, rec, http.StatusOK)

	var payload struct {
		Invitation struct {
			Email string `json:"email"`
			Role  string `json:"role"`
		} `json:"invitation"`
		InvitationURL string `json:"invitationUrl"`
		Token         string `json:"token"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&payload); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if payload.Token == "" {
		t.Fatal("create response missing token")
	}
	if !strings.HasSuffix(payload.InvitationURL, "/invite/"+payload.Token) {
		t.Fatalf("invitationUrl %q does not end with /invite/<token>", payload.InvitationURL)
	}
	if payload.Invitation.Email != "invited@example.com" {
		t.Fatalf("invitation email = %q, want invited@example.com", payload.Invitation.Email)
	}

	// The token in the link must be the one the public validate endpoint
	// accepts, i.e. the link actually activates the invitation flow.
	rec = doJSONRequest(t, env.handler, "POST", "/api/invitations/validate", "",
		map[string]string{"token": payload.Token})
	assertStatus(t, rec, http.StatusOK)
	var validity struct {
		Valid bool   `json:"valid"`
		Email string `json:"email"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&validity); err != nil {
		t.Fatalf("decode validate response: %v", err)
	}
	if !validity.Valid || validity.Email != "invited@example.com" {
		t.Fatalf("validate(token) = %+v, want valid invited@example.com", validity)
	}
}
