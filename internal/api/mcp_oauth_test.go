package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"keryx-server/internal/store"
)

// fakeOAuthAS is a minimal MCP authorization server + resource server pair
// speaking the real discovery/DCR/authorize/token endpoints, enough to run
// the SDK's AuthorizationCodeHandler end to end locally.
type fakeOAuthAS struct {
	ts    *httptest.Server
	inner http.Handler

	mu          sync.Mutex
	challenge   string
	redirectURI string
	// omitRefresh makes the token endpoint issue an access-token-only
	// response (no refresh_token, no expires_in), like MakeBox does.
	omitRefresh bool
}

func (f *fakeOAuthAS) base(r *http.Request) string { return "http://" + r.Host }

func (f *fakeOAuthAS) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func newFakeOAuthAS(t *testing.T) *fakeOAuthAS {
	t.Helper()
	f := &fakeOAuthAS{}

	echo := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "fake", Version: "1"}, nil)
	echo.AddTool(&sdkmcp.Tool{
		Name:        "echo",
		Description: "Echo back",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`),
	}, func(_ context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		text := ""
		var args map[string]any
		if err := json.Unmarshal(req.Params.Arguments, &args); err == nil {
			if v, ok := args["text"].(string); ok {
				text = v
			}
		}
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "echoed: " + text}},
		}, nil
	})
	f.inner = sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return echo }, &sdkmcp.StreamableHTTPOptions{JSONResponse: true})

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good-token" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="fake", resource_metadata="%s/.well-known/oauth-protected-resource/mcp", scope="mcp"`, f.base(r)))
			f.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		f.inner.ServeHTTP(w, r)
	})
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		f.writeJSON(w, http.StatusOK, map[string]any{
			"resource":                 f.base(r) + "/mcp",
			"authorization_servers":    []string{f.base(r)},
			"scopes_supported":         []string{"mcp", "offline_access"},
			"bearer_methods_supported": []string{"header"},
		})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		f.writeJSON(w, http.StatusOK, map[string]any{
			"issuer":                                f.base(r),
			"authorization_endpoint":                f.base(r) + "/oauth/authorize",
			"token_endpoint":                        f.base(r) + "/oauth/token",
			"registration_endpoint":                 f.base(r) + "/oauth/register",
			"response_types_supported":              []string{"code"},
			"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
			"scopes_supported":                      []string{"mcp", "offline_access"},
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"},
		})
	})
	mux.HandleFunc("/oauth/register", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RedirectURIs            []string `json:"redirect_uris"`
			TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.RedirectURIs) == 0 {
			f.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_client_metadata"})
			return
		}
		f.mu.Lock()
		f.redirectURI = req.RedirectURIs[0]
		f.mu.Unlock()
		method := req.TokenEndpointAuthMethod
		if method == "" {
			method = "none"
		}
		f.writeJSON(w, http.StatusCreated, map[string]any{
			"client_id":                  "keryx-test-client",
			"client_secret":              "test-secret",
			"redirect_uris":              req.RedirectURIs,
			"token_endpoint_auth_method": method,
			"grant_types":                []string{"authorization_code", "refresh_token"},
			"response_types":             []string{"code"},
		})
	})
	mux.HandleFunc("/oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f.mu.Lock()
		f.challenge = q.Get("code_challenge")
		f.mu.Unlock()
		if f.challenge == "" || q.Get("redirect_uri") == "" {
			http.Error(w, "missing challenge/redirect_uri", http.StatusBadRequest)
			return
		}
		loc := q.Get("redirect_uri") + "?code=test-code&state=" + url.QueryEscape(q.Get("state"))
		http.Redirect(w, r, loc, http.StatusFound)
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			f.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			challenge := base64.RawURLEncoding.EncodeToString(sum[:])
			f.mu.Lock()
			wantChallenge, wantRedirect := f.challenge, f.redirectURI
			f.mu.Unlock()
			if r.Form.Get("code") != "test-code" || challenge != wantChallenge || r.Form.Get("redirect_uri") != wantRedirect {
				f.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
				return
			}
			resp := map[string]any{
				"access_token": "good-token", "token_type": "Bearer",
			}
			f.mu.Lock()
			omitRefresh := f.omitRefresh
			f.mu.Unlock()
			if !omitRefresh {
				resp["expires_in"] = 3600
				resp["refresh_token"] = "refresh-1"
			}
			f.writeJSON(w, http.StatusOK, resp)
		case "refresh_token":
			if r.Form.Get("refresh_token") != "refresh-1" && r.Form.Get("refresh_token") != "refresh-2" {
				f.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
				return
			}
			f.writeJSON(w, http.StatusOK, map[string]any{
				"access_token": "good-token", "token_type": "Bearer",
				"expires_in": 3600, "refresh_token": "refresh-2",
			})
		default:
			f.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
		}
	})

	f.ts = httptest.NewServer(mux)
	t.Cleanup(f.ts.Close)
	return f
}

