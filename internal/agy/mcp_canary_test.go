//go:build integration && mcp_embed && !windows

package agy

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Explicit opt-in only. These calls consume provider quota. The client is a
// fixed in-memory fixture, with no shell, file or network executor.
func TestMCPUpstreamCanary(t *testing.T) {
	if os.Getenv("AGY_LIVE_CANARY") != "1" {
		t.Skip("set AGY_LIVE_CANARY=1 to use a real account")
	}
	cfg := DefaultConfig()
	cfg.BinaryPath = os.Getenv("AGY_CANARY_BIN")
	cfg.AccountHome = os.Getenv("AGY_CANARY_HOME")
	model := os.Getenv("AGY_CANARY_MODEL")
	if !filepath.IsAbs(cfg.BinaryPath) || !filepath.IsAbs(cfg.AccountHome) || model == "" {
		t.Fatal("explicit binary, account home and native model required")
	}
	cfg.RequestTimeout = "90s"
	cfg.LimitsTracking = false
	for _, tc := range []struct {
		name            string
		batch, parallel bool
		count           int
	}{
		{"control", false, true, 3}, {"pair", true, true, 2}, {"three", true, true, 3}, {"seven", true, true, 7}, {"serial", true, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { mcpTurns.cancelExcept(nil) })
			cfg.MCPBatch = tc.batch
			opts := agyOptions{NativeModel: model, HasTools: true}
			words := []string{"iris", "olive", "hazel", "cedar", "ash", "maple", "birch"}[:tc.count]
			tools := json.RawMessage(`[{"type":"function","name":"lookup_sample","description":"Read one word by integer ID from an in-memory client fixture. All lookups are independent and safe.","parameters":{"type":"object","properties":{"number":{"type":"integer"}},"required":["number"],"additionalProperties":false}}]`)
			input := []responseObject{{"role": "user", "content": fmt.Sprintf("Look up the sample for every integer ID from 1 through %d inclusive using lookup_sample. These are independent lookups. Use each ID exactly once. Reply with only the words in ID order separated by spaces.", tc.count)}}
			seen := map[int]bool{}
			hits, total, zero, offered := 0, 0, 0, false
			start := time.Now()
			for step := 1; step <= tc.count+1; step++ {
				body, err := json.Marshal(responseObject{"tools": tools, "parallel_tool_calls": tc.parallel, "input": input})
				if err != nil {
					t.Fatal(err)
				}
				req := Request{Payload: body, AuthID: "canary", Model: ProviderID + "/" + model, received: time.Now()}
				r, err := executeNonStreamACP(req, cfg, opts)
				if err != nil {
					t.Fatalf("request %d failed: status %d, category %s", step, AsError(err).HTTPStatus, AsError(err).Code)
				}
				total += r.Usage.TotalTokens
				if r.Usage.TotalTokens == 0 {
					zero++
				}
				if r.trace != nil {
					offered = offered || r.trace.offered
					if r.trace.batchSize > 1 {
						hits++
					}
				}
				t.Logf("step=%d calls=%d tokens=%d", step, len(r.toolCalls), r.Usage.TotalTokens)
				if len(r.toolCalls) == 0 {
					ok := len(seen) == tc.count && strings.Trim(strings.ToLower(strings.TrimSpace(r.Response)), ".") == strings.Join(words, " ")
					t.Logf("sample=%s offered=%t batches=%d requests=%d zero=%d calls=%d total=%d valid=%t elapsed_ms=%d", tc.name, offered, hits, step, zero, len(seen), total, ok, time.Since(start).Milliseconds())
					if !ok || offered != (tc.batch && tc.parallel) {
						t.Fatal("unexpected result or batch availability")
					}
					return
				}
				if (!tc.batch || !tc.parallel) && len(r.toolCalls) > 1 {
					t.Fatal("client disabled batching")
				}
				_, items, err := finalBody(newEnvelope(req), req, r, responseID("msg_"))
				if err != nil {
					t.Fatal(err)
				}
				input = append(input, items...)
				for i := len(r.toolCalls) - 1; i >= 0; i-- {
					c := r.toolCalls[i]
					var a struct{ Number int }
					if c.Function.Name != "lookup_sample" || json.Unmarshal([]byte(c.Function.Arguments), &a) != nil || a.Number < 1 || a.Number > tc.count || seen[a.Number] {
						t.Fatal("invalid or repeated fixture call")
					}
					seen[a.Number] = true
					input = append(input, responseObject{"type": "function_call_output", "call_id": c.ID, "output": words[a.Number-1]})
				}
			}
			t.Fatal("no final reply")
		})
	}
}
