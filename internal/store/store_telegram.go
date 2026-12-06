package store

import (
	"encoding/json"
	"fmt"

	"github.com/pocketbase/pocketbase/core"
)

// Telegram config (singleton): the bot token is encrypted like provider
// keys. OwnerUserID is the Keryx user whose agents/memory/quota the bot
// acts with; AllowedIDs are Telegram numeric user ids permitted to talk
// to it (empty = nobody, except /id replies for bootstrapping).

type TelegramConfig struct {
	Enabled      bool
	BotToken     string // decrypted, internal use only
	MainAgentID  string
	OwnerUserID  string
	AllowedIDs   []int64
	NotifyChatID int64
	NotifyTasks  bool
}

func (s *Store) ensureTelegramConfigCollection() error {
	if _, err := s.App.FindCollectionByNameOrId(TelegramConfigCollection); err == nil {
		return nil
	}
	c := core.NewBaseCollection(TelegramConfigCollection)
	adminOnly := "@request.auth.id != '' && @collection.users.id = @request.auth.id && @collection.users.role = 'admin'"
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	c.Fields.Add(&core.TextField{Name: "bot_token_encrypted", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "main_agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "owner_user_id", Max: 30})
	c.Fields.Add(&core.JSONField{Name: "allowed_ids"})
	c.Fields.Add(&core.NumberField{Name: "notify_chat_id", OnlyInt: true})
	c.Fields.Add(&core.BoolField{Name: "notify_tasks"})
	addSystemDateFields(c)
	return s.App.Save(c)
}

func (s *Store) GetTelegramConfig() (*TelegramConfig, error) {
	records, err := s.App.FindRecordsByFilter(TelegramConfigCollection, "", "-created", 1, 0)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return &TelegramConfig{}, nil
	}
	r := records[0]
	cfg := &TelegramConfig{
		Enabled:      r.GetBool("enabled"),
		MainAgentID:  r.GetString("main_agent_id"),
		OwnerUserID:  r.GetString("owner_user_id"),
		NotifyChatID: int64(r.GetFloat("notify_chat_id")),
		NotifyTasks:  r.GetBool("notify_tasks"),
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
	return cfg, nil
}

// UpsertTelegramConfig saves the config. An empty BotToken keeps the
// stored one (like provider keys / web search config).
func (s *Store) UpsertTelegramConfig(cfg *TelegramConfig) error {
	records, err := s.App.FindRecordsByFilter(TelegramConfigCollection, "", "-created", 1, 0)
	if err != nil {
		return err
	}
	var record *core.Record
	if len(records) > 0 {
		record = records[0]
	} else {
		collection, err := s.App.FindCollectionByNameOrId(TelegramConfigCollection)
		if err != nil {
			return err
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
	return s.App.Save(record)
}
