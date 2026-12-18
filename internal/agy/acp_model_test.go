package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestACPModelDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name, first, later, model             string
		wantStatus, wantAttempts, wantPrompts int
	}{
		{"empty then restored", "empty", "ok", "gemini-4-hydrogen", 0, 2, 1},
		{"config error then restored", "discovery", "ok", "gemini-4-hydrogen", 0, 2, 1},
		{"no models", "empty", "empty", "gemini-4-hydrogen", 503, 2, 0},
		{"default also needs a catalog", "empty", "empty", "", 503, 2, 0},
		{"listed but rejected", "reject", "reject", "gemini-4-hydrogen", 503, 2, 0},
		{"confirmed missing", "reject", "ok", "absent-model", 404, 1, 0},
		{"invalid parameters", "invalid", "ok", "absent-model", 502, 1, 0},
		{"quota", "quota", "ok", "absent-model", 429, 1, 0},
		{"authentication", "auth", "ok", "absent-model", 401, 1, 0},
		{"permission", "denied", "ok", "absent-model", 403, 1, 0},
		{"fetch error and rejection", "both", "both", "absent-model", 503, 2, 0},
		{"error after dispatch", "late", "ok", "gemini-4-hydrogen", 503, 1, 1},
		{"error during seed", "seed", "ok", "gemini-4-hydrogen", 503, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _, modelLog, promptLog := setupFakeACP(t)
			cfg.ACPToolTransport = "prompt"
			cfg.RequestTimeout = "5s"
			trace := cfg.Workdir + "/setup"
			t.Setenv("ACP_SETUP_TRACE", trace)
			t.Setenv("ACP_FIRST", tc.first)
			t.Setenv("ACP_LATER", tc.later)
			stub := strings.Replace(fakeACPAgy, "    session/new)", `    session/new)
      mode=$ACP_FIRST
      if [ -f "$ACP_SETUP_TRACE" ]; then mode=$ACP_LATER; fi
      echo "$$" >> "$ACP_SETUP_TRACE"
      case "$mode" in
        empty) printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"empty","configOptions":[{"id":"mode"}]}}\n' "$id"; continue;;
        discovery) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"failed to get model config: loadCodeAssist EOF"}}\n' "$id"; continue;;
      esac`, 1)
			stub = strings.Replace(stub, "    session/set_model)", `    session/set_model)
      case "$mode" in
        reject) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: rejected"}}\n' "$id"; continue;;
        invalid) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"invalid params"}}\n' "$id"; continue;;
        auth) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"loadCodeAssist: UNAUTHENTICATED"}}\n' "$id"; continue;;
        denied) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"loadCodeAssist: PERMISSION_DENIED"}}\n' "$id"; continue;;
        both) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"loadCodeAssist EOF: Unknown model ID"}}\n' "$id"; continue;;
        quota) printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"rate limit exceeded"}}\n' "$id"; continue;;
      esac`, 1)
			stub = strings.Replace(stub, `      sid=$(printf`, `      if [ "$mode" = "late" ] || [ "$mode" = "seed" ]; then
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: rejected"}}\n' "$id"
        continue
      fi
      sid=$(printf`, 1)
			if err := os.WriteFile(cfg.BinaryPath, []byte(stub), 0700); err != nil {
				t.Fatal(err)
			}
			req := Request{Payload: []byte(`{"input":"hello"}`)}
			if tc.first == "seed" {
				req.Payload, _ = json.Marshal(map[string]string{"input": strings.Repeat("a", acpTextBudget+1)})
			}
			opts := agyOptions{NativeModel: tc.model, ReasoningEffort: "xhigh"}
			_, err := executeNonStreamACP(req, cfg, opts)
			assertModelResult(t, err, tc.wantStatus)
			attempts, _ := os.ReadFile(trace)
			prompts, _ := os.ReadFile(promptLog)
			if got := len(strings.Fields(string(attempts))); got != tc.wantAttempts || bytes.Count(prompts, []byte("\n")) != tc.wantPrompts {
				t.Fatalf("session attempts = %d, prompts = %d", got, bytes.Count(prompts, []byte("\n")))
			}
			if tc.first == "seed" && !bytes.Contains(prompts, []byte(strings.TrimSpace(seedContinues))) {
				t.Fatal("expected the first prompt to be a seed")
			}
			if pids := strings.Fields(string(attempts)); tc.first == "empty" && pids[0] == pids[1] {
				t.Fatal("retry reused the resident with an empty startup catalog")
			}
			if tc.wantStatus == 0 {
				log, _ := os.ReadFile(modelLog)
				if strings.TrimSpace(string(log)) != "gemini-4-hydrogen-xhigh" {
					t.Fatalf("model selections = %s", log)
				}
			}
		})
	}
}

