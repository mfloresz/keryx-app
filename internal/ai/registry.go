package ai

import (
	"fmt"
	"strings"
)

// ProviderInfo describes a known AI provider and its model catalog.
// This is the single source of truth for provider and model metadata;
// the database model catalog is seeded from this list.
type ProviderInfo struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	BaseURL      string      `json:"baseUrl"`
	Models       []ModelInfo `json:"models"`
	DefaultModel string      `json:"defaultModel"`
	OpenAICompat bool        `json:"openaiCompat"`
	// Options are static wire extras forwarded with every request to this
	// provider. Behavior toggles from the previous
	// engine (useResponsesAPI, strictJsonSchema) no longer apply.
	Options map[string]any `json:"options,omitempty"`
}

// ModelInfo describes a single model exposed by a provider.
// ID is the public model ID used by clients (e.g. "chutes/gemma-4-31B-turbo-TEE");
// UpstreamID is the identifier sent to the provider's API.
type ModelInfo struct {
	ID             string `json:"id"`
	UpstreamID     string `json:"upstreamId"`
	Provider       string `json:"provider"`
	DisplayName    string `json:"displayName"`
	SupportsImages bool   `json:"supportsImages"`
	SupportsSearch bool   `json:"supportsSearch"`
	MaxContext     int    `json:"maxContextTokens"`
	MaxOutput      int    `json:"maxOutputTokens"`
}

