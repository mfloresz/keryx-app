package api

import (
	"strings"
	"testing"
)

// The MCP prompt section must instruct models to wait for asynchronous
// generation jobs (scheduled/queued/running) instead of ending the turn
// announcing the job started — the failure mode seen with image generation
// services, where the user had to prod again to see the finished image.
func TestBuildMcpSystemPromptAsyncJobs(t *testing.T) {
	prompt := buildMcpSystemPrompt()
	for _, want := range []string{
		"scheduled",
		"same turn",
		"terminal state",
		"never a final answer",
		"Markdown image",
		"/api/attachments/{id}",
		"embed them exactly as returned",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
}
