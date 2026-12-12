package store

import (
	"encoding/json"
	"fmt"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Telegram config (one per Keryx user — the Telegram plugin): the bot token
// is encrypted like provider keys. OwnerUserID is the Keryx user whose
// agents/memory/quota the bot acts with; AllowedIDs are Telegram numeric
// user ids permitted to talk to it (empty = nobody, except /id replies for
// bootstrapping).

// TelegramConfig is a user's Telegram bot configuration (the bot token is stored encrypted).
type TelegramConfig struct {
	Enabled      bool
	BotToken     string // decrypted, internal use only
	MainAgentID  string
	OwnerUserID  string
	AllowedIDs   []int64
	NotifyChatID int64
	NotifyTasks  bool
	// UseMarkdownV2 selects Telegram MarkdownV2 formatting for agent
	// replies (picoclaw-style); false = HTML formatting (the default).
	UseMarkdownV2 bool
}

const telegramOwnerRule = "@request.auth.id != '' && owner_user_id = @request.auth.id"

func (s *Store) ensureTelegramConfigCollection() error {
	if existing, err := s.App.FindCollectionByNameOrId(TelegramConfigCollection); err == nil {
		// Migrate the historical singleton to per-owner rows: one config per
		// owner_user_id (the legacy row already carries its owner's ID).
		ownerRuleStr := telegramOwnerRule
		rulesChanged := existing.ListRule == nil || *existing.ListRule != ownerRuleStr ||
			existing.ViewRule == nil || *existing.ViewRule != ownerRuleStr ||
			existing.CreateRule == nil || *existing.CreateRule != ownerRuleStr ||
			existing.UpdateRule == nil || *existing.UpdateRule != ownerRuleStr ||
			existing.DeleteRule == nil || *existing.DeleteRule != ownerRuleStr
		if err := s.ensureField(existing, &core.BoolField{Name: "use_markdown_v2"}); err != nil {
			return err
		}
		if rulesChanged {
			existing.ListRule = new(ownerRuleStr)
			existing.ViewRule = new(ownerRuleStr)
			existing.CreateRule = new(ownerRuleStr)
			existing.UpdateRule = new(ownerRuleStr)
			existing.DeleteRule = new(ownerRuleStr)
			if err := s.App.Save(existing); err != nil {
				return err
			}
		}
		return s.ensureIndex(existing, "idx_telegram_config_owner_unique", true, "owner_user_id", "")
	}
	c := core.NewBaseCollection(TelegramConfigCollection)
	ownerRuleStr := telegramOwnerRule
	c.ListRule = new(ownerRuleStr)
	c.ViewRule = new(ownerRuleStr)
	c.CreateRule = new(ownerRuleStr)
	c.UpdateRule = new(ownerRuleStr)
	c.DeleteRule = new(ownerRuleStr)
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	c.Fields.Add(&core.TextField{Name: "bot_token_encrypted", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "main_agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "owner_user_id", Max: 30})
	c.Fields.Add(&core.JSONField{Name: "allowed_ids"})
	c.Fields.Add(&core.NumberField{Name: "notify_chat_id", OnlyInt: true})
	c.Fields.Add(&core.BoolField{Name: "notify_tasks"})
	c.Fields.Add(&core.BoolField{Name: "use_markdown_v2"})
	addSystemDateFields(c)
	c.AddIndex("idx_telegram_config_owner_unique", true, "owner_user_id", "")
	return s.App.Save(c)
}

func telegramConfigFromRecord(s *Store, r *core.Record) *TelegramConfig {
	cfg := &TelegramConfig{
		Enabled:       r.GetBool("enabled"),
		MainAgentID:   r.GetString("main_agent_id"),
		OwnerUserID:   r.GetString("owner_user_id"),
		NotifyChatID:  int64(r.GetFloat("notify_chat_id")),
		NotifyTasks:   r.GetBool("notify_tasks"),
		UseMarkdownV2: r.GetBool("use_markdown_v2"),
	}
	if raw := r.GetString("allowed_ids"); raw != "" {
		var ids []int64
		if err := json.Unmarshal([]byte(raw), &ids); err == nil {
			cfg.AllowedIDs = ids
		}
	}
	if enc := r.GetString("bot_token_encrypted"); enc != "" && s.Encryptor != nil {
		if plain, derr := s.Encryptor.Decrypt(enc); derr == nil {
			cfg.BotToken = plain
		}
	}
	return cfg
}

// GetTelegramConfigForUser returns the user's Telegram plugin config (zero
// config when they never configured it).
func (s *Store) GetTelegramConfigForUser(ownerID string) (*TelegramConfig, error) {
	r, err := s.App.FindFirstRecordByFilter(TelegramConfigCollection, "owner_user_id = {:o}", dbx.Params{"o": ownerID})
	if err != nil || r == nil {
		return &TelegramConfig{OwnerUserID: ownerID}, nil
	}
	return telegramConfigFromRecord(s, r), nil
}

// ListEnabledTelegramConfigs returns every enabled config (poller startup).
func (s *Store) ListEnabledTelegramConfigs() ([]TelegramConfig, error) {
	records, err := s.App.FindRecordsByFilter(TelegramConfigCollection, "enabled = true", "", 0, 0)
	if err != nil {
		return nil, err
	}
	out := make([]TelegramConfig, 0, len(records))
	for _, r := range records {
		out = append(out, *telegramConfigFromRecord(s, r))
	}
	return out, nil
}

// UpsertTelegramConfig saves one user's config. An empty BotToken keeps the
// stored one (like provider keys / web search config).
func (s *Store) UpsertTelegramConfig(cfg *TelegramConfig) error {
	if cfg.OwnerUserID == "" {
		return ErrInvalid
	}
	record, err := s.App.FindFirstRecordByFilter(TelegramConfigCollection, "owner_user_id = {:o}", dbx.Params{"o": cfg.OwnerUserID})
	if err != nil || record == nil {
		collection, cerr := s.App.FindCollectionByNameOrId(TelegramConfigCollection)
		if cerr != nil {
			return cerr
		}
		record = core.NewRecord(collection)
	}
	if cfg.BotToken != "" {
		if s.Encryptor == nil {
			return fmt.Errorf("encryptor unavailable")
		}
		enc, err := s.Encryptor.Encrypt(cfg.BotToken)
		if err != nil {
			return fmt.Errorf("encrypt telegram token: %w", err)
		}
		record.Set("bot_token_encrypted", enc)
	}
	idsRaw, _ := json.Marshal(cfg.AllowedIDs)
	record.Set("enabled", cfg.Enabled)
	record.Set("main_agent_id", cfg.MainAgentID)
	record.Set("owner_user_id", cfg.OwnerUserID)
	record.Set("allowed_ids", string(idsRaw))
	record.Set("notify_chat_id", cfg.NotifyChatID)
	record.Set("notify_tasks", cfg.NotifyTasks)
	record.Set("use_markdown_v2", cfg.UseMarkdownV2)
	return s.App.Save(record)
}