// knownProviders is the static provider catalog, mirroring Yara's registry.
var knownProviders = []ProviderInfo{
	{
		ID:           "opencode-go",
		Name:         "OpenCode Go",
		BaseURL:      "https://opencode.ai/zen/go/v1",
		OpenAICompat: true,
		DefaultModel: "mimo-v2.5",
		Models: []ModelInfo{
			{ID: "opencode-go/mimo-v2.5", UpstreamID: "mimo-v2.5", Provider: "opencode-go", DisplayName: "Mimo V2.5", SupportsImages: false, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "opencode-go/deepseek-v4-flash", UpstreamID: "deepseek-v4-flash", Provider: "opencode-go", DisplayName: "DeepSeek V4 Flash", SupportsImages: false, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "opencode-go/minimax-m3", UpstreamID: "minimax-m3", Provider: "opencode-go", DisplayName: "MiniMax M3", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "opencode-go/glm-5.2", UpstreamID: "glm-5.2", Provider: "opencode-go", DisplayName: "GLM 5.2", SupportsImages: false, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "opencode-go/gpt-5.6-luna (reasoning: none)", UpstreamID: "gpt-5.6-luna (reasoning: none)", Provider: "opencode-go", DisplayName: "GPT-5.6 Luna (reasoning: none)", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "opencode-go/gpt-5.6-luna (reasoning: low)", UpstreamID: "gpt-5.6-luna (reasoning: low)", Provider: "opencode-go", DisplayName: "GPT-5.6 Luna (reasoning: low)", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "opencode-go/gpt-5.6-luna (reasoning: medium)", UpstreamID: "gpt-5.6-luna (reasoning: medium)", Provider: "opencode-go", DisplayName: "GPT-5.6 Luna (reasoning: medium)", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
		},
	},
	{
		ID:           "lmstudio",
		Name:         "LM Studio",
		BaseURL:      "http://localhost:1234/v1",
		OpenAICompat: true,
		DefaultModel: "local-model",
		Models: []ModelInfo{
			{ID: "lmstudio/local-model", UpstreamID: "local-model", Provider: "lmstudio", DisplayName: "Local Model", SupportsImages: false, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
		},
	},
	{
		ID:           "chutes",
		Name:         "Chutes",
		BaseURL:      "https://llm.chutes.ai/v1",
		OpenAICompat: true,
		DefaultModel: "google/gemma-4-31B-turbo-TEE",
		Models: []ModelInfo{
			{ID: "chutes/gemma-4-31B-turbo-TEE", UpstreamID: "google/gemma-4-31B-turbo-TEE", Provider: "chutes", DisplayName: "Google Gemma 4 31B Turbo", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "chutes/nemotron-3-nano-omni-30B-TEE", UpstreamID: "Nemotron-3-Nano-Omni-30B-TEE", Provider: "chutes", DisplayName: "Nemotron 3 Nano Omni 30B", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "chutes/mistral-nemo-instruct-2407-TEE", UpstreamID: "unsloth/Mistral-Nemo-Instruct-2407-TEE", Provider: "chutes", DisplayName: "Mistral Nemo", SupportsImages: false, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "chutes/Qwen/Qwen3.6-27B-TEE", UpstreamID: "Qwen/Qwen3.6-27B-TEE", Provider: "chutes", DisplayName: "Qwen 3.6 27B TEE", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "chutes/OpenUncensored/Inkling-2-Mini-Uncensored-TEE", UpstreamID: "OpenUncensored/Inkling-2-Mini-Uncensored-TEE", Provider: "chutes", DisplayName: "Inkling 2 Mini Uncensored TEE", SupportsImages: true, SupportsSearch: true, MaxContext: 256000, MaxOutput: 0},
			{ID: "chutes/thinkingmachines/Inkling-2-Mini-TEE", UpstreamID: "thinkingmachines/Inkling-2-Mini-TEE", Provider: "chutes", DisplayName: "Inkling 2 Mini TEE", SupportsImages: true, SupportsSearch: true, MaxContext: 256000, MaxOutput: 0},
			{ID: "chutes/Qwen/Qwen4-35B-A3B-TEE", UpstreamID: "Qwen/Qwen4-35B-A3B-TEE", Provider: "chutes", DisplayName: "Qwen 4 35B A3B TEE", SupportsImages: true, SupportsSearch: true, MaxContext: 512000, MaxOutput: 0},
			{ID: "chutes/google/gemma-4-26B-A4B-it-TEE", UpstreamID: "google/gemma-4-26B-A4B-it-TEE", Provider: "chutes", DisplayName: "Google Gemma 4 26B A4B IT TEE", SupportsImages: true, SupportsSearch: true, MaxContext: 256000, MaxOutput: 0},
		},
	},
	{
		ID:           "openrouter",
		Name:         "OpenRouter",
		BaseURL:      "https://openrouter.ai/api/v1",
		OpenAICompat: true,
		DefaultModel: "openrouter/openai/gpt-6-luna (reasoning: medium)",
		Models: []ModelInfo{
			// The reasoning effort is exposed as a distinct model per level
			// (mirroring Yara), so the level is fixed per catalog entry and can
			// only be granted by an admin — never selected from the prompt input.
			{ID: "openrouter/openai/gpt-6-luna (reasoning: none)", UpstreamID: "openai/gpt-6-luna (reasoning: none)", Provider: "openrouter", DisplayName: "GPT-6 Luna (reasoning: none)", SupportsImages: true, SupportsSearch: true, MaxContext: 262000, MaxOutput: 0},
			{ID: "openrouter/openai/gpt-6-luna (reasoning: low)", UpstreamID: "openai/gpt-6-luna (reasoning: low)", Provider: "openrouter", DisplayName: "GPT-6 Luna (reasoning: low)", SupportsImages: true, SupportsSearch: true, MaxContext: 262000, MaxOutput: 0},
			{ID: "openrouter/openai/gpt-6-luna (reasoning: medium)", UpstreamID: "openai/gpt-6-luna (reasoning: medium)", Provider: "openrouter", DisplayName: "GPT-6 Luna (reasoning: medium)", SupportsImages: true, SupportsSearch: true, MaxContext: 262000, MaxOutput: 0},
			{ID: "openrouter/tencent/hy4-flash", UpstreamID: "tencent/hy4-flash", Provider: "openrouter", DisplayName: "HY4 Flash", SupportsImages: true, SupportsSearch: true, MaxContext: 512000, MaxOutput: 0},
			{ID: "openrouter/meta/muse-spark-1.3-contributor", UpstreamID: "meta/muse-spark-1.3-contributor", Provider: "openrouter", DisplayName: "Meta Muse Spark 1.3 Contributor", SupportsImages: true, SupportsSearch: true, MaxContext: 750000, MaxOutput: 0},
			{ID: "openrouter/anthropic/claude-haiku-5.5", UpstreamID: "anthropic/claude-haiku-5.5", Provider: "openrouter", DisplayName: "Anthropic Claude Haiku 5.5", SupportsImages: true, SupportsSearch: true, MaxContext: 100000, MaxOutput: 0},
			{ID: "openrouter/meta/muse-ember", UpstreamID: "meta/muse-ember", Provider: "openrouter", DisplayName: "Meta Muse Ember", SupportsImages: true, SupportsSearch: true, MaxContext: 524288, MaxOutput: 0},
			{ID: "openrouter/thinkingmachines/inkling-2-mini", UpstreamID: "thinkingmachines/inkling-2-mini", Provider: "openrouter", DisplayName: "Inkling 2 Mini", SupportsImages: true, SupportsSearch: true, MaxContext: 524288, MaxOutput: 0},
			{ID: "openrouter/inclusionai/ling-3.2-air", UpstreamID: "inclusionai/ling-3.2-air", Provider: "openrouter", DisplayName: "Ling 3.2 Air", SupportsImages: true, SupportsSearch: true, MaxContext: 262144, MaxOutput: 0},
			{ID: "openrouter/nvidia/nemotron-3.5-super-vl:free", UpstreamID: "nvidia/nemotron-3.5-super-vl:free", Provider: "openrouter", DisplayName: "NVIDIA Nemotron 3.5 Super VL", SupportsImages: true, SupportsSearch: true, MaxContext: 512000, MaxOutput: 0},
			{ID: "openrouter/recursive/flint-v1.1:free", UpstreamID: "recursive/flint-v1.1:free", Provider: "openrouter", DisplayName: "Recursive Flint v1.1", SupportsImages: false, SupportsSearch: true, MaxContext: 262000, MaxOutput: 0},
			{ID: "openrouter/baidu/ernie-5.5-flash-preview:free", UpstreamID: "baidu/ernie-5.5-flash-preview:free", Provider: "openrouter", DisplayName: "Baidu ERNIE 5.5 Flash Preview", SupportsImages: false, SupportsSearch: true, MaxContext: 512000, MaxOutput: 0},
		},
	},
	{
		ID:           "inferx",
		Name:         "InferX",
		BaseURL:      "https://model.inferx.net/endpoints/v1",
		OpenAICompat: true,
		DefaultModel: "deepseek-v4-flash-0731",
		Models: []ModelInfo{
			{ID: "inferx/deepseek-v4-flash-0731", UpstreamID: "deepseek-v4-flash-0731", Provider: "inferx", DisplayName: "DeepSeek V4 Flash 0731", SupportsImages: false, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "inferx/gemma-4-31B-it-fp8", UpstreamID: "gemma-4-31B-it-fp8", Provider: "inferx", DisplayName: "Gemma 4 31B IT FP8", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "inferx/Qwen3.6-35B-A3B-FP8", UpstreamID: "Qwen3.6-35B-A3B-FP8", Provider: "inferx", DisplayName: "Qwen 3.6 35B A3B FP8", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "inferx/Qwen3.8-27B-FP8", UpstreamID: "Qwen3.8-27B-FP8", Provider: "inferx", DisplayName: "Qwen3.8-27B", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
			{ID: "inferx/glm-5.3-flash", UpstreamID: "glm-5.3-flash", Provider: "inferx", DisplayName: "GLM 5.3 Flash", SupportsImages: true, SupportsSearch: true, MaxContext: 0, MaxOutput: 0},
		},
	},
	{
		ID:           "liquid",
		Name:         "Liquid AI",
		BaseURL:      "https://api.liquid.ai/openai/v1",
		OpenAICompat: true,
		DefaultModel: "lfm3-1.7b",
		Models: []ModelInfo{
			{ID: "liquid/lfm3-1.7b", UpstreamID: "lfm3-1.7b", Provider: "liquid", DisplayName: "LFM3 1.7B", SupportsImages: false, SupportsSearch: true, MaxContext: 256000, MaxOutput: 0},
		},
	},
}

// Providers returns a copy of the static provider catalog.
func Providers() []ProviderInfo {
	out := make([]ProviderInfo, len(knownProviders))
	copy(out, knownProviders)
	return out
}

// ProviderByID looks up a provider by its ID.
func ProviderByID(id string) (ProviderInfo, bool) {
	for _, info := range knownProviders {
		if info.ID == id {
			return info, true
		}
	}
	return ProviderInfo{}, false
}

// ModelCatalog returns the flattened catalog of all provider models.
func ModelCatalog() []ModelInfo {
	var out []ModelInfo
	for _, info := range knownProviders {
		out = append(out, info.Models...)
	}
	return out
}

// ResolveModel maps a public model ID to its provider and upstream model ID.
//
// IDs with a known provider prefix (e.g. "chutes/gemma-4-31B-turbo-TEE")
// resolve to that provider with the remainder as the upstream model ID.
// Unknown prefixes or unprefixed IDs return an error (no gateway fallback).
func ResolveModel(modelID string) (ProviderInfo, string, error) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return ProviderInfo{}, "", fmt.Errorf("empty model ID")
	}

	if i := strings.IndexByte(modelID, '/'); i > 0 {
		if info, ok := ProviderByID(modelID[:i]); ok {
			// Known provider prefix: strip it and use the remainder upstream,
			// consulting the catalog for an explicit upstream ID if present.
			for _, m := range info.Models {
				if m.ID == modelID && m.UpstreamID != "" {
					return info, m.UpstreamID, nil
				}
			}
			return info, modelID[i+1:], nil
		}
		return ProviderInfo{}, "", fmt.Errorf("unknown provider prefix: %s", modelID[:i])
	}

	return ProviderInfo{}, "", fmt.Errorf("model ID must include provider prefix (e.g. chutes/model-name): %s", modelID)
}