// TestMCPOAuthLoginFlow drives the whole browser login: admin starts the
// flow, the fake AS redirects to Keryx's public callback with a code, the
// SDK exchanges it (PKCE verified by the fake), tokens persist encrypted,
// the test endpoint lists tools, an expired access token refreshes with
// rotation persisted, and disconnect wipes the state.
func TestMCPOAuthLoginFlow(t *testing.T) {
	env := newAPITestEnv(t)
	admin := testUser(t, env, "oauth-admin@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	fake := newFakeOAuthAS(t)

	rec := doJSONRequest(t, env.handler, "POST", "/api/mcp-servers", admin.Token, map[string]any{
		"name": "krea-fake", "auth": "oauth", "url": fake.ts.URL + "/mcp", "enabled": true,
	})
	assertStatus(t, rec, http.StatusCreated)
	var info struct {
		ID             string `json:"id"`
		Auth           string `json:"auth"`
		OAuthConnected bool   `json:"oauthConnected"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode create response: %v (%s)", err, rec.Body.String())
	}
	if info.Auth != "oauth" || info.OAuthConnected {
		t.Fatalf("created server info = %+v", info)
	}
	id := info.ID

	// Another user sees nothing and cannot drive the OAuth flow.
	other := testUser(t, env, "oauth-other@example.com")
	rec = doJSONRequest(t, env.handler, "GET", "/api/mcp-servers", other.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), id) {
		t.Fatalf("other user's MCP list leaks the server: %s", rec.Body.String())
	}
	rec = doJSONRequest(t, env.handler, "POST", "/api/mcp-servers/"+id+"/oauth/login", other.Token, nil)
	assertStatus(t, rec, http.StatusNotFound)
	rec = doJSONRequest(t, env.handler, "POST", "/api/mcp-servers/"+id+"/test", other.Token, nil)
	assertStatus(t, rec, http.StatusNotFound)

	// Start the login flow.
	rec = doJSONRequest(t, env.handler, "POST", "/api/mcp-servers/"+id+"/oauth/login", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	var login struct {
		AuthorizationURL string `json:"authorizationUrl"`
		Pending          bool   `json:"pending"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &login); err != nil || login.AuthorizationURL == "" {
		t.Fatalf("login response = %v (%s)", err, rec.Body.String())
	}
	if !strings.Contains(login.AuthorizationURL, "/oauth/authorize") {
		t.Fatalf("authorizationUrl = %q", login.AuthorizationURL)
	}

	// Browser: follow the authorization URL to the fake AS (no redirect
	// following), then deliver its redirect to Keryx's callback.
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := browser.Get(login.AuthorizationURL)
	if err != nil {
		t.Fatalf("GET authorization URL: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d, want 302", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	callbackReq := httptest.NewRequest("GET", loc, nil)
	callbackRec := httptest.NewRecorder()
	env.handler.ServeHTTP(callbackRec, callbackReq)
	assertStatus(t, callbackRec, http.StatusOK)
	if ct := callbackRec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("callback Content-Type = %q, want text/html", ct)
	}
	if body := callbackRec.Body.String(); !strings.Contains(body, "You can close this tab and return to Keryx.") || !strings.Contains(body, "Close this tab") {
		t.Fatalf("callback page missing success copy: %s", body)
	}

	// Poll status until the exchange persisted the tokens.
	type statusResp struct {
		OAuthConnected bool   `json:"oauthConnected"`
		Pending        bool   `json:"pending"`
		FlowError      string `json:"flowError"`
	}
	deadline := time.Now().Add(15 * time.Second)
	connected := false
	for time.Now().Before(deadline) && !connected {
		rec = doJSONRequest(t, env.handler, "GET", "/api/mcp-servers/"+id+"/oauth/status", admin.Token, nil)
		assertStatus(t, rec, http.StatusOK)
		var st statusResp
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
			t.Fatalf("decode status: %v", err)
		}
		connected = st.OAuthConnected
		if !connected {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !connected {
		t.Fatalf("server never became connected after callback")
	}

	stored, err := env.store.GetMCPOAuthState(id)
	if err != nil || stored == nil {
		t.Fatalf("stored oauth state = %+v, %v", stored, err)
	}
	if stored.ClientID != "keryx-test-client" || stored.AccessToken != "good-token" || stored.RefreshToken != "refresh-1" {
		t.Fatalf("stored oauth state = %+v", stored)
	}

	// Public-shaped responses must not leak secrets.
	rec = doJSONRequest(t, env.handler, "GET", "/api/mcp-servers", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	for _, secret := range []string{"good-token", "refresh-1", "test-secret"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("admin list leaks oauth secret %q: %s", secret, rec.Body.String())
		}
	}

	// The test endpoint now lists the echo tool with the stored token.
	rec = doJSONRequest(t, env.handler, "POST", "/api/mcp-servers/"+id+"/test", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"echo"`) {
		t.Fatalf("test endpoint tools = %s", rec.Body.String())
	}

	// Expire the access token: the next connect must refresh and persist
	// the rotated refresh token.
	stored.Expiry = time.Now().Add(-time.Hour)
	if err := env.store.SetMCPOAuthState(id, stored); err != nil {
		t.Fatalf("expire stored token: %v", err)
	}
	rec = doJSONRequest(t, env.handler, "POST", "/api/mcp-servers/"+id+"/test", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	stored, err = env.store.GetMCPOAuthState(id)
	if err != nil || stored == nil || stored.RefreshToken != "refresh-2" {
		t.Fatalf("rotated state = %+v, %v", stored, err)
	}

	// Disconnect wipes the state.
	rec = doJSONRequest(t, env.handler, "POST", "/api/mcp-servers/"+id+"/oauth/disconnect", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if st, _ := env.store.GetMCPOAuthState(id); st != nil {
		t.Fatalf("disconnect must clear oauth state, got %+v", st)
	}
}

// TestWriteMCPOAuthCallbackPage checks the standalone callback page: the
// copy follows Accept-Language (es/en), dynamic text is escaped, success
// auto-closes the popup while failure leaves the tab open to read.
func TestWriteMCPOAuthCallbackPage(t *testing.T) {
	render := func(acceptLanguage string, success bool, title, message string) *httptest.ResponseRecorder {
		pageCopy := mcpOAuthCallbackCopyEN
		if strings.HasPrefix(acceptLanguage, "es") {
			pageCopy = mcpOAuthCallbackCopyES
		}
		rec := httptest.NewRecorder()
		writeMCPOAuthCallbackPage(rec, http.StatusOK, success, pageCopy, title, message)
		return rec
	}

	en := render("en-US,en;q=0.9", true, mcpOAuthCallbackCopyEN.successTitle, mcpOAuthCallbackCopyEN.successMessage)
	assertStatus(t, en, http.StatusOK)
	body := en.Body.String()
	for _, want := range []string{
		`<html lang="en">`, "<title>Connected. — Keryx</title>",
		"You can close this tab and return to Keryx.", "Close this tab",
		"This tab will close automatically.", "prefers-color-scheme: dark",
		`setTimeout(tryClose, 2500)`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("EN success page missing %q:\n%s", want, body)
		}
	}

	es := render("es-ES,es;q=0.9", false, mcpOAuthCallbackCopyES.errorTitle, mcpOAuthCallbackCopyES.noPending)
	body = es.Body.String()
	for _, want := range []string{
		`<html lang="es">`, "No se pudo completar el inicio de sesión",
		"No hay un inicio de sesión OAuth pendiente", "Cerrar esta pestaña",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("ES error page missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "setTimeout(tryClose") {
		t.Fatalf("error page must not auto-close:\n%s", body)
	}

	// Dynamic title/message must be escaped, never injected raw.
	evil := render("", false, "<script>alert(1)</script>", "<img src=x onerror=alert(1)>")
	if strings.Contains(evil.Body.String(), "<script>alert(1)</script>") || strings.Contains(evil.Body.String(), "<img src=x") {
		t.Fatalf("callback page did not escape dynamic text:\n%s", evil.Body.String())
	}

	// Language resolution: a non-es preference falls back to English.
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept-Language", "fr-FR,es;q=0.8")
	if got := mcpOAuthCallbackCopyForRequest(req); got.lang != "en" {
		t.Fatalf("fr preference resolved to lang %q, want en", got.lang)
	}
	req.Header.Set("Accept-Language", "es-MX,es;q=0.9")
	if got := mcpOAuthCallbackCopyForRequest(req); got.lang != "es" {
		t.Fatalf("es preference resolved to lang %q, want es", got.lang)
	}
}

// TestMCPOAuthLoginFlowAccessTokenOnly covers authorization servers that
// issue an access-token-only response (no refresh_token, no expires_in —
// e.g. MakeBox). Regression: connected used to require a refresh token,
// so status never reported the successful login and the UI polling it
// declared OAuth failed right after the callback page said connected;
// unattended connects also ignored the stored access token entirely.
func TestMCPOAuthLoginFlowAccessTokenOnly(t *testing.T) {
	env := newAPITestEnv(t)
	admin := testUser(t, env, "oauth-access-only@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	fake := newFakeOAuthAS(t)
	fake.mu.Lock()
	fake.omitRefresh = true
	fake.mu.Unlock()

	rec := doJSONRequest(t, env.handler, "POST", "/api/mcp-servers", admin.Token, map[string]any{
		"name": "makebox-fake", "auth": "oauth", "url": fake.ts.URL + "/mcp", "enabled": true,
	})
	assertStatus(t, rec, http.StatusCreated)
	var info struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode create response: %v (%s)", err, rec.Body.String())
	}
	id := info.ID

	rec = doJSONRequest(t, env.handler, "POST", "/api/mcp-servers/"+id+"/oauth/login", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	var login struct {
		AuthorizationURL string `json:"authorizationUrl"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &login); err != nil || login.AuthorizationURL == "" {
		t.Fatalf("login response = %v (%s)", err, rec.Body.String())
	}

	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := browser.Get(login.AuthorizationURL)
	if err != nil {
		t.Fatalf("GET authorization URL: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d, want 302", resp.StatusCode)
	}
	callbackReq := httptest.NewRequest("GET", resp.Header.Get("Location"), nil)
	callbackRec := httptest.NewRecorder()
	env.handler.ServeHTTP(callbackRec, callbackReq)
	assertStatus(t, callbackRec, http.StatusOK)

	// Status must report connected on the strength of the access token.
	type statusResp struct {
		OAuthConnected bool   `json:"oauthConnected"`
		Pending        bool   `json:"pending"`
		Error          string `json:"error"`
	}
	deadline := time.Now().Add(15 * time.Second)
	connected := false
	for time.Now().Before(deadline) && !connected {
		rec = doJSONRequest(t, env.handler, "GET", "/api/mcp-servers/"+id+"/oauth/status", admin.Token, nil)
		assertStatus(t, rec, http.StatusOK)
		var st statusResp
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
			t.Fatalf("decode status: %v", err)
		}
		connected = st.OAuthConnected
		if !connected {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !connected {
		t.Fatalf("access-token-only login never reported connected")
	}

	stored, err := env.store.GetMCPOAuthState(id)
	if err != nil || stored == nil {
		t.Fatalf("stored oauth state = %+v, %v", stored, err)
	}
	if stored.AccessToken != "good-token" || stored.RefreshToken != "" {
		t.Fatalf("stored oauth state = %+v", stored)
	}

	// An unattended connect (no pending flow) must reuse the stored
	// access token instead of demanding a fresh browser login.
	rec = doJSONRequest(t, env.handler, "POST", "/api/mcp-servers/"+id+"/test", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `"echo"`) {
		t.Fatalf("test endpoint tools = %s", rec.Body.String())
	}
}

// TestOAuthFlowFinishRetainsOutcome checks that a finished flow stays
// reachable via last() so the status endpoint can surface its error,
// while pending() stops reporting it and begin replaces it.
func TestOAuthFlowFinishRetainsOutcome(t *testing.T) {
	var r oauthFlowRegistry
	flow, created := r.begin("srv", "owner", "en")
	if !created {
		t.Fatalf("begin did not create a flow")
	}
	r.finish(flow, errors.New("boom"))
	if r.pending("srv") != nil {
		t.Fatalf("finished flow still pending")
	}
	last := r.last("srv")
	if last == nil {
		t.Fatalf("finished flow not retained for status")
	}
	if _, _, errMsg, finished := last.snapshot(); !finished || errMsg != "boom" {
		t.Fatalf("last outcome = finished:%v err:%q, want true/%q", finished, errMsg, "boom")
	}
	next, created := r.begin("srv", "owner", "en")
	if !created || next == flow {
		t.Fatalf("begin after finish = created:%v same:%v, want fresh flow", created, next == flow)
	}
}
