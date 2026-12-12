package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html"

	"keryx-server/internal/ai"
)

// fetch_url tool: opens a specific URL and returns its readable content as
// Markdown (extracted from HTML with golang.org/x/net/html, pure Go).
//
// SSRF policy: only http/https, no embedded credentials, redirects capped,
// and every dial (initial and TLS) resolves the host and refuses non-public
// addresses (loopback, private, link-local incl. cloud metadata, multicast,
// unspecified), which also closes the DNS-rebinding gap between validation
// and connection. fetchURLAllowPrivate exists solely so tests can point the
// tool at httptest servers on loopback.

const (
	fetchURLTimeout       = 20 * time.Second
	fetchURLMaxBytes      = 2_000_000 // hard read cap on the response body
	fetchURLDefaultChars  = 60_000    // ~15k tokens of extracted content
	fetchURLMaxRedirects  = 5
	fetchURLMaxCharsLimit = 200_000
)

// fetchURLAllowPrivate disables the public-IP filter (tests only).
var fetchURLAllowPrivate bool

// ---- Tool definition ----

const fetchURLToolInputSchema = `{
  "type": "object",
  "properties": {
    "url": {
      "type": "string",
      "description": "The absolute http(s) URL to open (e.g. a search result URL or a link the user provided)"
    },
    "max_chars": {
      "type": "integer",
      "description": "Optional cap on returned characters (default 60000, max 200000)"
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters (e.g. 'Leyendo la página de Wikipedia'). Shown in the activity timeline; omit it if unsure."
    }
  },
  "required": ["url"]
}`

func buildFetchURLToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "fetch_url",
		Description: "Open a specific URL and read its page content as Markdown. Use it to read a search result in full, documentation, an article, or any link the user provided. Returns the page title plus extracted text; use max_chars to read more of a long page.",
		InputSchema: fetchURLToolInputSchema,
	}
}

// ---- SSRF-safe client ----

// isPublicIP reports whether ip is a globally routable unicast address.
func isPublicIP(ip net.IP) bool {
	return ip != nil && ip.IsGlobalUnicast() && !ip.IsPrivate()
}

