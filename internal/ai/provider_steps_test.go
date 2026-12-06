package ai

import "testing"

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
