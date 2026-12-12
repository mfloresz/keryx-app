package api

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"

	"keryx-server/internal/mcp"
	"keryx-server/internal/store"
)

// MCP OAuth (authorization-code flow with dynamic client registration, as
// required e.g. by Krea): the MCP SDK's AuthorizationCodeHandler owns
// discovery (protected-resource + authorization-server metadata), DCR, PKCE
// and token exchange. Keryx owns persistence — client registration and
// tokens (including refresh rotations) are stored encrypted per server —
// and the browser leg: a login flow started by an admin parks the SDK's
// fetcher until the authorization server redirects the browser to the
// public callback endpoint, which validates the SDK-generated state and
// hands the code to the parked fetcher.

// --- Pending flow registry ---

const oauthFlowTTL = 15 * time.Minute

type oauthFlowOutcome struct {
	result *sdkauth.AuthorizationResult
	err    error
}

type oauthFlow struct {
	serverID  string
	ownerID   string
	lang      string
	createdAt time.Time

	done chan oauthFlowOutcome

	mu        sync.Mutex
	authURL   string
	state     string
	delivered bool
	finished  bool
	errMsg    string
}

func (f *oauthFlow) alive() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.finished && time.Since(f.createdAt) < oauthFlowTTL
}

func (f *oauthFlow) setURL(u string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.authURL = u
	if parsed, err := url.Parse(u); err == nil {
		f.state = parsed.Query().Get("state")
	}
}

func (f *oauthFlow) snapshot() (authURL, state, errMsg string, finished bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.authURL, f.state, f.errMsg, f.finished
}

// deliver hands the callback outcome to the parked fetcher exactly once.
func (f *oauthFlow) deliver(out oauthFlowOutcome) bool {
	f.mu.Lock()
	if f.delivered || f.finished {
		f.mu.Unlock()
		return false
	}
	f.delivered = true
	f.mu.Unlock()
	select {
	case f.done <- out:
		return true
	default:
		return false
	}
}

type oauthFlowRegistry struct {
	mu    sync.Mutex
	flows map[string]*oauthFlow
}

func (r *oauthFlowRegistry) begin(serverID, ownerID, lang string) (*oauthFlow, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.flows == nil {
		r.flows = make(map[string]*oauthFlow)
	}
	if existing := r.flows[serverID]; existing != nil && existing.alive() && existing.ownerID == ownerID {
		return existing, false
	}
	f := &oauthFlow{
		serverID:  serverID,
		ownerID:   ownerID,
		lang:      lang,
		createdAt: time.Now(),
		done:      make(chan oauthFlowOutcome, 1),
	}
	r.flows[serverID] = f
	return f, true
}

func (r *oauthFlowRegistry) pending(serverID string) *oauthFlow {
	r.mu.Lock()
	defer r.mu.Unlock()
	f := r.flows[serverID]
	if f == nil || !f.alive() {
		return nil
	}
	return f
}

// last returns the most recent flow for a server, finished or not, so the
// status endpoint can surface the outcome of the last attempt. Finished
// flows stay in the map (bounded by server count) until begin replaces them.
func (r *oauthFlowRegistry) last(serverID string) *oauthFlow {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flows[serverID]
}

// finish marks a flow completed (success err==nil or failure). The flow
// stays in the map so the status endpoint can surface the outcome of the
// last attempt (see last); pending() already ignores finished flows, and
// begin replaces the entry on the next login.
func (r *oauthFlowRegistry) finish(f *oauthFlow, err error) {
	f.mu.Lock()
	f.finished = true
	if err != nil {
		f.errMsg = err.Error()
	}
	f.mu.Unlock()
}

