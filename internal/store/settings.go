package store

import (
	"encoding/json"

	"keryx-server/internal/modelcatalog"
)

// Collection names
const (
	UsersCollection                 = "users"
	ChatsCollection                 = "chats"
	ModelsCollection                = "models"
	UserModelAccessCollection       = "user_model_access"
	InvitationsCollection           = "invitations"
	PasswordResetsCollection        = "password_resets"
	AttachmentsCollection           = "attachments"
	ProviderKeysCollection          = "provider_keys"
	TitleGenerationPolicyCollection = "title_generation_policy"
	ModelPresetsCollection          = "model_presets"
	WebSearchConfigCollection       = "web_search_config"
	PromptOverridesCollection       = "prompt_overrides"
	AgentsCollection                = "agents"
	ProjectsCollection              = "projects"
	ProjectFilesCollection          = "project_files"
	ChatMessagesCollection          = "chat_messages"
	ChatArtifactsCollection         = "chat_artifacts"
	SkillsCollection                = "skills"
	UserSkillPrefsCollection        = "user_skill_prefs"
	AutomationsCollection           = "automations"
	AutomationRunsCollection        = "automation_runs"
	UsageDailyCollection            = "usage_daily"
	MCPServersCollection            = "mcp_servers"
	SkillFilesCollection            = "skill_files"
	UserMemoriesCollection          = "user_memories"
	AgentTasksCollection            = "agent_tasks"
	DailyQuotaConfigCollection      = "daily_quota_config"
	ContextPolicyCollection         = "context_policy"
	MemoryProposalsCollection       = "memory_proposals"
	BotGroupsCollection             = "bot_groups"
	SpacesCollection                = "spaces"
	TelegramConfigCollection        = "telegram_config"
	NotificationsCollection         = "notifications"
	BoardItemsCollection            = "board_items"
	SkillProposalsCollection        = "skill_proposals"
	WaitsCollection                 = "waits"
	AgentLogsCollection             = "agent_logs"
	AgentDefaultsCollection         = "agent_defaults"
	SkillSpaceGrantsCollection      = "skill_space_grants"
	AgentSkillOptoutsCollection     = "agent_skill_optouts"
)

// Chat kinds: "" (plain quick chat), agent home thread, or a task thread.
const (
	ChatKindHome   = "agent_home"
	ChatKindTask   = "task"
	ChatKindThread = "thread"
	ChatKindGroup  = "group"
)

// User roles
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// Chat visibility
const (
	VisibilityPublic  = "public"
	VisibilityPrivate = "private"
)

// ---- Types ----

// User is an account record as exposed to the API layer.
type User struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Name      string `json:"name,omitempty"`
	Role      string `json:"role"`
	Avatar    string `json:"avatar,omitempty"`
	AvatarURL string `json:"avatarUrl,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// AuthResult is the outcome of a successful authentication (user + token).
type AuthResult struct {
	// Token travels only in the HttpOnly session cookie, never in JSON
	// bodies, so page scripts can't read it.
	Token string `json:"-"`
	User  User   `json:"user"`
}

// ChatRecord is a chat row with its assembled message history.
type ChatRecord struct {
	ID         string          `json:"id"`
	OwnerID    string          `json:"ownerId,omitempty"`
	Title      string          `json:"title"`
	Visibility string          `json:"visibility"`
	Messages   json.RawMessage `json:"messages"`
	Votes      json.RawMessage `json:"votes"`
	WebSearch  bool            `json:"webSearch"`
	AgentID    string          `json:"agentId,omitempty"`
	Preset     string          `json:"preset,omitempty"`
	ProjectID  string          `json:"projectId,omitempty"`
	// ApprovalMode is the chat's persisted per-chat permission choice
	// from the composer ("ask" | "full"; "" = unset, agent/default mode).
	ApprovalMode string `json:"approvalMode,omitempty"`
	// PinnedPlugins is the chat's persisted composer selection (MCP
	// server ids), so pinned plugins stay usable across messages of the
	// chat. Nil = unset (older chats); an explicit empty list means the
	// user cleared them. (Skills stay per-message: they are stamped on
	// each user message instead.)
	PinnedPlugins  []string        `json:"pinnedPlugins,omitempty"`
	Branches       json.RawMessage `json:"branches"`
	LastUsage      json.RawMessage `json:"lastUsage,omitempty"`
	Summary        string          `json:"summary,omitempty"`
	SummaryThrough string          `json:"summaryThrough,omitempty"`
	// Kind is "" for quick chats, ChatKindHome for an agent's main thread,
	// or ChatKindTask for a durable task's own conversation.
	Kind string `json:"kind,omitempty"`
	// Closed marks a thread finished by its agent (close_thread tool):
	// hidden from chat lists, history still readable by direct link.
	Closed    bool   `json:"closed,omitempty"`
	TaskID    string `json:"taskId,omitempty"`
	GroupID   string `json:"groupId,omitempty"`
	SpaceID   string `json:"spaceId,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// ChatIndexEntry is a lightweight chat row for list views.
