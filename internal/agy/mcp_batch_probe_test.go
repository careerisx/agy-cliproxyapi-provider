//go:build mcp_embed && mcp_probe && !windows

package agy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Opt-in capability probe. Run only with a local CLI and the mock model in
// testdata. The observation window here must never be added to the relay.
func TestMCPBatchDelivery(t *testing.T) {
	bin := os.Getenv("AGY_MCP_PROBE_BIN")
	if !filepath.IsAbs(bin) || !isExecutableFile(bin) {
		t.Fatal("set AGY_MCP_PROBE_BIN to the absolute path of a local agy executable")
	}
	cfg := DefaultConfig()
	cfg.ACPToolTransport = "mcp"
	cfg.AccountHome = t.TempDir()
	cfg.BinaryPath = filepath.Join(cfg.AccountHome, "agy")
	wrapper, err := os.ReadFile("testdata/mcp_probe.py")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.BinaryPath, wrapper, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mcpTurns.cancelExcept(nil) })
	opts := agyOptions{HasTools: true}
	input := []responseObject{{"role": "user", "content": "lookup"}}
	tools := json.RawMessage(`[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"step":{"type":"integer"}}}}]`)
	for i := 0; i <= 7; i++ {
		body, err := json.Marshal(responseObject{"tools": tools, "input": input, "parallel_tool_calls": true})
		if err != nil {
			t.Fatal(err)
		}
		req := Request{Model: "agy-relay/default", Payload: body}
		r, err := executeNonStreamACP(req, cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		if i == 7 {
			if len(r.toolCalls) != 0 || r.Usage.TotalTokens != 162 || r.Response != "OK" {
				t.Fatalf("unexpected final response, calls=%d usage=%+v", len(r.toolCalls), r.Usage)
			}
			t.Log("seven handoffs completed, usage charged once for the tool batch")
			return
		}
		if len(r.toolCalls) != 1 {
			t.Fatalf("handoff %d contained %d calls", i+1, len(r.toolCalls))
		}
		call := r.toolCalls[0]
		if i == 0 {
			if r.Usage.TotalTokens != 42938 || r.trace.state != usageReported {
				t.Fatalf("unexpected initial usage %+v", r.Usage)
			}
			w, err := mcpTurns.peek(call.ID, mcpScope(req, cfg, opts))
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-w.turn.bridge.calls:
				t.Fatal("second MCP call arrived while the first result was withheld, re-evaluate batch delivery")
			case <-w.turn.done:
				t.Fatal("CLI stopped before receiving the first result")
			case <-time.After(1200 * time.Millisecond):
				t.Log("no second MCP call during the 1.2 s hold")
			}
		} else if r.Usage.TotalTokens != 0 || r.trace.state != usageContinuation {
			t.Fatalf("handoff %d usage %s %+v", i+1, r.trace.state, r.Usage)
		}
		input = append(input, responseObject{"type": "function_call", "call_id": call.ID, "name": call.Function.Name, "arguments": call.Function.Arguments},
			responseObject{"type": "function_call_output", "call_id": call.ID, "output": "123"})
	}
}
