package plugin

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/careerisx/agy-cliproxyapi-provider/internal/agy"
)

func TestHandleManagementLimits(t *testing.T) {
	for _, tt := range []struct{ name, legacy string }{
		{name: "standalone", legacy: "0"},
		{name: "slash command", legacy: "1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CPA_TEST_LEGACY_USAGE", tt.legacy)
			setupUsage(t)
			resp := handleManagement(managementRequest{Method: "GET", Path: "/v0/management/agy-relay/limits"})
			if resp.StatusCode != http.StatusOK || resp.Headers.Get("Cache-Control") != "no-store" {
				t.Fatalf("status = %d body=%s", resp.StatusCode, resp.Body)
			}
			var report limitsReport
			if err := json.Unmarshal(resp.Body, &report); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if report.Provider != "agy-relay" || len(report.Groups) != 2 || report.FetchedAt == "" {
				t.Fatalf("unexpected report: %#v", report)
			}
		})
	}

	if resp := handleManagement(managementRequest{Method: "GET", Path: "/v0/management/agy-relay/other"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown route status = %d", resp.StatusCode)
	}
}

func TestHandleManagementLimitsFetchError(t *testing.T) {
	setupUsage(t)
	t.Setenv("CPA_TEST_USAGE_ERROR", "agy not logged in")
	resp := handleManagement(managementRequest{Method: "GET", Path: "/agy-relay/limits"})
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(resp.Body), "agy not logged in") {
		t.Fatalf("status = %d body=%s", resp.StatusCode, resp.Body)
	}
}

func TestQuotaFetchFromLimits(t *testing.T) {
	limits := fixtureLimits(t)
	out := quotaFetchFromLimits(&limits)
	if out == nil || len(out.Groups) != 2 || out.Groups[1].DisplayName != "Claude and GPT models" {
		t.Fatalf("unexpected groups: %#v", out)
	}
	if b := out.Groups[1].Buckets[0]; b.Window != "weekly" || b.RemainingFraction != 0 {
		t.Fatalf("unexpected weekly bucket: %#v", b)
	}
	if b := out.Groups[1].Buckets[1]; b.RemainingFraction != 1 {
		t.Fatalf("disabled bucket should report full remaining: %#v", b)
	}
	limits.Groups[0].Buckets[1].RemainingFraction = nil
	if quota := quotaFetchFromLimits(&limits); quota != nil {
		t.Fatalf("unknown balance became a successful quota: %#v", quota)
	}
}

func fixtureLimits(t *testing.T) agy.Limits {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/usage.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample struct{ Command struct{ Data agy.Limits } }
	if err := json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	return sample.Command.Data
}

func TestQuotaFetchDoesNotReportCachedSuccessOnFailure(t *testing.T) {
	setupUsage(t)
	method := methodQuotaFetch
	req := []byte(`{"provider":"agy-relay"}`)
	if _, ok := Dispatch(&method, req, nil); !ok {
		t.Fatal("initial quota fetch failed")
	}
	t.Setenv("CPA_TEST_USAGE_ERROR", "Eligibility check failed: loadCodeAssist EOF")
	raw, ok := Dispatch(&method, req, nil)
	var response envelope
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	if ok || response.OK || response.Error == nil || len(response.Result) != 0 {
		t.Fatalf("stale quota returned as success: %s", raw)
	}
	report := handleManagement(managementRequest{Path: limitsManagementPath})
	var history limitsReport
	if err := json.Unmarshal(report.Body, &history); err != nil || history.FetchedAt == "" || history.Error == "" || len(history.Groups) != 2 {
		t.Fatalf("account history missing: %s", report.Body)
	}
	t.Setenv("CPA_TEST_USAGE_ERROR", "")
	if raw, ok = Dispatch(&method, req, nil); !ok || !strings.Contains(string(raw), "Gemini Models") {
		t.Fatalf("manual retry did not bypass the failure cache: %s", raw)
	}
}