type ChatIndexEntry struct {
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	Visibility string          `json:"visibility"`
	CreatedAt  string          `json:"createdAt"`
	LastUsage  json.RawMessage `json:"lastUsage,omitempty"`
	AgentID    string          `json:"agentId,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	TaskID     string          `json:"taskId,omitempty"`
	GroupID    string          `json:"groupId,omitempty"`
	SpaceID    string          `json:"spaceId,omitempty"`
}

// FavoriteMessageEntry is one upvoted message in the favorites list.
type FavoriteMessageEntry struct {
	ChatID           string `json:"chatId"`
	ChatTitle        string `json:"chatTitle"`
	ChatCreatedAt    string `json:"chatCreatedAt"`
	MessageID        string `json:"messageId"`
	MessagePreview   string `json:"messagePreview"`
	MessageCreatedAt string `json:"messageCreatedAt"`
}

// ModelRecord is a row of the model catalog.
type ModelRecord struct {
	ID             string `json:"id"`
	Provider       string `json:"provider"`
	DisplayName    string `json:"displayName"`
	SupportsImages bool   `json:"supportsImages"`
	SupportsSearch bool   `json:"supportsSearch"`
	Enabled        bool   `json:"enabled"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
}

// InvitationRecord is a pending user invitation.
type InvitationRecord struct {
	ID                 string   `json:"id"`
	Email              string   `json:"email"`
	TokenHash          string   `json:"tokenHash"`
	Role               string   `json:"role"`
	ExpiresAt          string   `json:"expiresAt"`
	UsedAt             *string  `json:"usedAt"`
	CreatedBy          string   `json:"createdBy"`
	CreatedAt          string   `json:"createdAt"`
	InitialModelAccess []string `json:"initialModelAccess"`
}

// PasswordResetRecord is an admin-issued, single-use password reset link.
// Only the SHA-256 hash of the token is stored; the plaintext travels once
// in the URL handed to the admin.
type PasswordResetRecord struct {
	ID        string  `json:"id"`
	UserID    string  `json:"userId"`
	Email     string  `json:"email,omitempty"`
	TokenHash string  `json:"tokenHash"`
	ExpiresAt string  `json:"expiresAt"`
	UsedAt    *string `json:"usedAt"`
	CreatedBy string  `json:"createdBy"`
	CreatedAt string  `json:"createdAt"`
}

// TitleGenerationMode defines how the chat title is generated.
type TitleGenerationMode string

const (
	TitleModeChatModel TitleGenerationMode = "chat_model"
	TitleModeCustom    TitleGenerationMode = "custom"
)

// TitleGenerationPolicy holds the admin-defined title generation policy.
type TitleGenerationPolicy struct {
	Mode    TitleGenerationMode `json:"mode"`
	ModelID string              `json:"modelId,omitempty"`
	// FallbackModelID is tried when the primary title model fails, before
	// falling back to the fast/reflect/extended_context preset models.
	// Empty means no configured fallback (preset models only).
	FallbackModelID string `json:"fallbackModelId,omitempty"`
}

// AllowedModel is a model a user may select, with its capabilities.
type AllowedModel struct {
	ID             string `json:"id"`
	Provider       string `json:"provider"`
	DisplayName    string `json:"displayName"`
	SupportsImages bool   `json:"supportsImages"`
	SupportsSearch bool   `json:"supportsSearch"`
}

// ModelPreset defines which model is used for a user-facing preset mode (fast, reflect, extended_context).
type ModelPreset struct {
	PresetID string `json:"presetId"`
	ModelID  string `json:"modelId"`
	Label    string `json:"label"`
}

// WebSearchConfig holds the Brave Search API key and enabled flag.
type WebSearchConfig struct {
	APIKey  string `json:"apiKey,omitempty"`
	Enabled bool   `json:"enabled"`
}

// Model catalog definitions
type ModelInfo struct {
	ID             string `json:"id"`
	Provider       string `json:"provider"`
	DisplayName    string `json:"displayName"`
	SupportsImages bool   `json:"supportsImages"`
	SupportsSearch bool   `json:"supportsSearch"`
	MaxContext     int    `json:"maxContextTokens"`
	MaxOutput      int    `json:"maxOutputTokens"`
}

// GetCatalogModels returns the model catalog, derived from the single source
// of truth in the modelcatalog package (same pattern as Yara's seedProviders).
func GetCatalogModels() []ModelInfo {
	catalog := modelcatalog.ModelCatalog()
	out := make([]ModelInfo, 0, len(catalog))
	for _, m := range catalog {
		out = append(out, ModelInfo{
			ID:             m.ID,
			Provider:       m.Provider,
			DisplayName:    m.DisplayName,
			SupportsImages: m.SupportsImages,
			SupportsSearch: m.SupportsSearch,
			MaxContext:     m.MaxContext,
			MaxOutput:      m.MaxOutput,
		})
	}
	return out
}
