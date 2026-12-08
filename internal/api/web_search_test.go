package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestParseBraveResponseCollectsCitations verifies the Brave payload is
// turned into both the formatted text (for the model) and the citations
// (for the client's source list).
func TestParseBraveResponseCollectsCitations(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"query": map[string]any{"original": "keryx"},
		"web": map[string]any{
			"results": []map[string]any{
				{"title": "First result", "url": "https://a.example", "description": "First snippet"},
				{"title": "Second result", "url": "https://b.example", "description": "Second snippet"},
			},
		},
		"news": map[string]any{
			"results": []map[string]any{
				{"title": "News item", "url": "https://c.example", "description": "News snippet", "source": "Wire", "age": "1h"},
			},
		},
	})

	result, err := parseBraveResponse(payload)
	if err != nil {
		t.Fatalf("parseBraveResponse: %v", err)
	}

	if len(result.Citations) != 3 {
		t.Fatalf("expected 3 citations, got %d: %+v", len(result.Citations), result.Citations)
	}
	if result.Citations[0].Title != "First result" || result.Citations[0].URL != "https://a.example" {
		t.Errorf("unexpected first citation: %+v", result.Citations[0])
	}
	if result.Citations[2].Title != "News item" || result.Citations[2].URL != "https://c.example" {
		t.Errorf("unexpected news citation: %+v", result.Citations[2])
	}

	// The model still gets the URLs in the text it receives.
	for _, want := range []string{"https://a.example", "https://b.example", "https://c.example", "First result"} {
		if !strings.Contains(result.Results, want) {
			t.Errorf("expected the formatted results to contain %q, got:\n%s", want, result.Results)
		}
	}
}

// TestParseBraveResponseWithoutResults makes sure an empty response does not
// break the tool.
func TestParseBraveResponseWithoutResults(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"query": map[string]any{"original": "nada"},
	})

	result, err := parseBraveResponse(payload)
	if err != nil {
		t.Fatalf("parseBraveResponse: %v", err)
	}
	if len(result.Citations) != 0 {
		t.Fatalf("expected no citations, got %d", len(result.Citations))
	}
	if !strings.Contains(result.Results, "nada") {
		t.Errorf("expected the query in the results, got:\n%s", result.Results)
	}
}

// ---- Rate-limit handling ----

const braveOKPayload = `{"query":{"original":"keryx"},"web":{"results":[{"title":"First","url":"https://a.example","description":"First snippet"}]}}`

// brave429Body mirrors a real Free-plan per-second 429 (quota far from exhausted).
const brave429Body = `{"type":"ErrorResponse","error":{"id":"2337b2eb-56b0-47c2-8e68-65c544da06bd","status":429,"detail":"Request rate limit exceeded for plan","meta":{"plan":"Free","rate_limit":1,"rate_current":1,"quota_limit":2000,"quota_current":17,"org_rate_limit":null,"org_rate_current":0,"component":"rate_limiter"},"code":"RATE_LIMITED"}}`

// braveQuotaBody is the same 429 shape with the monthly quota exhausted.
const braveQuotaBody = `{"type":"ErrorResponse","error":{"id":"x","status":429,"detail":"Request rate limit exceeded for plan","meta":{"plan":"Free","rate_limit":1,"rate_current":1,"quota_limit":2000,"quota_current":2000},"code":"RATE_LIMITED"}}`

// useBraveTestServer points the Brave client at srv and shrinks the retry
// backoff so tests stay fast.
func useBraveTestServer(t *testing.T, srv *httptest.Server) {
	t.Helper()
	oldEndpoint, oldBase := braveSearchEndpoint, braveRetryBase
	braveSearchEndpoint, braveRetryBase = srv.URL, 10*time.Millisecond
	t.Cleanup(func() {
		braveSearchEndpoint, braveRetryBase = oldEndpoint, oldBase
	})
}

func fastGate() *pacingLimiter {
	return newPacingLimiter(5*time.Millisecond, 5*time.Second)
}

// TestCallBraveSearchRetriesOn429 verifies a per-second 429 is retried
// (after the gate pause) and the eventual success is returned.
func TestCallBraveSearchRetriesOn429(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(brave429Body))
			return
		}
		_, _ = w.Write([]byte(braveOKPayload))
	}))
	defer srv.Close()
	useBraveTestServer(t, srv)

	result, err := callBraveSearch(context.Background(), fastGate(), "key", "keryx", 10)
	if err != nil {
		t.Fatalf("callBraveSearch: %v", err)
	}
	if got := hits.Load(); got != 2 {
		t.Errorf("expected 2 upstream calls (429 + retry), got %d", got)
	}
	if len(result.Citations) != 1 {
		t.Errorf("expected 1 citation after retry, got %d", len(result.Citations))
	}
}

// TestCallBraveSearchDoesNotRetryQuotaExhausted verifies a 429 caused by
// the monthly quota fails immediately instead of burning retries.
func TestCallBraveSearchDoesNotRetryQuotaExhausted(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(braveQuotaBody))
	}))
	defer srv.Close()
	useBraveTestServer(t, srv)

	_, err := callBraveSearch(context.Background(), fastGate(), "key", "keryx", 10)
	if err == nil {
		t.Fatal("expected error on quota-exhausted 429, got nil")
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("expected exactly 1 upstream call (no retry), got %d", got)
	}
}

// TestCallBraveSearchDoesNotRetryNon429 verifies other failures are not retried.
func TestCallBraveSearchDoesNotRetryNon429(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	defer srv.Close()
	useBraveTestServer(t, srv)

	if _, err := callBraveSearch(context.Background(), fastGate(), "key", "keryx", 10); err == nil {
		t.Fatal("expected error on HTTP 500, got nil")
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("expected exactly 1 upstream call (no retry), got %d", got)
	}
}

// TestExecWebSearchToolDegradesAfterRetries verifies the tool still
// fails soft (model-readable message, no error) once retries run out.
func TestExecWebSearchToolDegradesAfterRetries(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(brave429Body))
	}))
	defer srv.Close()
	useBraveTestServer(t, srv)

	out, err := execWebSearchTool(context.Background(), fastGate(), "key", "chat1", "user1",
		json.RawMessage(`{"query":"keryx"}`), nil)
	if err != nil {
		t.Fatalf("execWebSearchTool: %v", err)
	}
	if !strings.Contains(out, "temporarily unavailable") {
		t.Errorf("expected soft-degradation message, got %q", out)
	}
	if got, want := hits.Load(), int32(1+braveSearchMaxRetries); got != want {
		t.Errorf("expected %d upstream calls (attempt + retries), got %d", want, got)
	}
}

// TestParseBraveRateLimit covers Retry-After parsing and quota detection.
func TestParseBraveRateLimit(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", "3")
	retryAfter, exhausted := parseBraveRateLimit(h, []byte(brave429Body))
	if retryAfter != 3*time.Second {
		t.Errorf("Retry-After seconds: expected 3s, got %v", retryAfter)
	}
	if exhausted {
		t.Error("quota 17/2000 must not count as exhausted")
	}

	_, exhausted = parseBraveRateLimit(http.Header{}, []byte(braveQuotaBody))
	if !exhausted {
		t.Error("quota 2000/2000 must count as exhausted")
	}

	h.Set("Retry-After", time.Now().Add(2*time.Second).UTC().Format(http.TimeFormat))
	retryAfter, _ = parseBraveRateLimit(h, []byte(brave429Body))
	if retryAfter <= 0 || retryAfter > 2*time.Second {
		t.Errorf("Retry-After HTTP-date: expected within (0,2s], got %v", retryAfter)
	}
}
