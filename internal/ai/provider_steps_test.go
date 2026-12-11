package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func TestStepsForDefaultsAndCeiling(t *testing.T) {
	if got := stepsFor(ChatRequest{}); got != maxToolSteps {
		t.Errorf("default = %d, want %d", got, maxToolSteps)
	}
	if maxToolSteps != 16 {
		t.Errorf("quick-chat default = %d, want 16", maxToolSteps)
	}
	if got := stepsFor(ChatRequest{MaxToolSteps: -1}); got != maxToolStepsUnlimited {
		t.Errorf("unlimited = %d, want %d", got, maxToolStepsUnlimited)
	}
	if got := stepsFor(ChatRequest{MaxToolSteps: 5}); got != 5 {
		t.Errorf("explicit = %d, want 5", got)
	}
	if got := stepsFor(ChatRequest{MaxToolSteps: 1000}); got != maxToolStepsCeiling {
		t.Errorf("ceiling = %d, want %d", got, maxToolStepsCeiling)
	}
}

type compactionFakeModel struct {
	nonSummaryCalls int
	summaryCalls    int
	inputs          [][]*schema.Message
	// firstPromptTokens overrides the first step's reported prompt
	// tokens (default 8000).
	firstPromptTokens int
}

func (m *compactionFakeModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	for _, msg := range in {
		if msg.Role == schema.System && strings.Contains(msg.Content, "rolling summary") {
			m.summaryCalls++
			return &schema.Message{
				Role:    schema.Assistant,
				Content: "SUMMARY-X facts",
				ResponseMeta: &schema.ResponseMeta{
					Usage: &schema.TokenUsage{PromptTokens: 3, CompletionTokens: 2},
				},
			}, nil
		}
	}
	m.inputs = append(m.inputs, in)
	m.nonSummaryCalls++
	if m.nonSummaryCalls == 1 {
		return &schema.Message{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{{
				ID:       "c1",
				Function: schema.FunctionCall{Name: "echo", Arguments: "{}"},
			}},
			ResponseMeta: &schema.ResponseMeta{Usage: &schema.TokenUsage{
				PromptTokens: m.promptTokens(), CompletionTokens: 500,
				PromptTokenDetails: schema.PromptTokenDetails{CachedTokens: 100},
			}},
		}, nil
	}
	return &schema.Message{
		Role:    schema.Assistant,
		Content: "done",
		ResponseMeta: &schema.ResponseMeta{Usage: &schema.TokenUsage{
			PromptTokens: 9500, CompletionTokens: 700,
			CompletionTokensDetails: schema.CompletionTokensDetails{ReasoningTokens: 50},
			PromptTokenDetails:      schema.PromptTokenDetails{CachedTokens: 200},
		}},
	}, nil
}

func (m *compactionFakeModel) promptTokens() int {
	if m.firstPromptTokens > 0 {
		return m.firstPromptTokens
	}
	return 8000
}

func (m *compactionFakeModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("stream not implemented")
}

