package api

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

// parseStoredTime parses timestamps read back from PocketBase date
// fields, which serialize with a space separator
// ("2006-01-02 15:04:05.000Z") instead of RFC3339's 'T'.
func parseStoredTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02 15:04:05.000Z",
		"2006-01-02 15:04:05Z",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unparseable timestamp %q", s)
}

// validEmail reports whether email is a bare, well-formed address.
func validEmail(email string) bool {
	addr, err := mail.ParseAddress(email)
	return err == nil && addr.Address == email
}

// publicBaseURL resolves the externally visible base URL for links sent
// to users (invitations, password resets): the configured AppBaseURL
// wins; otherwise the request host with a scheme derived from the
// (possibly proxied) request. Prefer configuring AppBaseURL in
// production so the Host header cannot poison generated links; the
// fallback host is validated as a bare host[:port] (no userinfo, path or
// whitespace) before it is baked into a token-bearing link.
func (s *Server) publicBaseURL(r *http.Request) string {
	if base := strings.TrimSuffix(strings.TrimSpace(s.Cfg.AppBaseURL), "/"); base != "" {
		return base
	}
	host := strings.TrimSpace(r.Host)
	u, err := url.Parse("//" + host)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || strings.ContainsAny(host, " \t\r\n/\\@") {
		slog.Warn("publicBaseURL: ignoring invalid request host", "host", host)
		return ""
	}
	scheme := "http"
	if isSecureRequest(r) {
		scheme = "https"
	}
	return scheme + "://" + u.Host
}

func jsonResponse(w http.ResponseWriter, data any, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Warn("failed to write JSON response", "err", err, "status", status)
	}
}

func errorResponse(w http.ResponseWriter, message string, status int) {
	if status >= http.StatusInternalServerError {
		// Central safety net: a 500 must never leave the process without
		// a log line, even when a handler forgot to log the cause.
		// internalError bypasses this (it logs the real error itself).
		slog.Error("request failed", "message", message, "status", status)
	}
	writeError(w, message, status)
}

func writeError(w http.ResponseWriter, message string, status int) {
	jsonResponse(w, map[string]string{"message": message}, status)
}

func readJSONBody(r *http.Request, v any) error {
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxJSONBodyBytes))
	if err != nil {
		return err
	}
	// Deliberately lenient about unknown fields: clients (and older
	// frontends) send fields the handlers ignore, and rejecting the
	// whole body for them would break working flows. Handlers must
	// never bind privileged fields (role, owner) from request bodies.
	return json.Unmarshal(body, v)
}

// maxJSONBodyBytes caps JSON request bodies to protect against oversized
// payload (memory exhaustion) attacks. Multipart uploads have their own
// stricter limits in the attachments handler.
const maxJSONBodyBytes = 1 << 20 // 1 MB

// internalError logs the real error server-side and returns a generic
// message to the client so database/constraint/path details never leak.
func internalError(w http.ResponseWriter, r *http.Request, message string, err error) {
	slog.Error(message, "err", err, "method", r.Method, "path", r.URL.Path)
	writeError(w, message, http.StatusInternalServerError)
}

func getBearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if after, ok := strings.CutPrefix(auth, "Bearer "); ok {
		return after
	}
	// Fall back to the HttpOnly session cookie (set by login/register).
	if c, err := r.Cookie(authCookieName); err == nil {
		return c.Value
	}
	return ""
}
