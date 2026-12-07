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
		}, nil
	}
	return &schema.Message{Role: schema.Assistant, Content: "done"}, nil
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
