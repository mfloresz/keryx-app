package store

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"keryx-server/internal/secure"
)

// newSingletonTestStore returns a test store with a real encryptor so the
// secret round-trip (telegram token / web-search key) is exercised.
func newSingletonTestStore(t *testing.T) *Store {
	t.Helper()
	s := newProjectsTestStore(t)
	encryptor, err := secure.NewEncryptorFromConfig("", filepath.Join(t.TempDir(), "app.key"))
	if err != nil {
		t.Fatalf("encryptor: %v", err)
	}
	s.Encryptor = encryptor
	return s
}

func TestDailyQuotaSingleton(t *testing.T) {
	s := newSingletonTestStore(t)

	if got, ok, err := s.GetDailyQuota(); err != nil || ok || got != 0 {
		t.Fatalf("GetDailyQuota empty = %d,%v,%v; want 0,false,nil", got, ok, err)
	}
	if err := s.UpsertDailyQuota(12345); err != nil {
		t.Fatalf("UpsertDailyQuota: %v", err)
	}
	if got, ok, err := s.GetDailyQuota(); err != nil || !ok || got != 12345 {
		t.Fatalf("GetDailyQuota = %d,%v,%v; want 12345,true,nil", got, ok, err)
	}
	// 0 = unlimited, but still "configured".
	if err := s.UpsertDailyQuota(0); err != nil {
		t.Fatalf("UpsertDailyQuota(0): %v", err)
	}
	if got, ok, err := s.GetDailyQuota(); err != nil || !ok || got != 0 {
		t.Fatalf("GetDailyQuota after 0 = %d,%v,%v; want 0,true,nil", got, ok, err)
	}
	if err := s.UpsertDailyQuota(-1); !errors.Is(err, ErrInvalid) {
		t.Errorf("UpsertDailyQuota(-1) = %v; want ErrInvalid", err)
	}
}

func TestWebSearchConfigSingletonKeepsSecret(t *testing.T) {
	s := newSingletonTestStore(t)

	cfg, err := s.GetWebSearchConfig()
	if err != nil || cfg != nil {
		t.Fatalf("GetWebSearchConfig empty = %+v,%v; want nil,nil", cfg, err)
	}
	if err := s.UpsertWebSearchConfig(&WebSearchConfig{APIKey: "brave-key", Enabled: true}); err != nil {
		t.Fatalf("UpsertWebSearchConfig: %v", err)
	}
	cfg, err = s.GetWebSearchConfig()
	if err != nil || cfg.APIKey != "brave-key" || !cfg.Enabled {
		t.Fatalf("GetWebSearchConfig = %+v,%v; want brave-key,true", cfg, err)
	}
	// Empty APIKey keeps the stored secret; other fields still update.
	if err := s.UpsertWebSearchConfig(&WebSearchConfig{APIKey: "", Enabled: false}); err != nil {
		t.Fatalf("UpsertWebSearchConfig empty key: %v", err)
	}
	cfg, err = s.GetWebSearchConfig()
	if err != nil || cfg.APIKey != "brave-key" || cfg.Enabled {
		t.Fatalf("GetWebSearchConfig after empty key = %+v,%v; want brave-key,false", cfg, err)
	}
}

func TestTelegramConfigPerUserKeepsSecret(t *testing.T) {
	s := newSingletonTestStore(t)

	cfg, err := s.GetTelegramConfigForUser("owner1")
	if err != nil || cfg == nil || !reflect.DeepEqual(cfg, &TelegramConfig{OwnerUserID: "owner1"}) {
		t.Fatalf("GetTelegramConfigForUser empty = %+v,%v; want zero config for owner", cfg, err)
	}
	want := &TelegramConfig{
		Enabled:      true,
		BotToken:     "tok123",
		MainAgentID:  "agent1",
		OwnerUserID:  "owner1",
		AllowedIDs:   []int64{1, 2},
		NotifyChatID: 99,
		NotifyTasks:  true,
	}
	if err := s.UpsertTelegramConfig(want); err != nil {
		t.Fatalf("UpsertTelegramConfig: %v", err)
	}
	cfg, err = s.GetTelegramConfigForUser("owner1")
	if err != nil || !reflect.DeepEqual(cfg, want) {
		t.Fatalf("GetTelegramConfigForUser = %+v,%v; want %+v", cfg, err, want)
	}
	// A second user's config is independent.
	other := &TelegramConfig{Enabled: true, BotToken: "tok999", MainAgentID: "agent9", OwnerUserID: "owner2"}
	if err := s.UpsertTelegramConfig(other); err != nil {
		t.Fatalf("UpsertTelegramConfig other: %v", err)
	}
	enabled, err := s.ListEnabledTelegramConfigs()
	if err != nil || len(enabled) != 2 {
		t.Fatalf("ListEnabledTelegramConfigs = %+v,%v; want 2", enabled, err)
	}
	// Empty BotToken keeps the stored token; other fields still update.
	if err := s.UpsertTelegramConfig(&TelegramConfig{Enabled: false, MainAgentID: "agent2", OwnerUserID: "owner1"}); err != nil {
		t.Fatalf("UpsertTelegramConfig empty token: %v", err)
	}
	cfg, err = s.GetTelegramConfigForUser("owner1")
	if err != nil || cfg.BotToken != "tok123" || cfg.Enabled || cfg.MainAgentID != "agent2" {
		t.Fatalf("GetTelegramConfigForUser after empty token = %+v,%v; want tok123 kept, disabled, agent2", cfg, err)
	}
	cfg2, _ := s.GetTelegramConfigForUser("owner2")
	if cfg2.BotToken != "tok999" || !cfg2.Enabled {
		t.Fatalf("other owner config disturbed: %+v", cfg2)
	}
	// Owner is required.
	if err := s.UpsertTelegramConfig(&TelegramConfig{Enabled: true}); !errors.Is(err, ErrInvalid) {
		t.Errorf("ownerless upsert: got %v, want ErrInvalid", err)
	}
}

func TestUpdateAgentRejectsOversizeDescriptionAndIcon(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	ag, err := s.CreateAgent(&Agent{Name: "V", SystemPrompt: "sys"}, alice, "")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if _, err := s.UpdateAgent(ag.ID, func(a *Agent) (*Agent, error) {
		a.Description = strings.Repeat("d", 301)
		return a, nil
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("update oversize description: got %v, want ErrInvalid", err)
	}
	if _, err := s.UpdateAgent(ag.ID, func(a *Agent) (*Agent, error) {
		a.Icon = strings.Repeat("i", 41)
		return a, nil
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("update oversize icon: got %v, want ErrInvalid", err)
	}
	// A valid update still persists.
	if _, err := s.UpdateAgent(ag.ID, func(a *Agent) (*Agent, error) {
		a.Description = strings.Repeat("d", 300)
		a.Icon = strings.Repeat("i", 40)
		return a, nil
	}); err != nil {
		t.Errorf("update at limits: %v", err)
	}
}
