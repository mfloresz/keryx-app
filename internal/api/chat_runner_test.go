package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// failingProvider always fails before emitting a chunk, which is the case
// that used to leave an empty assistant bubble with nothing persisted.
type failingProvider struct {
	err error
}

func (p *failingProvider) Chat(context.Context, ai.ChatRequest) (string, error) {
	return "", p.err
}

func (p *failingProvider) ChatStream(context.Context, ai.ChatRequest, func(ai.StreamChunk)) (ai.ChatStreamResult, error) {
	return ai.ChatStreamResult{}, p.err
}

func (p *failingProvider) GenerateTitle(context.Context, string, string, string) (string, error) {
	return "", p.err
}

func TestStreamChatRunPersistsFailureForReload(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "stream-error@example.com")
	saved, err := env.store.SaveChat(&store.ChatRecord{
		OwnerID:    u.User.ID,
		Title:      "Failure",
		Visibility: "private",
		Messages:   json.RawMessage("[]"),
		Votes:      json.RawMessage("[]"),
	}, u.User.ID)
	if err != nil {
		t.Fatalf("save chat: %v", err)
	}
	chatID := saved.ID

	upstream := errors.New(`chat stream: chat stream: error, status code: 503, status: 503 Service Unavailable, body: {"detail":"No instances available (yet) for chute_id='x'"}`)
	p := chatRunParams{
		chatID:             chatID,
		userID:             u.User.ID,
		model:              "OpenUncensored/Inkling-2-Mini-Uncensored-TEE",
		messages:           []ai.ChatMessage{{Role: "user", Content: "news please"}},
		fullMessages:       []ai.ChatMessage{{Role: "user", Content: "news please"}},
		provider:           &failingProvider{err: upstream},
		userMessageID:      "user_1",
		assistantMessageID: "assistant_error_1",
	}

	var events chan streamEvent
	active := env.server.startChatRun(p, func(a *activeStream) {
		events, _ = a.subscribe()
	})
	select {
	case <-active.done:
	case <-time.After(2 * time.Second):
		t.Fatal("the failed run never finished")
	}

	// The assistant message is durable: a reload can explain what happened
	// and the regenerate button targets the persisted id.
	msgs, err := env.store.ChatMessages(chatID)
	if err != nil {
		t.Fatalf("load messages: %v", err)
	}
	var assistant map[string]any
	for _, m := range msgs {
		if m["id"] == "assistant_error_1" {
			assistant = m
			break
		}
	}
	if assistant == nil {
		t.Fatalf("assistant message was not persisted: %+v", msgs)
	}
	parts, _ := assistant["parts"].([]any)
	var errPart map[string]any
	for _, raw := range parts {
		part, _ := raw.(map[string]any)
		if part != nil && part["type"] == "data-error" {
			errPart, _ = part["data"].(map[string]any)
			break
		}
	}
	if errPart == nil || errPart["code"] != "unavailable" {
		t.Fatalf("expected a persisted unavailable error part, got %+v", parts)
	}

	// The stream announces the server id (even with no provider chunks) and
	// ends with an error event carrying the same code.
	var startEvent, errorEvent *streamEvent
	for {
		select {
		case ev := <-events:
			switch ev.event {
			case "start":
				startEvent = &ev
			case "error":
				errorEvent = &ev
			}
		default:
			goto checked
		}
	}
checked:
	if startEvent == nil || startEvent.extra["assistantMessageId"] != "assistant_error_1" {
		t.Fatalf("missing start event with the persisted id: %+v", startEvent)
	}
	if errorEvent == nil || errorEvent.extra["code"] != "unavailable" {
		t.Fatalf("missing error event with the code: %+v", errorEvent)
	}
}

// TestFollowStreamDeliversTerminalError pins the race where done was closed
// before the error event was queued: a subscriber could see a clean finish
// and lose the failure entirely.
func TestFollowStreamDeliversTerminalError(t *testing.T) {
	r := newStreamRegistry()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	as := r.register("chat_terminal_error", "m1", cancel)
	events, _ := as.subscribe()

	as.broadcastFinish("error", map[string]string{
		"error": "The model is unavailable right now.",
		"code":  "unavailable",
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/stream", nil)
	followStream(rec, rec, req, as, events)

	body := rec.Body.String()
	if !strings.Contains(body, `"type":"error"`) {
		t.Fatalf("terminal error event was lost: %s", body)
	}
	if !strings.Contains(body, "unavailable") {
		t.Fatalf("error code was not forwarded: %s", body)
	}
}

func TestStreamErrorCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{errors.New("status code: 503, body: No instances available"), "unavailable"},
		{errors.New("status code: 429, rate limit"), "rate_limit"},
		{errors.New("status code: 500, internal server error"), "server"},
		{errors.New("context deadline exceeded"), "timeout"},
		{errors.New("some provider detail"), "provider"},
		{ai.ErrEmptyResponse, "empty_response"},
	}
	for _, tc := range cases {
		if got := streamErrorCode(tc.err); got != tc.want {
			t.Errorf("streamErrorCode(%q) = %q, want %q", tc.err, got, tc.want)
		}
	}
}
