package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// MCP image persistence: generation tools (Krea and friends) return remote
// image URLs in their text results. Left as-is, the chat only stores the URL
// string — the image then depends on the remote host's CORS policy for
// download and breaks when the URL expires. Instead, image URLs in tool
// results are downloaded server-side (through the same SSRF-safe client as
// fetch_url), stored as attachments of the current chat, and rewritten to
// /api/attachments/{id} before the model sees them, so replies embed durable
// internal URLs that download through the authenticated attachment path.

const maxMcpImagesPerCall = 4

var (
	mcpMarkdownImageRe = regexp.MustCompile(`!\[[^\]]*\]\(\s*(https?://[^\s)]+)`)
	mcpBareURLRe       = regexp.MustCompile(`https?://[^\s)"'<>]+`)
)

var mcpImageExtensions = map[string]string{
	".png":  ".png",
	".jpg":  ".jpg",
	".jpeg": ".jpg",
	".gif":  ".gif",
	".webp": ".webp",
}

// persistMcpImages downloads image URLs found in an MCP tool result into the
// chat's attachments and rewrites them to internal attachment URLs. Any
// failure (unreachable, non-image bytes, too large) leaves that URL as-is.
func (s *Server) persistMcpImages(ctx context.Context, chatID, ownerID, text string) string {
	if chatID == "" || ownerID == "" || !strings.Contains(text, "http") {
		return text
	}
	seen := map[string]bool{}
	var urls []string
	add := func(u string) {
		if u != "" && !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	for _, m := range mcpMarkdownImageRe.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	for _, u := range mcpBareURLRe.FindAllString(text, -1) {
		if parsed, err := url.Parse(u); err == nil {
			if _, ok := mcpImageExtensions[strings.ToLower(path.Ext(parsed.Path))]; ok {
				add(u)
			}
		}
	}
	if len(urls) > maxMcpImagesPerCall {
		urls = urls[:maxMcpImagesPerCall]
	}
	for _, u := range urls {
		if replacement, ok := s.persistOneMcpImage(ctx, chatID, ownerID, u); ok {
			text = strings.ReplaceAll(text, u, replacement)
		}
	}
	return text
}

func mcpImageFilename(rawURL, mediaType string, data []byte) string {
	if parsed, err := url.Parse(rawURL); err == nil {
		if ext := strings.ToLower(path.Ext(parsed.Path)); ext != "" {
			if _, ok := mcpImageExtensions[ext]; ok {
				return sanitizeAttachmentFilename(path.Base(parsed.Path))
			}
		}
	}
	ext := ".png"
	switch mediaType {
	case "image/jpeg":
		ext = ".jpg"
	case "image/gif":
		ext = ".gif"
	case "image/webp":
		ext = ".webp"
	}
	sum := sha256.Sum256([]byte(rawURL))
	return "mcp-" + hex.EncodeToString(sum[:])[:12] + ext
}

func (s *Server) persistOneMcpImage(ctx context.Context, chatID, ownerID, rawURL string) (string, bool) {
	target, err := validateFetchURL(rawURL)
	if err != nil {
		return "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; KeryxBot/1.0; +mcp-images)")
	resp, err := fetchHTTPClient().Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAttachmentBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxAttachmentBytes {
		return "", false
	}
	filename := mcpImageFilename(rawURL, resp.Header.Get("Content-Type"), data)
	mediaType, ok := validateAttachment(filename, data)
	if !ok {
		return "", false
	}
	info, err := s.Store.SaveAttachment(chatID, ownerID, filename, mediaType, data, "", nil)
	if err != nil {
		return "", false
	}
	return "/api/attachments/" + info.ID, true
}
