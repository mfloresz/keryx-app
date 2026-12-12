package api

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/tools/filesystem"
	"golang.org/x/net/html"

	"keryx-server/internal/store"
)

// MCP favicon: on create/update of an HTTP MCP server we fetch the site's
// favicon through the SSRF-hardened client (public IPs only, same guard as
// fetch_url) and store it on the record, so plugin cards can show the real
// logo. Best-effort by design: any failure leaves the server icon-less
// (the frontend falls back to a generic icon) and never fails the
// create/update request. Loopback/private MCP URLs therefore never get an
// icon — the hardened dialer refuses them.

const (
	mcpIconMaxBytes       = 256 << 10
	mcpIconFetchTimeout   = 5 * time.Second
	mcpIconHomepageMaxLen = 512 << 10
)

var mcpIconExtensions = map[string]string{
	"image/png":                ".png",
	"image/jpeg":               ".jpg",
	"image/gif":                ".gif",
	"image/webp":               ".webp",
	"image/svg+xml":            ".svg",
	"image/x-icon":             ".ico",
	"image/vnd.microsoft.icon": ".ico",
	"image/avif":               ".avif",
}

// fetchMCPIcon GETs raw through the hardened client and, when the response
// is a reasonably sized image, returns its bytes plus a storage filename.
func fetchMCPIcon(ctx context.Context, raw string) ([]byte, string, bool) {
	target, err := validateFetchURL(raw)
	if err != nil {
		return nil, "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, "", false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; KeryxBot/1.0; +mcp-icon)")
	resp, err := fetchHTTPClient().Do(req)
	if err != nil {
		return nil, "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, mcpIconMaxBytes+1))
	if err != nil || len(data) == 0 || len(data) > mcpIconMaxBytes {
		return nil, "", false
	}
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	ext, ok := mcpIconExtensions[mediaType]
	if !ok {
		ext, ok = mcpIconExtensions[http.DetectContentType(data)]
	}
	if !ok {
		return nil, "", false
	}
	return data, "icon" + ext, true
}

// faviconHrefFromHTML scans the homepage for the first <link rel="icon">
// (including "shortcut icon") and returns its href.
func faviconHrefFromHTML(body []byte) string {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return ""
	}
	var href string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if href != "" {
			return
		}
		if n.Type == html.ElementNode && n.Data == "link" {
			rel, hrefAttr := "", ""
			for _, a := range n.Attr {
				switch a.Key {
				case "rel":
					rel = a.Val
				case "href":
					hrefAttr = a.Val
				}
			}
			for token := range strings.FieldsSeq(strings.ToLower(rel)) {
				if token == "icon" && hrefAttr != "" {
					href = hrefAttr
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return href
}

// fetchMCPFavicon discovers an MCP server's favicon: {origin}/favicon.ico
// first, then the homepage's <link rel="icon">. Both go through the
// SSRF-hardened client; redirects are re-validated by it too.
func fetchMCPFavicon(ctx context.Context, serverURL string) ([]byte, string, bool) {
	base, err := url.Parse(strings.TrimSpace(serverURL))
	if err != nil || base.Host == "" {
		return nil, "", false
	}
	origin := base.Scheme + "://" + base.Host
	if data, name, ok := fetchMCPIcon(ctx, origin+"/favicon.ico"); ok {
		return data, name, true
	}
	// Homepage fallback: many sites only advertise the icon via <link>.
	target, err := validateFetchURL(origin + "/")
	if err != nil {
		return nil, "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, "", false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; KeryxBot/1.0; +mcp-icon)")
	resp, err := fetchHTTPClient().Do(req)
	if err != nil {
		return nil, "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, mcpIconHomepageMaxLen))
	if err != nil {
		return nil, "", false
	}
	href := faviconHrefFromHTML(body)
	if href == "" {
		return nil, "", false
	}
	ref, err := url.Parse(href)
	if err != nil {
		return nil, "", false
	}
	return fetchMCPIcon(ctx, resp.Request.URL.ResolveReference(ref).String())
}

// syncMCPIcon reconciles the stored favicon after a create (previousURL
// empty) or an update. An unchanged URL with an icon already stored keeps
// it; a changed URL refetches and clears the stale icon on failure;
// servers created before icons existed (no icon stored, URL unchanged)
// retry on the next update so they heal without a backfill job. Stdio or
// URL-less servers never keep one. Best-effort: errors are swallowed.
func (s *Server) syncMCPIcon(ctx context.Context, userID string, srv *store.MCPServer, previousURL string) {
	if store.MCPTransportOf(srv.Transport) != store.MCPTransportHTTP || strings.TrimSpace(srv.URL) == "" {
		if srv.Icon != "" {
			if err := s.Store.ClearMCPIcon(userID, srv.ID); err != nil {
				slog.Warn("mcp icon: failed to clear icon", "server", srv.ID, "err", err)
			}
			srv.Icon = ""
		}
		return
	}
	if previousURL != "" && srv.URL == previousURL && srv.Icon != "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, mcpIconFetchTimeout)
	defer cancel()
	data, name, ok := fetchMCPFavicon(ctx, srv.URL)
	if !ok {
		if srv.Icon != "" {
			if err := s.Store.ClearMCPIcon(userID, srv.ID); err != nil {
				slog.Warn("mcp icon: failed to clear stale icon", "server", srv.ID, "err", err)
			}
			srv.Icon = ""
		}
		return
	}
	file, err := filesystem.NewFileFromBytes(data, name)
	if err != nil {
		return
	}
	if err := s.Store.SetMCPIcon(userID, srv.ID, file); err != nil {
		return
	}
	srv.Icon = name
}

// handleGetMCPIcon serves a server's stored favicon to its owner (mirrors
// the avatar endpoint: 204 when there is none).
func (s *Server) handleGetMCPIcon(w http.ResponseWriter, r *http.Request) {
	srv, ok := s.mcpServerForRequest(w, r)
	if !ok {
		return
	}
	userID, _ := userIDFromContext(r)
	data, mediaType, err := s.Store.GetMCPIconData(userID, srv.ID)
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}
