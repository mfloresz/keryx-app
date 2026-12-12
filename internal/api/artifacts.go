package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"time"
)

// HTML artifact previews are served as real network documents (not blob: or
// srcdoc) so the app's strict CSP is NOT inherited into them: Chrome applies
// the creator page's CSP to blob:/srcdoc subframes, which blocks the
// artifact's own inline <script> and event handlers. A network document gets
// its own response headers, set below to allow framing + inline scripts.
//
// Isolation still holds: the frontend frames previews with
// sandbox="allow-scripts ..." WITHOUT allow-same-origin, so the artifact
// runs in an opaque origin with no access to the parent DOM, cookies,
// storage or OPFS. The GET URL carries a 128-bit unguessable token and
// entries expire, so it doubles as a capability URL (no auth cookie needed
// inside the sandboxed frame).

const (
	// maxArtifactHTMLBytes caps a single artifact (2 MiB is plenty for
	// generated single-file pages and bounds memory per entry).
	maxArtifactHTMLBytes = 2 << 20
	// artifactTTL bounds how long a published preview stays retrievable.
	artifactTTL = time.Hour
)

type artifactEntry struct {
	html      []byte
	expiresAt time.Time
}

type artifactStore struct {
	mu    sync.Mutex
	items map[string]artifactEntry
}

func newArtifactStore() *artifactStore {
	return &artifactStore{items: make(map[string]artifactEntry)}
}

func newArtifactToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

var validArtifactToken = regexp.MustCompile(`^[0-9a-f]{32}$`)

// put stores html and returns its capability token, sweeping expired entries.
func (a *artifactStore) put(html []byte) (string, error) {
	token, err := newArtifactToken()
	if err != nil {
		return "", err
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, entry := range a.items {
		if !entry.expiresAt.After(now) {
			delete(a.items, key)
		}
	}
	// Copy on store: the caller may reuse/mutate its buffer.
	a.items[token] = artifactEntry{html: append([]byte(nil), html...), expiresAt: now.Add(artifactTTL)}
	return token, nil
}

func (a *artifactStore) get(token string) ([]byte, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.items[token]
	if !ok || !entry.expiresAt.After(time.Now()) {
		delete(a.items, token)
		return nil, false
	}
	// Copy on read: callers must not share the stored bytes.
	return append([]byte(nil), entry.html...), true
}

type publishArtifactRequest struct {
	HTML string `json:"html"`
}

func (s *Server) handlePublishArtifact(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxArtifactHTMLBytes+1024)
	var req publishArtifactRequest
	body, err := io.ReadAll(r.Body)
	if err != nil {
		errorResponse(w, "Request body too large.", http.StatusRequestEntityTooLarge)
		return
	}
	if err := json.Unmarshal(body, &req); err != nil {
		errorResponse(w, "Invalid JSON body.", http.StatusBadRequest)
		return
	}
	if len(req.HTML) == 0 || len(req.HTML) > maxArtifactHTMLBytes {
		errorResponse(w, "HTML must be non-empty and under 2 MiB.", http.StatusBadRequest)
		return
	}
	token, err := s.artifacts.put([]byte(req.HTML))
	if err != nil {
		internalError(w, r, "Could not publish artifact.", err)
		return
	}
	jsonResponse(w, map[string]string{"token": token}, http.StatusOK)
}

// setArtifactPreviewHeaders overrides the global security headers for
// artifact preview responses. The document is embedded in a sandboxed
// iframe WITHOUT allow-same-origin, so it runs in an opaque ("null")
// origin. Any same-origin framing guard — frame-ancestors 'self' or
// X-Frame-Options SAMEORIGIN — would then BLOCK the frame, because a
// unique origin matches no other origin, not even itself. The unguessable
// capability token in the URL (128-bit, 1h TTL) is the real access control,
// so allow any ancestor and drop X-Frame-Options. Scripts still run because
// no script-src is imposed (only frame-ancestors).
//
// Applied to error responses too: an expired/unknown token (e.g. the
// server restarted and lost its in-memory store) must not flip the
// response back to the global DENY/'none' headers, or the panel iframe
// shows a blocked-frame error page instead of the 404.
func setArtifactPreviewHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "frame-ancestors *")
	w.Header().Del("X-Frame-Options")
}

func (s *Server) handleGetArtifact(w http.ResponseWriter, r *http.Request) {
	setArtifactPreviewHeaders(w)
	token := r.PathValue("token")
	if !validArtifactToken.MatchString(token) {
		errorResponse(w, "Artifact not found.", http.StatusNotFound)
		return
	}
	html, ok := s.artifacts.get(token)
	if !ok {
		errorResponse(w, "Artifact not found.", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := w.Write(html); err != nil {
		slog.Warn("artifact preview: failed to write response", "err", err)
	}
}