func TestACPDiscoveryUsesOnlyTheCurrentSession(t *testing.T) {
	cfg, _, _, promptLog := setupFakeACP(t)
	cfg.ACPToolTransport = "prompt"
	// Only the first session gets a catalog. Subsequent fresh sessions must
	// fail without consuming a prompt or evicting the usable first session.
	stub := strings.Replace(fakeACPAgy, "    session/new)", `    session/new)
      if [ "$session_n" != 0 ]; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"empty","models":{"availableModels":[{"modelId":"  "}]}}}\n' "$id"
        continue
      fi`, 1)
	stub = strings.Replace(stub, "    session/set_model)", `    session/set_model)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"Unknown model ID: absent-model"}}\n' "$id"
      continue`, 1)
	if err := os.WriteFile(cfg.BinaryPath, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	req := Request{Payload: []byte(`{"input":"hello"}`)}
	first, err := executeNonStreamACP(req, cfg, agyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	resident := livePooledACP(cfg)
	opts := agyOptions{NativeModel: "absent-model"}
	_, err = executeNonStreamACP(req, cfg, opts)
	assertModelResult(t, err, 503)
	if resident == nil || livePooledACP(cfg) != resident {
		t.Fatal("a healthy resident was discarded")
	}
	// A rejection on an explicit ID only has the prior turn's catalog.
	opts.ConversationID = first.ConversationID
	_, err = executeNonStreamACP(req, cfg, opts)
	assertModelResult(t, err, 503)
	prompts, _ := os.ReadFile(promptLog)
	if bytes.Count(prompts, []byte("\n")) != 1 {
		t.Fatalf("unexpected prompts: %s", prompts)
	}
}

func TestACPDiscoveryCancelledBeforeStartup(t *testing.T) {
	cfg, pids, _, _ := setupFakeACP(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := acquireACP(ctx, cfg)
	if _, statErr := os.Stat(pids); err == nil || !os.IsNotExist(statErr) {
		t.Fatalf("cancelled startup: err=%v, pid log stat=%v", err, statErr)
	}
}

func assertModelResult(t *testing.T, err error, status int) {
	t.Helper()
	if status == 0 {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	var e *Error
	if !errors.As(err, &e) || e.HTTPStatus != status {
		t.Fatalf("want %d, got %#v", status, err)
	}
	if status == http.StatusServiceUnavailable && (e.Code != "agy_model_discovery_failed" || !e.Retryable || e.RetryAfterSeconds != 5 || strings.Contains(e.Message, "Unknown model")) {
		t.Fatalf("unsafe temporary error: %+v", *e)
	}
	if status == 404 && (e.Code != errorCodeModelNotFound || e.Retryable) {
		t.Fatalf("missing model: %+v", *e)
	}
}

func TestMCPDiscoveryBeforeKeepalive(t *testing.T) {
	for _, mode := range []string{"", "poll", "reject"} {
		t.Run("failure_"+mode, func(t *testing.T) {
			t.Setenv("CPA_TEST_MCP_DISCOVERY", mode)
			checkMCPDiscoveryBeforeKeepalive(t)
		})
	}
}

func checkMCPDiscoveryBeforeKeepalive(t *testing.T) {
	t.Helper()
	cfg, _ := setupMCPAndPromptAgents(t)
	cfg.RequestTimeout = "10s"
	trace := cfg.Workdir + "/trace"
	t.Setenv("CPA_TEST_MCP_DISCOVERY_TRACE", trace)
	t.Setenv("CPA_TEST_MCP_ALWAYS_FAIL", "1")
	old := streamKeepaliveOverride
	streamKeepaliveOverride = time.Millisecond
	t.Cleanup(func() { streamKeepaliveOverride = old })

	req := fallbackRequest(t, []json.RawMessage{fallbackTool("lookup", "private_schema_marker")}, "auto")
	var frames int
	var failure error
	req.output = StreamOutput{
		Emit:  func(string, []byte) error { frames++; return nil },
		Close: func(_ string, err error) { failure = err },
	}
	executeStreamACP(req, cfg, agyOptions{NativeModel: "gemini-4-neon", HasTools: true})
	assertModelResult(t, failure, 503)
	data, _ := os.ReadFile(trace)
	if strings.Contains(failure.Error(), "private-endpoint") {
		t.Fatal("startup diagnostics leaked through the stream")
	}
	if os.Getenv("CPA_TEST_MCP_DISCOVERY") == "poll" && bytes.Count(data, []byte("session/set_model")) != 2 {
		t.Fatalf("expected non-empty catalogs and successful selections: %s", data)
	}
	if frames != 0 || bytes.Count(data, []byte("session/new")) != 2 || bytes.Contains(data, []byte("session/prompt")) {
		t.Fatalf("emitted %d frames, ACP trace: %s", frames, data)
	}
}

func TestMCPDiscoveryRecoversBeforeToolDelivery(t *testing.T) {
	for _, mode := range []string{"", "poll"} {
		t.Run("failure_"+mode, func(t *testing.T) {
			t.Setenv("CPA_TEST_MCP_DISCOVERY", mode)
			checkMCPDiscoveryRecovery(t)
		})
	}
}

func checkMCPDiscoveryRecovery(t *testing.T) {
	t.Helper()
	trace := t.TempDir() + "/trace"
	t.Setenv("CPA_TEST_MCP_DISCOVERY_TRACE", trace)
	ExerciseMCPRoundTrip(t, func([]byte) {})
	data, _ := os.ReadFile(trace)
	log := strings.Fields(string(data))
	if len(log) != 6 || log[0] != "session/new" || log[2] != "session/new" ||
		log[1] == log[3] || log[4] != "session/prompt" || log[3] != log[5] {
		t.Fatalf("want two independent sessions and only one prompt, got %s", data)
	}
}

func TestMCPStartupDoesNotReplaceExplicitSession(t *testing.T) {
	cfg, _ := setupMCPAndPromptAgents(t)
	trace := cfg.Workdir + "/trace"
	t.Setenv("CPA_TEST_MCP_DISCOVERY_TRACE", trace)
	t.Setenv("CPA_TEST_MCP_DISCOVERY", "poll")
	req := fallbackRequest(t, []json.RawMessage{fallbackTool("lookup", "private_schema_marker")}, "auto")
	_, err := executeNonStreamACP(req, cfg, agyOptions{HasTools: true, ConversationID: "original"})
	assertModelResult(t, err, 503)
	data, _ := os.ReadFile(trace)
	if bytes.Count(data, []byte("session/resume")) != 1 || bytes.Contains(data, []byte("session/new")) || bytes.Contains(data, []byte("session/prompt")) {
		t.Fatalf("unexpected replay: %s", data)
	}
}

func TestMCPStartupIgnoresUnrelatedAndLateFailures(t *testing.T) {
	for _, mode := range []string{"noise", "late"} {
		t.Run(mode, func(t *testing.T) {
			trace := t.TempDir() + "/trace"
			t.Setenv("CPA_TEST_MCP_DISCOVERY_TRACE", trace)
			t.Setenv("CPA_TEST_MCP_DISCOVERY", mode)
			ExerciseMCPRoundTrip(t, func([]byte) {})
			data, _ := os.ReadFile(trace)
			if bytes.Count(data, []byte("session/new")) != 1 || bytes.Count(data, []byte("session/prompt")) != 1 {
				t.Fatalf("unexpected replay: %s", data)
			}
		})
	}
}