// TestIntraLoopCompaction: when tool results push the estimate over the
// budget between steps, older messages are replaced by a rolling summary
// before the next model turn.
func TestIntraLoopCompaction(t *testing.T) {
	fake := &compactionFakeModel{}
	msgs := []*schema.Message{
		schema.SystemMessage("sys"),
		// Production shape: user text lives in parts, not Content.
		{Role: schema.User, UserInputMultiContent: []schema.MessageInputPart{
			{Type: schema.ChatMessagePartTypeText, Text: strings.Repeat("u", 6000)},
		}},
	}
	req := ChatRequest{
		ContextBudgetChars: 10000,
		ToolExec: func(ctx context.Context, name string, input json.RawMessage) (string, error) {
			return strings.Repeat("y", 6000), nil
		},
	}
	result, err := runToolLoopGenerate(context.Background(), fake, msgs, nil, req, nil)
	if err != nil {
		t.Fatalf("loop: %v", err)
	}
	if result.Text != "done" {
		t.Fatalf("text = %q, want done", result.Text)
	}
	if fake.nonSummaryCalls != 2 {
		t.Fatalf("expected 2 model turns, got %d inputs=%d", fake.nonSummaryCalls, len(fake.inputs))
	}
	found := false
	for _, m := range fake.inputs[1] {
		if strings.Contains(m.Content, "SUMMARY-X") {
			found = true
		}
	}
	if !found {
		t.Fatalf("second turn missing compacted summary: %+v", fake.inputs[1])
	}
	if result.Usage.InputTokens < 3 {
		t.Fatalf("summarizer usage not accumulated: %+v", result.Usage)
	}
	// Occupancy tracks the final model step (9500 prompt + 700
	// completion), not the loop sum and not the summarizer call in
	// between; the totals still include every step (8000 + 3 + 9500).
	if result.Usage.LastInputTokens != 9500 || result.Usage.LastOutputTokens != 700 ||
		result.Usage.LastReasoningTokens != 50 || result.Usage.LastCacheReadTokens != 200 {
		t.Fatalf("last-step usage = %+v, want last {9500 700 50 200}", result.Usage)
	}
	if result.Usage.InputTokens != 8000+3+9500 || result.Usage.OutputTokens != 500+2+700 {
		t.Fatalf("turn totals = %+v, want input 17503 output 1202", result.Usage)
	}
}

// The turn totals sum every step (quota accounting), while Last*
// always mirrors the most recent model step (window occupancy).
// Compaction summaries count toward the totals only, and folding in a
// delegated run's usage never moves the parent's Last*.
func TestUsageAddStepTracksLastStep(t *testing.T) {
	meta := func(prompt, completion, reasoning, cacheRead int) *schema.ResponseMeta {
		return &schema.ResponseMeta{Usage: &schema.TokenUsage{
			PromptTokens: prompt, CompletionTokens: completion,
			CompletionTokensDetails: schema.CompletionTokensDetails{ReasoningTokens: reasoning},
			PromptTokenDetails:      schema.PromptTokenDetails{CachedTokens: cacheRead},
		}}
	}

	var u Usage
	u.addStep(meta(8000, 500, 10, 100))
	u.add(meta(900, 40, 0, 0)) // compaction summary between steps
	u.addStep(meta(9500, 700, 50, 200))

	if u.InputTokens != 8000+900+9500 || u.OutputTokens != 500+40+700 {
		t.Fatalf("totals = %+v, want input 18400 output 1240", u)
	}
	if u.LastInputTokens != 9500 || u.LastOutputTokens != 700 ||
		u.LastReasoningTokens != 50 || u.LastCacheReadTokens != 200 {
		t.Fatalf("last step = %+v, want last {9500 700 50 200}", u)
	}

	child := Usage{InputTokens: 3000, OutputTokens: 100, LastInputTokens: 3000, LastOutputTokens: 100}
	u.Add(child)
	if u.InputTokens != 18400+3000 || u.LastInputTokens != 9500 || u.LastOutputTokens != 700 {
		t.Fatalf("after Add(child) = %+v, want totals grown but last step untouched", u)
	}
}

// TestCompactionSkipsStepZero: an over-budget initial history is passed
// to the first model call untouched (callers already fit it); compaction
// only runs between steps, once tool results have grown the prompt.
func TestCompactionSkipsStepZero(t *testing.T) {
	fake := &compactionFakeModel{}
	msgs := []*schema.Message{
		schema.SystemMessage("sys"),
		{Role: schema.User, UserInputMultiContent: []schema.MessageInputPart{
			{Type: schema.ChatMessagePartTypeText, Text: strings.Repeat("u", 20000)},
		}},
	}
	req := ChatRequest{ContextBudgetChars: 10000}
	if _, err := runToolLoopGenerate(context.Background(), fake, msgs, nil, req, nil); err != nil {
		t.Fatalf("loop: %v", err)
	}
	if fake.summaryCalls != 0 {
		t.Fatalf("summarizer called at step 0 (%d times), want 0", fake.summaryCalls)
	}
	if len(fake.inputs) != 1 {
		t.Fatalf("expected 1 model turn, got %d", len(fake.inputs))
	}
}

