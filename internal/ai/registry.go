package ai

import (
	"fmt"
	"strings"

	"keryx-server/internal/modelcatalog"
)

// ProviderInfo describes a known AI provider and its model catalog.
// The catalog data lives in internal/modelcatalog (a leaf package with no
// provider-engine dependencies) so persistence code can seed from it without
// pulling in the AI stack; these aliases keep the ai API unchanged.
type ProviderInfo = modelcatalog.ProviderInfo

// ModelInfo describes a single model exposed by a provider.
type ModelInfo = modelcatalog.ModelInfo

// Providers returns a copy of the static provider catalog.
func Providers() []ProviderInfo {
	return modelcatalog.Providers()
}

// ProviderByID looks up a provider by its ID.
func ProviderByID(id string) (ProviderInfo, bool) {
	return modelcatalog.ProviderByID(id)
}

// ModelCatalog returns the flattened catalog of all provider models.
func ModelCatalog() []ModelInfo {
	return modelcatalog.ModelCatalog()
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