// mcpOAuthFetcher is the SDK fetcher for one server: it only parks when the
// server's owner explicitly started a login flow. Unattended connects (chat
// runs) have no pending flow, so they fail fast with a login hint instead of
// blocking a model run waiting for a browser that will never come.
func (s *Server) mcpOAuthFetcher(srv store.MCPServer) sdkauth.AuthorizationCodeFetcher {
	return func(ctx context.Context, args *sdkauth.AuthorizationArgs) (*sdkauth.AuthorizationResult, error) {
		flow := s.oauthFlows.pending(srv.ID)
		if flow == nil || flow.ownerID != srv.OwnerID {
			return nil, fmt.Errorf("mcp oauth login required: the server owner must complete the sign-in flow for this server first")
		}
		flow.setURL(args.URL)
		select {
		case out := <-flow.done:
			return out.result, out.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// --- Token persistence ---

// staticTokenSource always serves the same token. Used for servers that
// issued an access token without a refresh token: there is nothing to
// refresh with, so the stored token is sent as-is and a server-side
// rejection (401) falls back to the browser fetcher's login hint.
type staticTokenSource struct{ tok *oauth2.Token }

func (s staticTokenSource) Token() (*oauth2.Token, error) { return s.tok, nil }

// persistingTokenSource wraps an oauth2.TokenSource and saves the token
// (including refresh rotations) whenever it changes.
type persistingTokenSource struct {
	mu          sync.Mutex
	underlying  oauth2.TokenSource
	save        func(*oauth2.Token) error
	lastAccess  string
	lastRefresh string
}

func (p *persistingTokenSource) Token() (*oauth2.Token, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	tok, err := p.underlying.Token()
	if err != nil {
		return nil, err
	}
	if tok.AccessToken != p.lastAccess || tok.RefreshToken != p.lastRefresh {
		if sErr := p.save(tok); sErr != nil {
			// Keep serving the token; the next Token() call retries the
			// save because `last` is only advanced on success.
			slog.Warn("mcp oauth: failed to persist refreshed token", "err", sErr)
		} else {
			p.lastAccess = tok.AccessToken
			p.lastRefresh = tok.RefreshToken
		}
	}
	return tok, nil
}

func (s *Server) mcpOAuthSaver(serverID, redirectURL string, ocfg *oauth2.Config) func(*oauth2.Token) error {
	return func(tok *oauth2.Token) error {
		return s.Store.SetMCPOAuthState(serverID, &store.MCPOAuthState{
			ClientID:     ocfg.ClientID,
			ClientSecret: ocfg.ClientSecret,
			AuthURL:      ocfg.Endpoint.AuthURL,
			TokenURL:     ocfg.Endpoint.TokenURL,
			AuthStyle:    int(ocfg.Endpoint.AuthStyle),
			RedirectURL:  redirectURL,
			AccessToken:  tok.AccessToken,
			RefreshToken: tok.RefreshToken,
			Expiry:       tok.Expiry,
		})
	}
}

// mcpOAuthHandler builds the SDK authorization-code handler for a server.
// When a token is already stored, it is injected as the initial token
// source so connects never trigger the browser fetcher; the fetcher only
// parks for flows an admin started explicitly. Servers that issue
// access-token-only responses (no refresh token, e.g. MakeBox) reuse the
// stored access token as-is — if the server rejects it, the ensuing 401
// routes through the fetcher, which fails fast with a login hint when no
// explicit flow is pending.
func (s *Server) mcpOAuthHandler(srv store.MCPServer, redirectURL string) sdkauth.OAuthHandler {
	hcfg := &sdkauth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &sdkauth.DynamicClientRegistrationConfig{
			Metadata: &oauthex.ClientRegistrationMetadata{
				RedirectURIs:  []string{redirectURL},
				GrantTypes:    []string{"authorization_code", "refresh_token"},
				ResponseTypes: []string{"code"},
				ClientName:    "Keryx",
			},
		},
		RedirectURL:              redirectURL,
		RequestRefreshToken:      true,
		AuthorizationCodeFetcher: s.mcpOAuthFetcher(srv),
		NewTokenSource: func(ctx context.Context, ocfg *oauth2.Config, tok *oauth2.Token) (oauth2.TokenSource, error) {
			save := s.mcpOAuthSaver(srv.ID, redirectURL, ocfg)
			if err := save(tok); err != nil {
				slog.Warn("mcp oauth: failed to persist token after exchange", "server", srv.ID, "err", err)
			}
			return &persistingTokenSource{
				underlying:  ocfg.TokenSource(ctx, tok),
				save:        save,
				lastAccess:  tok.AccessToken,
				lastRefresh: tok.RefreshToken,
			}, nil
		},
	}

	stored, serr := s.Store.GetMCPOAuthState(srv.ID)
	if serr != nil {
		slog.Warn("mcp oauth: failed to load stored state", "server", srv.ID, "err", serr)
	}
	if stored != nil && stored.AccessToken != "" {
		ocfg := &oauth2.Config{
			ClientID:     stored.ClientID,
			ClientSecret: stored.ClientSecret,
			Endpoint: oauth2.Endpoint{
				AuthURL:   stored.AuthURL,
				TokenURL:  stored.TokenURL,
				AuthStyle: oauth2.AuthStyle(stored.AuthStyle),
			},
		}
		storedTok := &oauth2.Token{
			AccessToken:  stored.AccessToken,
			TokenType:    "Bearer",
			RefreshToken: stored.RefreshToken,
			Expiry:       stored.Expiry,
		}
		var underlying oauth2.TokenSource
		if stored.RefreshToken != "" {
			underlying = oauth2.ReuseTokenSource(storedTok, ocfg.TokenSource(context.Background(), storedTok))
		} else {
			underlying = staticTokenSource{storedTok}
		}
		hcfg.InitialTokenSource = &persistingTokenSource{
			underlying:  underlying,
			save:        s.mcpOAuthSaver(srv.ID, redirectURL, ocfg),
			lastAccess:  stored.AccessToken,
			lastRefresh: stored.RefreshToken,
		}
	}

	handler, err := sdkauth.NewAuthorizationCodeHandler(hcfg)
	if err != nil {
		slog.Warn("mcp oauth: failed to build handler", "server", srv.ID, "err", err)
		return nil
	}
	return handler
}

func mcpOAuthCallbackPath(serverID string) string {
	return "/api/mcp-servers/" + serverID + "/oauth/callback"
}

// mcpOAuthRedirectURLFor resolves the redirect URL for unattended connects:
// the one persisted at login time wins; otherwise APP_BASE_URL; otherwise a
// loopback placeholder (only used if a full browser flow is somehow
// triggered without an explicit login, which the fetcher refuses).
func (s *Server) mcpOAuthRedirectURLFor(srv store.MCPServer) string {
	stored, serr := s.Store.GetMCPOAuthState(srv.ID)
	if serr != nil {
		slog.Warn("mcp oauth: failed to load stored state", "server", srv.ID, "err", serr)
	}
	if stored != nil && stored.RedirectURL != "" {
		return stored.RedirectURL
	}
	base := strings.TrimSuffix(s.Cfg.AppBaseURL, "/")
	if base == "" {
		base = "http://127.0.0.1:8080"
	}
	return base + mcpOAuthCallbackPath(srv.ID)
}

// mcpOAuthRedirectURLFromRequest resolves the redirect URL for a login
// started from the plugins UI: APP_BASE_URL when configured, else the public
// origin of the current request (users open Keryx at its public URL).
func (s *Server) mcpOAuthRedirectURLFromRequest(r *http.Request, srv store.MCPServer) string {
	if base := strings.TrimSuffix(s.Cfg.AppBaseURL, "/"); base != "" {
		return base + mcpOAuthCallbackPath(srv.ID)
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host + mcpOAuthCallbackPath(srv.ID)
}

// --- Login driver ---

func (s *Server) runMCPOAuthLogin(srv store.MCPServer, redirectURL string, flow *oauthFlow) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cfg := mcp.Config{
		URL:          srv.URL,
		Headers:      srv.Headers,
		OAuthHandler: s.mcpOAuthHandler(srv, redirectURL),
	}
	client := mcp.NewClientFromConfig(cfg)
	defer client.Close()
	_, err := client.ListTools(ctx)
	s.oauthFlows.finish(flow, err)
	if err == nil {
		// Rebuild cached clients so they pick up the stored token as their
		// initial token source.
		s.invalidateMCPCacheForUser(srv.OwnerID, srv.ID)
		slog.Info("mcp oauth login succeeded", "server", srv.ID)
	} else {
		slog.Warn("mcp oauth login failed", "server", srv.ID, "err", err)
	}
}

func (s *Server) findMCPServerForOAuth(w http.ResponseWriter, r *http.Request) (*store.MCPServer, bool) {
	userID, _ := userIDFromContext(r)
	srv, err := s.Store.GetMCPServerForUser(userID, r.PathValue("id"))
	if err != nil {
		errorResponse(w, "MCP server not found", http.StatusNotFound)
		return nil, false
	}
	if store.MCPTransportOf(srv.Transport) != store.MCPTransportHTTP || store.MCPAuthOf(srv.Auth) != store.MCPAuthOAuth {
		errorResponse(w, "MCP server is not configured for OAuth over HTTP", http.StatusBadRequest)
		return nil, false
	}
	return srv, true
}

// mcpOAuthConnected reports whether a usable access token is stored.
// Some authorization servers issue access-token-only responses (no refresh
// token, no expires_in — e.g. MakeBox); requiring a refresh token would
// report such servers as permanently disconnected despite a successful
// login. The server list already uses this definition (a stored state
// blob, which the saver only writes alongside an access token).
func (s *Server) mcpOAuthConnected(serverID string) bool {
	st, err := s.Store.GetMCPOAuthState(serverID)
	if err != nil {
		slog.Warn("mcp oauth: failed to load stored state", "server", serverID, "err", err)
		return false
	}
	return st != nil && st.AccessToken != ""
}

// handleMCPOAuthLogin starts (or returns the in-flight) browser sign-in
// flow and answers with the authorization URL once discovery+DCR produced
// it. Poll handleMCPOAuthStatus for completion.
func (s *Server) handleMCPOAuthLogin(w http.ResponseWriter, r *http.Request) {
	srv, ok := s.findMCPServerForOAuth(w, r)
	if !ok {
		return
	}
	if s.mcpOAuthConnected(srv.ID) {
		jsonResponse(w, map[string]any{"connected": true}, http.StatusOK)
		return
	}
	flow, created := s.oauthFlows.begin(srv.ID, srv.OwnerID, mcpOAuthCallbackCopyForRequest(r).lang)
	if created {
		go s.runMCPOAuthLogin(*srv, s.mcpOAuthRedirectURLFromRequest(r, *srv), flow)
	}
	auditLog(r, "mcp_server.oauth_login_start", srv.ID, "name", srv.Name)
	// Discovery + DCR usually take a moment; wait briefly for the URL so a
	// typical curl/UI caller gets it in one round trip.
	deadline := time.Now().Add(8 * time.Second)
	authURL := ""
	var errMsg string
	var finished bool
	for time.Now().Before(deadline) {
		authURL, _, errMsg, finished = flow.snapshot()
		if authURL != "" || finished {
			if finished && errMsg != "" && authURL == "" {
				errorResponse(w, "OAuth flow failed: "+errMsg, http.StatusBadGateway)
				return
			}
			break
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-timer.C:
		case <-r.Context().Done():
			timer.Stop()
			return // client gone; the flow keeps running in background
		}
	}
	jsonResponse(w, map[string]any{
		"connected":        false,
		"pending":          true,
		"authorizationUrl": authURL,
	}, http.StatusOK)
}

func (s *Server) handleMCPOAuthStatus(w http.ResponseWriter, r *http.Request) {
	srv, ok := s.findMCPServerForOAuth(w, r)
	if !ok {
		return
	}
	resp := map[string]any{
		"auth":           store.MCPAuthOAuth,
		"oauthConnected": s.mcpOAuthConnected(srv.ID),
		"pending":        false,
	}
	if flow := s.oauthFlows.pending(srv.ID); flow != nil {
		authURL, _, _, _ := flow.snapshot()
		resp["pending"] = true
		resp["authorizationUrl"] = authURL
	} else if flow := s.oauthFlows.last(srv.ID); flow != nil {
		if _, _, errMsg, finished := flow.snapshot(); finished && errMsg != "" {
			resp["error"] = errMsg
		}
	}
	jsonResponse(w, resp, http.StatusOK)
}

func (s *Server) handleMCPOAuthDisconnect(w http.ResponseWriter, r *http.Request) {
	srv, ok := s.findMCPServerForOAuth(w, r)
	if !ok {
		return
	}
	if flow := s.oauthFlows.pending(srv.ID); flow != nil && flow.ownerID == srv.OwnerID {
		flow.deliver(oauthFlowOutcome{err: errors.New("oauth login cancelled by user")})
		s.oauthFlows.finish(flow, errors.New("oauth login cancelled by user"))
	}
	if err := s.Store.SetMCPOAuthState(srv.ID, nil); err != nil {
		internalError(w, r, "Failed to clear OAuth state", err)
		return
	}
	s.invalidateMCPCacheForUser(srv.OwnerID, srv.ID)
	auditLog(r, "mcp_server.oauth_disconnect", srv.ID, "name", srv.Name)
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// --- Callback page ---
//
// The callback is the page the browser lands on after the authorization
// server redirects back, usually in the popup the admin UI opened for the
// sign-in. It is served standalone (no frontend assets on this API route),
// so it carries its own inline CSS/JS mirroring the app's "Quiet Shelf"
// palette (frontend/src/styles.css) for both colour schemes. Copy follows
// the browser's preferred language (es/en), matching the admin locales.

type mcpOAuthCallbackCopy struct {
	lang             string
	successTitle     string
	successMessage   string
	errorTitle       string
	noPending        string
	stateMismatch    string
	cancelled        string
	missingCode      string
	alreadyCompleted string
	closeTab         string
	closeManually    string
	autoClose        string
}

var mcpOAuthCallbackCopyEN = mcpOAuthCallbackCopy{
	lang:             "en",
	successTitle:     "Connected.",
	successMessage:   "You can close this tab and return to Keryx.",
	errorTitle:       "Sign-in didn't complete",
	noPending:        "No pending OAuth login for this server. Start the connection from Plugins again.",
	stateMismatch:    "OAuth state mismatch. Start the connection from Plugins again.",
	cancelled:        "Sign-in was cancelled or denied. You can close this tab and retry from Plugins.",
	missingCode:      "Missing authorization code.",
	alreadyCompleted: "This sign-in was already completed. You can close this tab.",
	closeTab:         "Close this tab",
	closeManually:    "If this tab is still open, close it manually and return to Keryx.",
	autoClose:        "This tab will close automatically.",
}

var mcpOAuthCallbackCopyES = mcpOAuthCallbackCopy{
	lang:             "es",
	successTitle:     "Conectado.",
	successMessage:   "Puedes cerrar esta pestaña y volver a Keryx.",
	errorTitle:       "No se pudo completar el inicio de sesión",
	noPending:        "No hay un inicio de sesión OAuth pendiente para este servidor. Inicia la conexión desde Plugins nuevamente.",
	stateMismatch:    "El estado de OAuth no coincide. Inicia la conexión desde Plugins nuevamente.",
	cancelled:        "El inicio de sesión fue cancelado o denegado. Puedes cerrar esta pestaña y reintentarlo desde Plugins.",
	missingCode:      "Falta el código de autorización.",
	alreadyCompleted: "Este inicio de sesión ya fue completado. Puedes cerrar esta pestaña.",
	closeTab:         "Cerrar esta pestaña",
	closeManually:    "Si la pestaña sigue abierta, ciérrala manualmente y vuelve a Keryx.",
	autoClose:        "Esta pestaña se cerrará automáticamente.",
}

func mcpOAuthCallbackCopyForLang(lang string) mcpOAuthCallbackCopy {
	if lang == "es" {
		return mcpOAuthCallbackCopyES
	}
	return mcpOAuthCallbackCopyEN
}

func mcpOAuthCallbackCopyForRequest(r *http.Request) mcpOAuthCallbackCopy {
	for part := range strings.SplitSeq(r.Header.Get("Accept-Language"), ",") {
		lang := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if lang == "" {
			continue
		}
		if lang == "es" || strings.HasPrefix(lang, "es-") {
			return mcpOAuthCallbackCopyES
		}
		break // The preferred language has no copy; fall back to English.
	}
	return mcpOAuthCallbackCopyEN
}

const mcpOAuthCallbackCSS = `
:root {
  color-scheme: light dark;
  --bg: #fafaf9;
  --card: #ffffff;
  --fg: #141413;
  --muted: color-mix(in oklab, #141413 66%, transparent);
  --border: color-mix(in oklab, #141413 14%, transparent);
  --primary: #1c1917;
  --primary-fg: #fafaf9;
  --ring: #57544c;
  --icon-bg: #f5f4f2;
  --danger: #dc2626;
  --danger-bg: color-mix(in oklab, #dc2626 10%, transparent);
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #161514;
    --card: #1c1b19;
    --fg: #f5f4f2;
    --muted: color-mix(in oklab, #f5f4f2 62%, transparent);
    --border: color-mix(in oklab, #f5f4f2 16%, transparent);
    --primary: #fafaf9;
    --primary-fg: #121110;
    --ring: #c4c0b9;
    --icon-bg: #23211f;
  }
}
* { box-sizing: border-box; }
body {
  margin: 0;
  min-height: 100dvh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1.5rem;
  background: var(--bg);
  color: var(--fg);
  font-family: system-ui, -apple-system, "Segoe UI", sans-serif;
  -webkit-font-smoothing: antialiased;
  text-rendering: optimizeLegibility;
}
.card {
  width: 100%;
  max-width: 24rem;
  padding: 2rem 1.75rem;
  text-align: center;
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: 1rem;
  box-shadow: 0 1px 2px rgb(20 20 19 / 0.04), 0 16px 40px -24px rgb(20 20 19 / 0.25);
  animation: enter 0.35s ease-out both;
}
@keyframes enter {
  from { opacity: 0; transform: translateY(6px); }
}
.brand {
  margin: 0 0 1.375rem;
  font-size: 0.8125rem;
  font-weight: 600;
  letter-spacing: 0.14em;
  text-transform: uppercase;
  color: var(--muted);
}
.icon {
  width: 3.25rem;
  height: 3.25rem;
  margin: 0 auto 1.125rem;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 9999px;
  background: var(--icon-bg);
  color: var(--fg);
}
.icon.is-error {
  background: var(--danger-bg);
  color: var(--danger);
}
.icon svg {
  width: 1.5rem;
  height: 1.5rem;
}
h1 {
  margin: 0 0 0.5rem;
  font-size: 1.375rem;
  line-height: 1.25;
  font-weight: 600;
  letter-spacing: -0.01em;
  text-wrap: balance;
}
.message {
  margin: 0;
  font-size: 0.9375rem;
  line-height: 1.55;
  color: var(--muted);
  text-wrap: pretty;
}
.button {
  margin-top: 1.5rem;
  width: 100%;
  min-height: 2.75rem;
  padding: 0.625rem 1rem;
  border: 0;
  border-radius: 0.625rem;
  background: var(--primary);
  color: var(--primary-fg);
  font: inherit;
  font-size: 0.9375rem;
  font-weight: 600;
  cursor: pointer;
  transition: opacity 120ms ease;
}
.button:hover { opacity: 0.88; }
.button:active { opacity: 0.75; }
.button:focus-visible {
  outline: 2px solid var(--ring);
  outline-offset: 2px;
}
.auto-note, .hint {
  margin: 1rem 0 0;
  font-size: 0.8125rem;
  line-height: 1.5;
  color: var(--muted);
}
.hint { display: none; }
.hint.is-visible { display: block; }
@media (prefers-reduced-motion: reduce) {
  .card { animation: none; }
  .button { transition: none; }
}
`

const mcpOAuthSuccessIcon = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 6 9 17l-5-5"/></svg>`

const mcpOAuthErrorIcon = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" aria-hidden="true"><path d="M18 6 6 18M6 6l12 12"/></svg>`

const mcpOAuthCallbackJS = `
var button = document.getElementById("close-button");
var hint = document.getElementById("close-hint");
var timer = null;
function tryClose() {
  if (window.opener) {
    try { window.opener.focus(); } catch (e) {}
  }
  window.close();
  window.setTimeout(function () {
    if (!window.closed) { hint.classList.add("is-visible"); }
  }, 400);
}
button.addEventListener("click", function () {
  if (timer !== null) { window.clearTimeout(timer); timer = null; }
  tryClose();
});
`

// writeMCPOAuthCallbackPage renders the standalone post-OAuth page. On
// success the popup the admin UI opened is closed automatically after a
// short beat (window.close only works for script-opened windows, hence the
// button and the manual-close hint as fallbacks); on failure the tab stays
// open so the reason can be read.
func writeMCPOAuthCallbackPage(w http.ResponseWriter, status int, success bool, pageCopy mcpOAuthCallbackCopy, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; base-uri 'none'; form-action 'none'")
	w.WriteHeader(status)

	icon := mcpOAuthErrorIcon
	iconClass := "icon is-error"
	autoCloseScript := ""
	autoCloseNote := ""
	if success {
		icon = mcpOAuthSuccessIcon
		iconClass = "icon"
		autoCloseScript = "timer = window.setTimeout(tryClose, 2500);\n"
		autoCloseNote = "<p class=\"auto-note\">" + html.EscapeString(pageCopy.autoClose) + "</p>\n"
	}

	// Best-effort page writes: a browser that already disconnected
	// leaves nothing actionable to log.
	_, _ = io.WriteString(w, "<!doctype html>\n<html lang=\""+pageCopy.lang+"\">\n<head>\n"+
		"<meta charset=\"utf-8\">\n"+
		"<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n"+
		"<meta name=\"color-scheme\" content=\"light dark\">\n"+
		"<meta name=\"robots\" content=\"noindex\">\n"+
		"<title>"+html.EscapeString(title)+" — Keryx</title>\n"+
		"<style>\n"+mcpOAuthCallbackCSS+"\n</style>\n</head>\n<body>\n")
	_, _ = fmt.Fprintf(w, "<main class=\"card\">\n"+
		"<p class=\"brand\">Keryx</p>\n"+
		"<div class=\"%s\" aria-hidden=\"true\">%s</div>\n"+
		"<h1>%s</h1>\n"+
		"<p class=\"message\">%s</p>\n"+
		"<button class=\"button\" id=\"close-button\" type=\"button\" autofocus>%s</button>\n"+
		"%s"+
		"<p class=\"hint\" id=\"close-hint\">%s</p>\n"+
		"</main>\n",
		iconClass, icon, html.EscapeString(title), html.EscapeString(message),
		html.EscapeString(pageCopy.closeTab), autoCloseNote, html.EscapeString(pageCopy.closeManually))
	_, _ = io.WriteString(w, "<script>\n"+mcpOAuthCallbackJS+autoCloseScript+"</script>\n</body>\n</html>\n")
}

// handleMCPOAuthCallback is the public redirect target registered with the
// authorization server. The SDK-generated state parameter is the credential
// here (unguessable, single-use, short-lived), so the route deliberately
// sits outside admin bearer auth.
func (s *Server) handleMCPOAuthCallback(w http.ResponseWriter, r *http.Request) {
	serverID := r.PathValue("id")
	q := r.URL.Query()
	pageCopy := mcpOAuthCallbackCopyForRequest(r)
	flow := s.oauthFlows.pending(serverID)
	if flow != nil && flow.lang != "" {
		// Prefer the language the user picked in the app when starting the
		// flow over the browser language of this redirect request.
		pageCopy = mcpOAuthCallbackCopyForLang(flow.lang)
	}
	if flow == nil {
		writeMCPOAuthCallbackPage(w, http.StatusConflict, false, pageCopy, pageCopy.errorTitle, pageCopy.noPending)
		return
	}
	_, expectedState, _, _ := flow.snapshot()
	if expectedState != "" && q.Get("state") != expectedState {
		writeMCPOAuthCallbackPage(w, http.StatusBadRequest, false, pageCopy, pageCopy.errorTitle, pageCopy.stateMismatch)
		return
	}
	if errParam := q.Get("error"); errParam != "" {
		flow.deliver(oauthFlowOutcome{err: fmt.Errorf("authorization server returned error: %s", errParam)})
		writeMCPOAuthCallbackPage(w, http.StatusBadRequest, false, pageCopy, pageCopy.errorTitle, pageCopy.cancelled)
		return
	}
	code := q.Get("code")
	if code == "" {
		writeMCPOAuthCallbackPage(w, http.StatusBadRequest, false, pageCopy, pageCopy.errorTitle, pageCopy.missingCode)
		return
	}
	if !flow.deliver(oauthFlowOutcome{result: &sdkauth.AuthorizationResult{
		Code:  code,
		State: q.Get("state"),
		Iss:   q.Get("iss"),
	}}) {
		writeMCPOAuthCallbackPage(w, http.StatusConflict, false, pageCopy, pageCopy.errorTitle, pageCopy.alreadyCompleted)
		return
	}
	writeMCPOAuthCallbackPage(w, http.StatusOK, true, pageCopy, pageCopy.successTitle, pageCopy.successMessage)
}
