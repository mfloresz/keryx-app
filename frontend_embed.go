// Package keryxserver embeds the built frontend assets served by
// the API package.
package keryxserver

import "embed"

// FrontendFS embeds the compiled frontend served by the Go binary.
//
//go:embed all:frontend/dist
var FrontendFS embed.FS