// TestToolResultPruneAvoidsSummarizer: when pruning the middle of an
// oversized tool result brings the estimate back under budget, the loop
// continues without a summarizer round-trip, keeping head and tail.
func TestToolResultPruneAvoidsSummarizer(t *testing.T) {
	fake := &compactionFakeModel{}
	msgs := []*schema.Message{
		schema.SystemMessage("sys"),
		schema.UserMessage("hi"),
	}
	big := "HEAD" + strings.Repeat("a", 5000) + strings.Repeat("m", 10000) +
		strings.Repeat("t", 500) + "TAIL"
	req := ChatRequest{
		ContextBudgetChars: 10000,
		ToolExec: func(ctx context.Context, name string, input json.RawMessage) (string, error) {
			return big, nil
		},
	}
	result, err := runToolLoopGenerate(context.Background(), fake, msgs, nil, req, nil)
	if err != nil {
		t.Fatalf("loop: %v", err)
	}
	if result.Text != "done" {
		t.Fatalf("text = %q, want done", result.Text)
	}
	if fake.summaryCalls != 0 {
		t.Fatalf("summarizer called %d times, want 0 (prune should suffice)", fake.summaryCalls)
	}
	if len(fake.inputs) != 2 {
		t.Fatalf("expected 2 model turns, got %d", len(fake.inputs))
	}
	var toolText string
	for _, m := range fake.inputs[1] {
		if m.Role == schema.Tool {
			toolText = m.Content
		}
	}
	if !strings.Contains(toolText, "HEAD") || !strings.Contains(toolText, "TAIL") {
		t.Fatalf("pruned tool result lost head or tail: %.80q...%q", toolText, toolText[max(0, len(toolText)-20):])
	}
	if !strings.Contains(toolText, "[... tool result middle pruned ...]") {
		t.Fatalf("pruned tool result missing marker: %.80q", toolText)
	}
	if strings.Contains(toolText, strings.Repeat("m", 2000)) {
		t.Fatalf("pruned tool result still carries the middle (%d chars)", len(toolText))
	}
}

// Pruning clones changed messages (caller's history is untouched), leaves
// small results alone, and is a no-op on already-pruned text.
func TestPruneToolResultsClonesAndIsIdempotent(t *testing.T) {
	big := "H" + strings.Repeat("x", 9000) + "T"
	msgs := []*schema.Message{
		schema.SystemMessage("sys"),
		schema.ToolMessage(big, "c1", schema.WithToolName("echo")),
		schema.ToolMessage("small", "c2", schema.WithToolName("echo")),
	}
	pruned, changed := pruneToolResults(msgs)
	if !changed {
		t.Fatal("expected prune to change the oversized tool result")
	}
	if msgs[1].Content != big {
		t.Fatal("prune mutated the caller's tool message")
	}
	if pruned[1] == msgs[1] || pruned[2] != msgs[2] {
		t.Fatal("prune must clone only the changed message")
	}
	if _, changed := pruneToolResults(pruned); changed {
		t.Fatal("prune is not idempotent")
	}
}

