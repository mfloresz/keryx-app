package api

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"keryx-server/internal/store"
)

var testPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8Xw8AAwMCAO+ip1sAAAAASUVORK5CYII=")

// MCP tool results that reference remote images (e.g. generated images) must
// be persisted as chat attachments and rewritten to internal URLs, so the
// chat no longer depends on the remote host's CORS/expiry.
func TestPersistMcpImagesRewritesToAttachments(t *testing.T) {
	previous := fetchURLAllowPrivate
	fetchURLAllowPrivate = true
	t.Cleanup(func() { fetchURLAllowPrivate = previous })

	env := newAPITestEnv(t)
	u := testUser(t, env, "mcp-images@example.com")
	chat, err := env.store.SaveChat(&store.ChatRecord{Title: "img"}, u.User.ID)
	if err != nil {
		t.Fatalf("save chat: %v", err)
	}

	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/img.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(testPNG)
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>not an image</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer imgSrv.Close()

	text := "![desk](" + imgSrv.URL + "/img.png) again " + imgSrv.URL + "/img.png and a page " + imgSrv.URL + "/page"
	rewritten := env.server.persistMcpImages(context.Background(), chat.ID, u.User.ID, text)

	if strings.Contains(rewritten, imgSrv.URL+"/img.png") {
		t.Fatalf("image URL was not rewritten: %s", rewritten)
	}
	if !strings.Contains(rewritten, imgSrv.URL+"/page") {
		t.Fatalf("non-image URL must stay untouched: %s", rewritten)
	}
	m := regexp.MustCompile(`/api/attachments/(\w+)`).FindStringSubmatch(rewritten)
	if m == nil {
		t.Fatalf("no internal attachment URL in: %s", rewritten)
	}
	info, data, err := env.store.GetAttachmentData(m[1], u.User.ID)
	if err != nil {
		t.Fatalf("get persisted attachment: %v", err)
	}
	if info.MediaType != "image/png" || info.Filename != "img.png" {
		t.Fatalf("attachment info = %+v", info)
	}
	if len(data) != len(testPNG) {
		t.Fatalf("attachment bytes = %d bytes, want the original %d", len(data), len(testPNG))
	}

	// Unreachable image URLs are left untouched.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	text = "![gone](" + deadURL + "/gone.png)"
	if got := env.server.persistMcpImages(context.Background(), chat.ID, u.User.ID, text); got != text {
		t.Fatalf("unreachable image must be left as-is, got %s", got)
	}
}
