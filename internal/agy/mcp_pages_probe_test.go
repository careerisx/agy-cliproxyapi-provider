//go:build mcp_embed && mcp_probe && !windows

package agy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The loopback model requests a marker from the omitted middle of a tool
// result without a second client call.
func TestMCPPageDelivery(t *testing.T) {
	bin := os.Getenv("AGY_MCP_PROBE_BIN")
	if !filepath.IsAbs(bin) || !isExecutableFile(bin) {
		t.Fatal("set AGY_MCP_PROBE_BIN to the absolute path of a local agy executable")
	}
	defer dropAllConvs()
	cfg := DefaultConfig()
	cfg.AccountHome = t.TempDir()
	cfg.BinaryPath = filepath.Join(cfg.AccountHome, "agy")
	cfg.RequestTimeout = "40s"
	wrapper, err := os.ReadFile("testdata/mcp_probe.py")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(cfg.BinaryPath, wrapper, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mcpTurns.cancelExcept(nil) })
	opts := agyOptions{HasTools: true}
	input := []responseObject{{"role": "user", "content": "page-fixture original question" + strings.Repeat("q", 90000)}}
	tools := json.RawMessage(`[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{}}}]`)
	run := func() agyResult {
		body, err := json.Marshal(responseObject{"input": input, "tools": tools})
		if err != nil {
			t.Fatal(err)
		}
		req := Request{Model: "agy-relay/default", Payload: body, received: time.Now()}
		r, err := executeNonStreamACP(req, cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		_, items, err := finalBody(newEnvelope(req), req, r, responseID("msg_"))
		if err != nil {
			t.Fatal(err)
		}
		input = append(input, items...)
		t.Logf("calls=%d usage=%d text=%q metrics=%v", len(r.toolCalls), r.Usage.TotalTokens, r.Response, r.measurements(time.Now()))
		return r
	}
	first := run()
	if len(first.toolCalls) != 1 || first.toolCalls[0].Function.Name != "lookup" {
		t.Fatal("expected a single client lookup")
	}
	output := strings.Repeat("X", 65000) + "PAGE_MARKER" + strings.Repeat("Y", 66061)
	input = append(input, responseObject{"type": "function_call_output", "call_id": first.toolCalls[0].ID, "output": output})
	r := run()
	metrics := mcpMeasurementValues(t, r.measurements(time.Now()))
	if r.Response != "page received" || len(r.toolCalls) != 0 || metrics["mcp.result_bytes"] != int64(len(output)) || metrics["mcp.result_paged"] != 1 || metrics["mcp.result_page_reads"] != 1 {
		t.Fatal("middle page did not reach the model")
	}
}
