package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// ---- Admin endpoints ----

// webSearchConfigResponse is returned to admin users with configured status.
type webSearchConfigResponse struct {
	Enabled    bool `json:"enabled"`
	Configured bool `json:"configured"`
}

func (s *Server) handleAdminGetWebSearchConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.GetWebSearchConfig()
	if err != nil {
		internalError(w, r, "Failed to load web search config", err)
		return
	}

	resp := webSearchConfigResponse{
		Enabled:    cfg != nil && cfg.Enabled,
		Configured: cfg != nil && cfg.APIKey != "",
	}
	jsonResponse(w, resp, http.StatusOK)
}

func (s *Server) handleAdminSetWebSearchConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		APIKey  string `json:"apiKey"`
		Enabled bool   `json:"enabled"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// An empty apiKey keeps the existing one (store handles that), but we must
	// not allow enabling the feature with no key configured at all.
	existing, err := s.Store.GetWebSearchConfig()
	if err != nil {
		internalError(w, r, "Failed to load web search config", err)
		return
	}
	existingKey := ""
	if existing != nil {
		existingKey = existing.APIKey
	}
	if req.APIKey == "" && existingKey == "" && req.Enabled {
		errorResponse(w, "API key is required to enable web search", http.StatusBadRequest)
		return
	}

	if err := s.Store.UpsertWebSearchConfig(&store.WebSearchConfig{
		APIKey:  req.APIKey,
		Enabled: req.Enabled,
	}); err != nil {
		internalError(w, r, "Failed to save web search config", err)
		return
	}
	auditLog(r, "web_search_config.set", "", "enabled", req.Enabled)

	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// ---- Search Tool Definition ----

// searchToolInputSchema is the JSON Schema for the web_search tool's query parameter.
const searchToolInputSchema = `{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "The search query to look up on the web"
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters (e.g. 'Buscando el natalicio de Benito Juárez'). Shown in the activity timeline; omit it if unsure."
    }
  },
  "required": ["query"]
}`

// buildSearchToolDefinition returns the tool definition for web search.
func buildSearchToolDefinition() []ai.ToolDefinition {
	return []ai.ToolDefinition{
		{
			Name:        "web_search",
			Description: "Search the web for current, up-to-date information. Use this when the user asks for recent events, real-time data, or any information that may have changed since your training data cutoff.",
			InputSchema: searchToolInputSchema,
		},
	}
}

// ---- Public endpoint ----

// webSearchPublicResponse is returned to authenticated users — no API key exposed.
type webSearchPublicResponse struct {
	Enabled bool `json:"enabled"`
}

func (s *Server) handleWebSearchConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.GetWebSearchConfig()
	if err != nil {
		// If we can't load config, treat as disabled — don't break the frontend.
		slog.Error("Failed to load web search config for public endpoint", "err", err)
		jsonResponse(w, webSearchPublicResponse{Enabled: false}, http.StatusOK)
		return
	}
	jsonResponse(w, webSearchPublicResponse{
		Enabled: cfg != nil && cfg.Enabled && cfg.APIKey != "",
	}, http.StatusOK)
}

// execWebSearchTool runs one web_search tool call with graceful degradation:
// a Brave failure is handed to the model as tool output instead of failing
// the whole stream (which would also kill title generation after the error).
//
// The citations are reported through onSource so the client can render a
// source list next to the answer.
func execWebSearchTool(ctx context.Context, gate *pacingLimiter, braveAPIKey, chatID, userID string, rawInput json.RawMessage, onSource func(title, url string)) (string, error) {
	var params struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(rawInput, &params); err != nil {
		return "", fmt.Errorf("invalid web_search params: %w", err)
	}
	result, err := callBraveSearch(ctx, gate, braveAPIKey, params.Query, 10)
	if err != nil {
		slog.Warn("Brave search tool call failed", "err", err, "chat", chatID, "user", userID)
		return "Web search is temporarily unavailable. Continue answering from your own knowledge and mention that the live search failed.", nil
	}
	if onSource != nil {
		for _, c := range result.Citations {
			onSource(c.Title, c.URL)
		}
	}
	return result.Results, nil
}

// ---- Brave Search Integration ----

// searchCitation is a single web result, reported to the client so it can
// render a clickable source list.
type searchCitation struct {
	Title string
	URL   string
}

// braveSearchResult holds the formatted search results from Brave.
type braveSearchResult struct {
	Results   string // Formatted text with search results
	Citations []searchCitation
}

// Brave plan limits (Free): 1 request/second and 2,000 requests/month,
// both attached to the single server-side API key — so the pacing gate is
// global to the process, not per user or per chat (see pacingLimiter). If
// the plan is upgraded, only braveSearchMinInterval needs to change.
const (
	braveSearchMinInterval  = 1100 * time.Millisecond // >1s: stay under the 1 req/s ceiling with margin
	braveSearchMaxWait      = 10 * time.Second        // fail soft rather than queue a run longer than this
	braveSearchMaxRetries   = 2                       // retries after a 429, on top of the first attempt
	braveSearchMaxRetryWait = 15 * time.Second        // never sleep-retry longer than this per attempt
	braveSearchCallTimeout  = 45 * time.Second        // whole tool call: pacing waits + retries + requests
)

// braveSearchEndpoint is a var so tests can point the client at an
// httptest server (same pattern as fetchURLAllowPrivate).
var braveSearchEndpoint = "https://api.search.brave.com/res/v1/web/search"

// braveRetryBase is the first fallback backoff when Brave sends no
// Retry-After; it doubles per retry. A var for tests.
var braveRetryBase = time.Second

// braveSearchGate returns the process-wide Brave pacing limiter, building
// it on first use so zero-value Servers (tests) still get one.
func (s *Server) braveSearchGate() *pacingLimiter {
	s.braveLimiterMu.Lock()
	defer s.braveLimiterMu.Unlock()
	if s.braveLimiter == nil {
		s.braveLimiter = newPacingLimiter(braveSearchMinInterval, braveSearchMaxWait)
	}
	return s.braveLimiter
}

// braveHTTPError is a non-200 Brave response. retryAfter/quotaExhausted
// are parsed from a 429 (see parseBraveRateLimit) so the retry loop can
// tell "wait a second and retry" (per-second limit) apart from "the
// monthly quota is gone" (retrying is pointless).
type braveHTTPError struct {
	status         int
	body           string
	retryAfter     time.Duration
	quotaExhausted bool
}

func (e *braveHTTPError) Error() string {
	return fmt.Sprintf("brave search returned %d: %s", e.status, e.body)
}

// parseBraveRateLimit extracts the retry guidance from a 429: the
// Retry-After header (delta-seconds or HTTP-date) wins; otherwise the
// body's meta block tells us whether the per-second rate or the monthly
// quota is the binding limit. quotaLimit<=0 in the body means unknown.
func parseBraveRateLimit(h http.Header, body []byte) (retryAfter time.Duration, quotaExhausted bool) {
	if raw := strings.TrimSpace(h.Get("Retry-After")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs >= 0 {
			retryAfter = time.Duration(secs) * time.Second
		} else if t, err := http.ParseTime(raw); err == nil {
			if d := time.Until(t); d > 0 {
				retryAfter = d
			}
		}
	}
	var payload struct {
		Error struct {
			Meta struct {
				QuotaLimit   int64 `json:"quota_limit"`
				QuotaCurrent int64 `json:"quota_current"`
			} `json:"meta"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err == nil {
		m := payload.Error.Meta
		quotaExhausted = m.QuotaLimit > 0 && m.QuotaCurrent >= m.QuotaLimit
	}
	return retryAfter, quotaExhausted
}

