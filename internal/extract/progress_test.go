package extract

import "testing"

func TestCodexStepReadsAFailedTurn(t *testing.T) {
	for _, tc := range []struct {
		line  string
		limit bool
	}{
		{`{"type":"turn.failed","error":{"message":"You've hit your usage limit. Upgrade to Plus to continue using Codex."}}`, true},
		{`{"type":"error","message":"You've hit your usage limit for GPT. Try again later."}`, true},
		{`{"type":"turn.failed","error":{"message":"stream disconnected before completion"}}`, false},
	} {
		step := CodexStep([]byte(tc.line))
		if !step.Failed || step.Limit != tc.limit || step.Final == "" {
			t.Errorf("%s: got %+v", tc.line, step)
		}
	}
	if step := CodexStep([]byte(`{"type":"turn.completed","usage":{"input_tokens":1200}}`)); step.Failed || step.Limit || step.Used == "" {
		t.Errorf("a finished turn: got %+v", step)
	}
}

func TestClaudeStepReadsTheUsageLimit(t *testing.T) {
	step := ClaudeStep([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour"}}`))
	if !step.Limit {
		t.Errorf("got %+v", step)
	}
	if step := ClaudeStep([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed_warning"}}`)); step.Limit {
		t.Errorf("an allowed call: got %+v", step)
	}
}
