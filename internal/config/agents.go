package config

// AvailablePromptTags lists the placeholders resolved by the backend via
// applyUserContext (see internal/api/router_chats.go). {date} is day
// granularity (cache-stable); {datetime} is kept for prompts that need
// the time and for backward compatibility with existing overrides.
//
// Note: there is intentionally NO built-in agent catalog and NO "general"
// agent. Every user gets one system-seeded principal agent (see
// store.EnsurePrincipalAgent); chats without an agent use the base prompt.
var AvailablePromptTags = []string{"{username}", "{date}", "{datetime}", "{language}"}
