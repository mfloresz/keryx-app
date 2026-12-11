package api

import (
	"strings"
	"testing"

	"keryx-server/internal/store"
)

func TestResolveTaskDelivery(t *testing.T) {
	// Explicit tokens win.
	d := resolveTaskDelivery(store.AgentTask{Kind: store.TaskKindCheckback, Delivery: "telegram,inbox"}, nil)
	if !d.telegram || !d.inbox || d.chat || !d.explicit {
		t.Fatalf("explicit telegram+inbox = %+v", d)
	}
	// Web-originated check-back defaults to chat + inbox.
	d = resolveTaskDelivery(store.AgentTask{Kind: store.TaskKindCheckback, OriginChannel: "web"}, nil)
	if !d.chat || !d.inbox || d.telegram {
		t.Fatalf("web checkback default = %+v", d)
	}
	// Telegram-originated check-back answers on Telegram.
	d = resolveTaskDelivery(store.AgentTask{Kind: store.TaskKindCheckback, OriginChannel: "telegram"}, nil)
	if !d.telegram || d.chat || d.inbox {
		t.Fatalf("telegram checkback default = %+v", d)
	}
	// Legacy manual web task: chat only, not explicit (NotifyTasks legacy notice path).
	d = resolveTaskDelivery(store.AgentTask{Kind: store.TaskKindManual, OriginChannel: "web"}, nil)
	if d.telegram || d.explicit || !d.chat {
		t.Fatalf("legacy manual web = %+v", d)
	}
	// Automation delivery tokens.
	auto := &store.Automation{Delivery: "telegram"}
	d = resolveTaskDelivery(store.AgentTask{Kind: store.TaskKindScheduled}, auto)
	if !d.telegram || !d.explicit {
		t.Fatalf("automation telegram delivery = %+v", d)
	}
}

func TestNormalizeDeliverTo(t *testing.T) {
	cases := map[string]string{
		"":               "",
		"chat":           "chat",
		"inbox":          "inbox",
		"telegram":       "telegram",
		"chat_inbox":     "chat,inbox",
		"telegram_inbox": "telegram,inbox",
		"everywhere":     "\x00invalid",
	}
	for in, want := range cases {
		got, ok := normalizeDeliverTo(in)
		if in == "everywhere" {
			if ok {
				t.Fatalf("normalizeDeliverTo(%q) unexpectedly ok", in)
			}
			continue
		}
		if !ok || got != want {
			t.Fatalf("normalizeDeliverTo(%q) = %q,%v want %q", in, got, ok, want)
		}
	}
}

// Eligibility (OpenMausBot): delegated/scheduled work cannot set a
// check-back; handed work may hold only one wait and cannot cancel it.
func TestWaitEligibility(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "elig-owner@example.com")
	mate := createTestAgent(t, env, owner.User.ID, "EligMate")
	chat, err := env.store.SaveChat(&store.ChatRecord{Title: "main", AgentID: mate, Kind: store.ChatKindThread}, owner.User.ID)
	if err != nil {
		t.Fatalf("save chat: %v", err)
	}

	delegated := &chatRunParams{chatID: chat.ID, userID: owner.User.ID, agentID: mate, turnKind: "work", runKind: store.TaskKindDelegated, delegateDepth: 1}
	out, _ := env.server.execCheckBackTool(delegated, []byte(`{"delay_minutes":60,"note":"later"}`))
	if !strings.Contains(out, "delegated work cannot set check-backs") {
		t.Fatalf("delegated check_back = %q", out)
	}

	scheduled := &chatRunParams{chatID: chat.ID, userID: owner.User.ID, agentID: mate, turnKind: "work", runKind: store.TaskKindScheduled}
	out, _ = env.server.execWaitUntilTool(scheduled, []byte(`{"kind":"timer","after_minutes":5}`))
	if !strings.Contains(out, "scheduled runs cannot set waits") {
		t.Fatalf("scheduled wait_until = %q", out)
	}

	// Handed work: first wait accepted, second refused.
	out, _ = env.server.execWaitUntilTool(delegated, []byte(`{"kind":"timer","after_minutes":5,"note":"one"}`))
	if !strings.Contains(out, "Waiting (timer") {
		t.Fatalf("first delegated wait = %q", out)
	}
	out, _ = env.server.execWaitUntilTool(delegated, []byte(`{"kind":"timer","after_minutes":5,"note":"two"}`))
	if !strings.Contains(out, "only one wait") {
		t.Fatalf("second delegated wait = %q", out)
	}
}
