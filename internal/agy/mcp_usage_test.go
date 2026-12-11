package agy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMCPUsageResumedSessionAndDelayedSnapshot(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(StateDir(home), "brain", "session", ".system_generated", "logs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "transcript.jsonl")
	const history = `{"type":"USER_INPUT","step_index":0}
{"type":"PLANNER_RESPONSE","step_index":1,"source":"MODEL","status":"DONE","input_tokens":80000,"output_tokens":200,"tool_calls":[{"name":"mcp_ide-tools_lookup"}]}
`
	const seed = `{"type":"USER_INPUT","step_index":2}
{"type":"PLANNER_RESPONSE","step_index":3,"source":"MODEL","status":"DONE","input_tokens":60000,"output_tokens":7}
`
	const turn = `{"type":"USER_INPUT","step_index":4}
{"type":"PLANNER_RESPONSE","step_index":5,"source":"MODEL","status":"DONE","input_tokens":100,"cache_read_tokens":40,"output_tokens":3,"tool_calls":[{"name":"read_file"}]}
{"type":"PLANNER_RESPONSE","step_index":7,"source":"MODEL","status":"DONE","input_tokens":4,"cache_read_tokens":140,"output_tokens":5,"tool_calls":[{"name":"mcp_ide-tools_lookup"}]}
`
	if err := os.WriteFile(path, []byte(history), 0600); err != nil {
		t.Fatal(err)
	}
	usage := startMCPUsage(home, "session", true)
	if err := os.WriteFile(path, []byte(history+seed+turn[:len(turn)-3]), 0600); err != nil {
		t.Fatal(err)
	}
	// agy may finish replacing a partial snapshot just after the bridge receives the call.
	done := make(chan error, 1)
	go func() { time.Sleep(35 * time.Millisecond); done <- os.WriteFile(path, []byte(history+seed+turn), 0600) }()
	first := usage.atCall(context.Background())
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if first != (agyUsage{InputTokens: 284, CacheReadTokens: 180, OutputTokens: 8, TotalTokens: 292}) {
		t.Fatalf("first handoff with historical and internal generations: %+v", first)
	}
	const next = `{"type":"PLANNER_RESPONSE","step_index":9,"source":"MODEL","status":"DONE","input_tokens":7,"cache_read_tokens":50,"output_tokens":13,"tool_calls":[{"name":"mcp_ide-tools_lookup"}]}
`
	if err := os.WriteFile(path, []byte(history+seed+turn+next), 0600); err != nil {
		t.Fatal(err)
	}
	if got := usage.atCall(context.Background()); got != (agyUsage{InputTokens: 57, CacheReadTokens: 50, OutputTokens: 13, TotalTokens: 70}) {
		t.Fatalf("second generation: %+v", got)
	}
	// A client that stops here already has both completed model generations.
	// A final ACP reply without usage can still use the last completed record.
	const final = `{"type":"PLANNER_RESPONSE","step_index":11,"source":"MODEL","status":"DONE","input_tokens":12,"cache_read_tokens":52,"output_tokens":17}
`
	if err := os.WriteFile(path, []byte(history+seed+turn+next+final), 0600); err != nil {
		t.Fatal(err)
	}
	var result agyResult
	usage.finish(&result)
	if result.Usage != (agyUsage{InputTokens: 64, CacheReadTokens: 52, OutputTokens: 17, TotalTokens: 81}) || !result.unknownReasoning {
		t.Fatalf("final transcript usage: %+v", result)
	}
}

func TestMCPUsageFallbackWithoutRestoredTranscript(t *testing.T) {
	u := startMCPUsage(t.TempDir(), "missing", true)
	if got := u.atCall(context.Background()); got != (agyUsage{}) {
		t.Fatalf("unexpected usage: %+v", got)
	}
	total := agyUsage{InputTokens: 30, CacheReadTokens: 25, OutputTokens: 10, ThinkingTokens: 3, TotalTokens: 40}
	r := agyResult{Usage: total}
	u.finish(&r)
	if r.Usage != total || r.unknownReasoning {
		t.Fatalf("lost final ACP usage: %+v", r)
	}
}