// publicIPs resolves host and keeps only public addresses. When private
// addresses are allowed (tests) it returns whatever resolved.
func publicIPs(ctx context.Context, host string) ([]net.IP, error) {
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if fetchURLAllowPrivate {
		return ips, nil
	}
	out := ips[:0]
	for _, ip := range ips {
		if isPublicIP(ip) {
			out = append(out, ip)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("host %s does not resolve to a public address", host)
	}
	return out, nil
}

func fetchDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := publicIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	var lastErr error
	for _, ip := range ips {
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func fetchDialTLSContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := publicIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	var lastErr error
	for _, ip := range ips {
		raw, err := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err != nil {
			lastErr = err
			continue
		}
		conn := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
		if err := conn.HandshakeContext(ctx); err != nil {
			raw.Close()
			lastErr = err
			continue
		}
		return conn, nil
	}
	return nil, lastErr
}

// sharedFetchHTTPClient is built once: a fresh Transport per call would
// abandon idle connections (and their goroutines) without expiry.
var sharedFetchHTTPClient = newFetchHTTPClient()

func fetchHTTPClient() *http.Client {
	return sharedFetchHTTPClient
}

func newFetchHTTPClient() *http.Client {
	tr := &http.Transport{
		DialContext:           fetchDialContext,
		DialTLSContext:        fetchDialTLSContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   4,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   fetchURLTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= fetchURLMaxRedirects {
				return fmt.Errorf("too many redirects")
			}
			if _, err := validateFetchURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

// validateFetchURL parses raw and applies the static SSRF rules (scheme,
// credentials, resolvable-to-public when the filter is active).
func validateFetchURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("only http and https URLs are allowed")
	}
	if u.Host == "" {
		return nil, fmt.Errorf("missing host")
	}
	if u.User != nil {
		return nil, fmt.Errorf("URLs with embedded credentials are not allowed")
	}
	if !fetchURLAllowPrivate {
		if _, err := publicIPs(context.Background(), u.Hostname()); err != nil {
			return nil, err
		}
	}
	return u, nil
}

// ---- Tool execution ----

type fetchURLInput struct {
	URL      string `json:"url"`
	MaxChars int    `json:"max_chars"`
}

// execFetchURLTool runs one fetch_url call. Like web_search, failures are
// soft tool outputs so the model can course-correct instead of dying. The
// page title/URL are reported through onSource for the citation list.
func execFetchURLTool(ctx context.Context, input json.RawMessage, onSource func(title, url string)) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var params fetchURLInput
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid fetch_url params: %w", err)
	}
	target, err := validateFetchURL(params.URL)
	if err != nil {
		return fmt.Sprintf("fetch_url blocked: %v", err), nil
	}
	maxChars := params.MaxChars
	if maxChars <= 0 {
		maxChars = fetchURLDefaultChars
	}
	if maxChars > fetchURLMaxCharsLimit {
		maxChars = fetchURLMaxCharsLimit
	}

	ctx, cancel := context.WithTimeout(ctx, fetchURLTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", fmt.Errorf("invalid fetch_url params: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; KeryxBot/1.0; +fetch_url)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,text/markdown;q=0.9,*/*;q=0.5")

	resp, err := fetchHTTPClient().Do(req)
	if err != nil {
		return fmt.Sprintf("fetch_url failed to open %s: %v", target, err), nil
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Sprintf("fetch_url got HTTP %d for %s", resp.StatusCode, resp.Request.URL), nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, fetchURLMaxBytes))
	if err != nil {
		return fmt.Sprintf("fetch_url failed reading %s: %v", target, err), nil
	}
	finalURL := resp.Request.URL.String()
	mediaType := strings.ToLower(strings.Split(resp.Header.Get("Content-Type"), ";")[0])

	var title, content string
	switch {
	case mediaType == "text/html" || mediaType == "application/xhtml+xml" || mediaType == "":
		title, content = extractHTMLMarkdown(body, resp.Request.URL)
	case strings.HasPrefix(mediaType, "text/") || mediaType == "application/json":
		content = string(body)
		title = resp.Request.URL.Hostname()
	default:
		return fmt.Sprintf("fetch_url: unsupported content type %q at %s (only HTML/text pages can be read)", mediaType, finalURL), nil
	}

	content = ai.TruncateText(content, maxChars)
	if onSource != nil {
		onSource(title, finalURL)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "URL: %s\nTitle: %s\n\n%s", finalURL, title, content)
	return b.String(), nil
}

// ---- HTML -> Markdown extraction (golang.org/x/net/html) ----

// Elements whose content never carries article text.
var fetchSkipElements = map[string]bool{
	"script": true, "style": true, "noscript": true, "svg": true,
	"iframe": true, "nav": true, "footer": true, "aside": true,
	"form": true, "button": true, "select": true, "textarea": true,
	"input": true, "header": true,
}

func extractHTMLMarkdown(body []byte, base *url.URL) (title string, md string) {
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return "", strings.TrimSpace(string(body))
	}
	title = firstElementText(doc, "title")

	root := findContentRoot(doc)
	var b strings.Builder
	renderBlockChildren(root, base, &b)
	out := collapseBlankLines(b.String())
	if out == "" {
		// Fall back to the whole document text.
		renderBlockChildren(doc, base, &b)
		out = collapseBlankLines(b.String())
	}
	return title, out
}

// findContentRoot prefers <article>, then <main>, then <body>.
func findContentRoot(n *html.Node) *html.Node {
	for _, tag := range []string{"article", "main", "body"} {
		if el := findFirstElement(n, tag); el != nil {
			return el
		}
	}
	return n
}

func findFirstElement(n *html.Node, tag string) *html.Node {
	if n.Type == html.ElementNode && n.Data == tag {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if el := findFirstElement(c, tag); el != nil {
			return el
		}
	}
	return nil
}

func firstElementText(n *html.Node, tag string) string {
	el := findFirstElement(n, tag)
	if el == nil {
		return ""
	}
	return strings.Join(strings.Fields(elementText(el)), " ")
}

func elementText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(c *html.Node) {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
		for k := c.FirstChild; k != nil; k = k.NextSibling {
			walk(k)
		}
	}
	walk(n)
	return b.String()
}

func attrVal(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// blockTags are elements rendered as their own block (blank-line separated).
var fetchBlockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "main": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"ul": true, "ol": true, "blockquote": true, "pre": true, "table": true,
	"li": true, "tr": true, "figure": true, "figcaption": true, "hr": true,
}

func renderBlockChildren(n *html.Node, base *url.URL, b *strings.Builder) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		renderNode(c, base, b)
	}
}

func renderNode(n *html.Node, base *url.URL, b *strings.Builder) {
	if n.Type == html.TextNode {
		b.WriteString(n.Data)
		return
	}
	if n.Type != html.ElementNode {
		return
	}
	tag := n.Data
	if fetchSkipElements[tag] {
		return
	}
	switch {
	case tag == "br":
		b.WriteString("\n")
		return
	case tag == "hr":
		b.WriteString("\n\n---\n\n")
		return
	case tag == "pre":
		b.WriteString("\n\n```\n" + strings.TrimRight(elementText(n), "\n") + "\n```\n\n")
		return
	case tag == "img":
		if alt := strings.TrimSpace(attrVal(n, "alt")); alt != "" {
			b.WriteString("[" + alt + "]")
		}
		return
	case strings.HasPrefix(tag, "h") && len(tag) == 2 && tag[1] >= '1' && tag[1] <= '6':
		level := int(tag[1] - '0')
		b.WriteString("\n\n" + strings.Repeat("#", level) + " " + strings.TrimSpace(renderInline(n, base)) + "\n\n")
		return
	case tag == "li":
		b.WriteString("\n- " + strings.TrimSpace(renderInlineOrBlocks(n, base)))
		return
	case tag == "blockquote":
		inner := strings.TrimSpace(renderInlineOrBlocks(n, base))
		for line := range strings.SplitSeq(inner, "\n") {
			b.WriteString("\n> " + line)
		}
		b.WriteString("\n")
		return
	case tag == "tr":
		var cells []string
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
				cells = append(cells, strings.Join(strings.Fields(renderInline(c, base)), " "))
			}
		}
		if len(cells) > 0 {
			b.WriteString("\n" + strings.Join(cells, " | "))
		}
		return
	case fetchBlockTags[tag]:
		renderBlockChildren(n, base, b)
		b.WriteString("\n\n")
		return
	default:
		// Inline element at block level.
		b.WriteString(renderInlineNode(n, base))
	}
}

// renderInlineOrBlocks renders a node's content mixing inline markup and
// nested blocks (used for li/blockquote).
func renderInlineOrBlocks(n *html.Node, base *url.URL) string {
	var b strings.Builder
	renderBlockChildren(n, base, &b)
	return b.String()
}

// renderInline renders the phrasing content of a node's children.
func renderInline(n *html.Node, base *url.URL) string {
	var b strings.Builder
	for k := n.FirstChild; k != nil; k = k.NextSibling {
		b.WriteString(renderInlineNode(k, base))
	}
	return b.String()
}

// renderInlineNode renders one node as inline markup (recursing into
// children for container elements).
func renderInlineNode(c *html.Node, base *url.URL) string {
	if c.Type == html.TextNode {
		return c.Data
	}
	if c.Type != html.ElementNode {
		return ""
	}
	if fetchSkipElements[c.Data] {
		return ""
	}
	switch c.Data {
	case "br":
		return "\n"
	case "strong", "b":
		inner := strings.TrimSpace(renderInline(c, base))
		if inner == "" {
			return ""
		}
		return "**" + inner + "**"
	case "em", "i":
		inner := strings.TrimSpace(renderInline(c, base))
		if inner == "" {
			return ""
		}
		return "*" + inner + "*"
	case "code":
		return "`" + strings.TrimSpace(elementText(c)) + "`"
	case "a":
		text := strings.TrimSpace(renderInline(c, base))
		href := attrVal(c, "href")
		if href != "" && !strings.HasPrefix(href, "#") && !strings.HasPrefix(href, "javascript:") {
			if base != nil {
				if u, err := base.Parse(href); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
					href = u.String()
				} else {
					href = ""
				}
			}
		} else {
			href = ""
		}
		if href != "" && text != "" {
			return "[" + text + "](" + href + ")"
		}
		return text
	case "img":
		if alt := strings.TrimSpace(attrVal(c, "alt")); alt != "" {
			return "[" + alt + "]"
		}
		return ""
	case "pre":
		return "\n" + elementText(c) + "\n"
	default:
		out := renderInline(c, base)
		if fetchBlockTags[c.Data] {
			out += "\n"
		}
		return out
	}
}

func collapseBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	blank := true // trim leading blanks
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			if blank {
				continue
			}
			blank = true
			out = append(out, "")
			continue
		}
		blank = false
		out = append(out, strings.TrimRight(line, " \t"))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}