// TestCompactionThresholdTriggersBelowBudget: with the prompt estimate
// under the full budget but over threshold*budget, compaction fires at
// threshold 0.8 and does not fire at 0.95. The fake reports few prompt
// tokens so only the char estimate can trigger.
func TestCompactionThresholdTriggersBelowBudget(t *testing.T) {
	for _, tc := range []struct {
		threshold float64
		want      int
	}{
		{threshold: 0.8, want: 1},
		{threshold: 0.95, want: 0},
	} {
		fake := &compactionFakeModel{firstPromptTokens: 100}
		msgs := []*schema.Message{
			schema.SystemMessage("sys"),
			schema.UserMessage(strings.Repeat("a", 2000)),
			schema.UserMessage(strings.Repeat("b", 4000)),
		}
		req := ChatRequest{
			ContextBudgetChars:  10000,
			CompactionThreshold: tc.threshold,
			ToolExec: func(ctx context.Context, name string, input json.RawMessage) (string, error) {
				return strings.Repeat("y", 2500), nil
			},
		}
		if _, err := runToolLoopGenerate(context.Background(), fake, msgs, nil, req, nil); err != nil {
			t.Fatalf("threshold %v: loop: %v", tc.threshold, err)
		}
		if fake.summaryCalls != tc.want {
			t.Fatalf("threshold %v: summarizer calls = %d, want %d", tc.threshold, fake.summaryCalls, tc.want)
		}
	}
}

// TestCompactionAnchorTriggersOnReportedUsage: the char estimate stays
// under the trigger, but the provider-reported prompt tokens of the last
// step exceed it, so compaction fires anyway.
func TestCompactionAnchorTriggersOnReportedUsage(t *testing.T) {
	fake := &compactionFakeModel{firstPromptTokens: 8000}
	msgs := []*schema.Message{
		schema.SystemMessage("sys"),
		schema.UserMessage(strings.Repeat("a", 3000)),
		schema.UserMessage(strings.Repeat("b", 3000)),
	}
	req := ChatRequest{
		ContextBudgetChars:  10000,
		CompactionThreshold: 0.8,
		ToolExec: func(ctx context.Context, name string, input json.RawMessage) (string, error) {
			return strings.Repeat("y", 1000), nil
		},
	}
	if _, err := runToolLoopGenerate(context.Background(), fake, msgs, nil, req, nil); err != nil {
		t.Fatalf("loop: %v", err)
	}
	if fake.summaryCalls != 1 {
		t.Fatalf("summarizer calls = %d, want 1 (usage anchor should trigger)", fake.summaryCalls)
	}
}

// TestCompactionUsesSummarizeFunc: when ChatRequest.summarizeFunc is set
// (providers with a schema-constrained main model), the summary comes
// from it, not from the main model.
func TestCompactionUsesSummarizeFunc(t *testing.T) {
	fake := &compactionFakeModel{}
	summarizeCalls := 0
	msgs := []*schema.Message{
		schema.SystemMessage("sys"),
		{Role: schema.User, UserInputMultiContent: []schema.MessageInputPart{
			{Type: schema.ChatMessagePartTypeText, Text: strings.Repeat("u", 6000)},
		}},
	}
	req := ChatRequest{
		ContextBudgetChars: 10000,
		ToolExec: func(ctx context.Context, name string, input json.RawMessage) (string, error) {
			return strings.Repeat("y", 6000), nil
		},
		summarizeFunc: func(ctx context.Context, in []*schema.Message) (*schema.Message, error) {
			summarizeCalls++
			return &schema.Message{Role: schema.Assistant, Content: "SUMMARY-FUNC facts"}, nil
		},
	}
	result, err := runToolLoopGenerate(context.Background(), fake, msgs, nil, req, nil)
	if err != nil {
		t.Fatalf("loop: %v", err)
	}
	if result.Text != "done" {
		t.Fatalf("text = %q, want done", result.Text)
	}
	if summarizeCalls != 1 {
		t.Fatalf("summarizeFunc called %d times, want 1", summarizeCalls)
	}
	if fake.summaryCalls != 0 {
		t.Fatalf("main model used as summarizer (%d times), want 0", fake.summaryCalls)
	}
	found := false
	for _, m := range fake.inputs[1] {
		if strings.Contains(m.Content, "SUMMARY-FUNC") {
			found = true
		}
	}
	if !found {
		t.Fatalf("second turn missing summarizeFunc summary: %+v", fake.inputs[1])
	}
}