// callBraveSearch performs a Brave Web Search API call with the given query.
// Always sends units=metric and safesearch=off as per requirements.
//
// Every attempt — including retries — first reserves a slot on the shared
// pacing gate, so concurrent chats/runs cannot burst past the plan's
// per-second ceiling. A 429 pauses the gate for everyone (Retry-After if
// Brave sent one, else exponential backoff) and is retried up to
// braveSearchMaxRetries times, unless the monthly quota is exhausted or
// the suggested wait is implausibly long. Waits honour ctx, so stopping a
// stream also stops a queued or backing-off search.
func callBraveSearch(ctx context.Context, gate *pacingLimiter, apiKey, query string, count int) (*braveSearchResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, braveSearchCallTimeout)
	defer cancel()

	for attempt := 0; ; attempt++ {
		if err := gate.Wait(ctx); err != nil {
			return nil, fmt.Errorf("brave search rate limit wait: %w", err)
		}
		result, err := callBraveSearchOnce(ctx, apiKey, query, count)
		if err == nil {
			return result, nil
		}
		var httpErr *braveHTTPError
		if !errors.As(err, &httpErr) || httpErr.status != http.StatusTooManyRequests ||
			httpErr.quotaExhausted || attempt >= braveSearchMaxRetries {
			return nil, err
		}
		wait := httpErr.retryAfter
		if wait <= 0 {
			wait = braveRetryBase << attempt
		}
		if wait > braveSearchMaxRetryWait {
			return nil, err
		}
		// Pause the shared gate so other chats back off too, then sleep
		// out our own retry delay. Pause is an absolute deadline, so
		// the sleep + the next Wait do not stack.
		gate.Pause(wait)
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("brave search retry wait: %w", ctx.Err())
		}
	}
}

