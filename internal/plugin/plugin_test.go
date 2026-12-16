package plugin

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/longafterx/cpa-agy-relay/internal/agy"
)

func TestErrorEnvelopeCarriesRetryAfter(t *testing.T) {
	raw := mustErrorEnvelope(&agy.Error{Code: "agy_quota_exhausted", Message: "exhausted", HTTPStatus: http.StatusTooManyRequests, Retryable: true, RetryAfterSeconds: 90})
	var env struct {
		OK    bool `json:"ok"`
		Error struct {
			Code              string `json:"code"`
			HTTPStatus        int    `json:"http_status"`
			Retryable         bool   `json:"retryable"`
			RetryAfterSeconds int    `json:"retry_after_seconds"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if env.OK || env.Error.Code != "agy_quota_exhausted" || env.Error.HTTPStatus != 429 || !env.Error.Retryable || env.Error.RetryAfterSeconds != 90 {
		t.Fatalf("unexpected envelope: %s", raw)
	}
}

func TestRegistrationUsesPerAuthModels(t *testing.T) {
	caps := pluginRegistration().Capabilities
	if caps.ExecutorModelScope != "oauth" {
		t.Fatalf("ExecutorModelScope = %q; the host only calls model.for_auth under oauth", caps.ExecutorModelScope)
	}
	if caps.ModelRouter {
		t.Fatal("the host rejects self routes under oauth, so no model router may be declared")
	}
}

func TestModelRouteAnswersNotHandled(t *testing.T) {
	raw, err := handleMethod(methodModelRoute, []byte(`{"RequestedModel":"agy-relay/x"}`), nil)
	if err != nil || strings.Contains(string(raw), `"Handled":true`) {
		t.Fatalf("unexpected route answer %s, %v", raw, err)
	}
}

func TestStreamCloseUsageEnvelope(t *testing.T) {
	var calls int
	host := HostCall(func(method string, raw []byte) ([]byte, int, error) {
		calls++
		if method != "host.stream.close" {
			t.Fatalf("method %s", method)
		}
		var req struct {
			ID    string `json:"stream_id"`
			Usage []struct {
				Name  string
				Value *float64
				Unit  string
			} `json:"usage_measurements"`
		}
		if err := json.Unmarshal(raw, &req); err != nil || req.ID != "stream-test" {
			t.Fatalf("stream close %s", raw)
		}
		if calls == 1 {
			if len(req.Usage) != 1 || req.Usage[0].Name != "mcp.wait_ms" || req.Usage[0].Value == nil || *req.Usage[0].Value != 0 || req.Usage[0].Unit != "ms" {
				t.Fatalf("missing explicit zero: %s", raw)
			}
		} else if strings.Contains(string(raw), "usage_measurements") {
			t.Fatalf("unexpected measurements: %s", raw)
		}
		return []byte(`{"ok":true}`), 0, nil
	})
	host.closeWithUsage("stream-test", nil, []agy.UsageMeasurement{{Name: "mcp.wait_ms", Value: 0, Unit: "ms"}})
	host.closeStream("stream-test", nil)
	if calls != 2 {
		t.Fatal(calls)
	}
}