// callBraveSearchOnce is a single HTTP attempt (no pacing, no retries).
func callBraveSearchOnce(ctx context.Context, apiKey, query string, count int) (*braveSearchResult, error) {
	if count <= 0 || count > 20 {
		count = 10
	}

	params := url.Values{}
	params.Set("q", query)
	params.Set("count", fmt.Sprintf("%d", count))
	params.Set("units", "metric")
	params.Set("safesearch", "off")

	reqURL := braveSearchEndpoint + "?" + params.Encode()

	req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	// NOTE: do NOT set "Accept-Encoding: gzip" manually — Go's http.Transport
	// only decompresses gzip transparently when it adds the header itself.
	req.Header.Set("X-Subscription-Token", apiKey)

	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			// Never forward the subscription token to a different host:
			// Go only strips known-sensitive headers, not custom ones.
			if len(via) > 0 && next.URL.Host != via[0].URL.Host {
				next.Header.Del("X-Subscription-Token")
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("brave search request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		httpErr := &braveHTTPError{status: resp.StatusCode, body: string(body)}
		if resp.StatusCode == http.StatusTooManyRequests {
			retryAfter, quotaExhausted := parseBraveRateLimit(resp.Header, body)
			httpErr.retryAfter = retryAfter
			httpErr.quotaExhausted = quotaExhausted
		}
		return nil, httpErr
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("read brave response: %w", err)
	}

	result, err := parseBraveResponse(body)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// parseBraveResponse turns a raw Brave payload into the formatted text the
// model receives and the citations the client renders as a source list.
func parseBraveResponse(body []byte) (*braveSearchResult, error) {
	var braveResp struct {
		Query struct {
			Original string `json:"original"`
		} `json:"query"`
		Web *struct {
			Results []struct {
				Title   string `json:"title"`
				URL     string `json:"url"`
				Snippet string `json:"description"`
			} `json:"results"`
		} `json:"web"`
		News *struct {
			Results []struct {
				Title   string `json:"title"`
				URL     string `json:"url"`
				Snippet string `json:"description"`
				Age     string `json:"age"`
				Source  string `json:"source"`
			} `json:"results"`
		} `json:"news"`
	}

	if err := json.Unmarshal(body, &braveResp); err != nil {
		return nil, fmt.Errorf("parse brave response: %w", err)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Web search results for query: %s\n\n", braveResp.Query.Original))

	var citations []searchCitation

	if braveResp.Web != nil && len(braveResp.Web.Results) > 0 {
		sb.WriteString("=== Web Results ===\n")
		for i, r := range braveResp.Web.Results {
			sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, r.Title))
			sb.WriteString(fmt.Sprintf("   URL: %s\n", r.URL))
			sb.WriteString(fmt.Sprintf("   Snippet: %s\n", r.Snippet))
			sb.WriteString("\n")
			citations = append(citations, searchCitation{Title: r.Title, URL: r.URL})
		}
	}

	if braveResp.News != nil && len(braveResp.News.Results) > 0 {
		sb.WriteString("=== News Results ===\n")
		for i, r := range braveResp.News.Results {
			sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, r.Title))
			sb.WriteString(fmt.Sprintf("   Source: %s\n", r.Source))
			sb.WriteString(fmt.Sprintf("   Age: %s\n", r.Age))
			sb.WriteString(fmt.Sprintf("   URL: %s\n", r.URL))
			sb.WriteString(fmt.Sprintf("   Snippet: %s\n", r.Snippet))
			sb.WriteString("\n")
			citations = append(citations, searchCitation{Title: r.Title, URL: r.URL})
		}
	}

	return &braveSearchResult{Results: sb.String(), Citations: citations}, nil
}

// buildFetchSystemPrompt returns the prompt section advertising fetch_url
// when it is available without web_search (agent-enabled fetch only), so
// the model knows it can open URLs the user provides.
func (s *Server) buildFetchSystemPrompt() string {
	return `

---

### Web page access

You have access to the "fetch_url" tool, which opens a specific URL and returns its readable content as Markdown. When the user provides a URL (or a result needs reading in full), open it with fetch_url before answering about its contents — do not claim you cannot access links.`
}

// searchPrompt returns a system prompt section instructing the model
// that web search via tool calling is available.
func (s *Server) buildSearchSystemPrompt() string {
	return `

---

### Web Research

You have access to the "web_search" tool. Use it to search the web for current, up-to-date information whenever the user asks about recent events, real-time data, or any topic that may require recent knowledge. When a result looks relevant, open it with the "fetch_url" tool to read the full page before answering from snippets alone. When you receive search results, synthesize them and cite sources by URL. Do not claim that you lack internet access or browsing capability — the tools are available for you to use.`
}
