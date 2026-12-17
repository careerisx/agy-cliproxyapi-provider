package agy

import (
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fixtureLimits(t *testing.T) Limits {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/usage.json")
	if err != nil {
		t.Fatal(err)
	}
	limits, err := parseAgyUsageOutput(raw)
	if err != nil {
		t.Fatalf("parseAgyUsageOutput: %v", err)
	}
	return limits
}

func stubLimits(t *testing.T, limits Limits, err error) *int {
	t.Helper()
	calls := 0
	prev := fetchLimitsFunc
	fetchLimitsFunc = func(Config) (Limits, error) {
		calls++
		return limits, err
	}
	invalidateLimits()
	t.Cleanup(func() {
		fetchLimitsFunc = prev
		invalidateLimits()
	})
	return &calls
}

func TestParseAgyUsageOutput(t *testing.T) {
	limits := fixtureLimits(t)
	if len(limits.Groups) != 2 || len(limits.Groups[1].Buckets) != 2 {
		t.Fatalf("unexpected groups: %#v", limits.Groups)
	}
	for _, raw := range []string{
		`{"status":"ERROR","error":"boom"}`,
		`{"status":"SUCCESS","response":"model text"}`,
		`{"status":"SUCCESS","command":{"name":"other","data":{"groups":[{}]}}}`,
	} {
		if _, err := parseAgyUsageOutput([]byte(raw)); err == nil {
			t.Fatal("expected error for invalid usage report", raw)
		}
	}
}

func TestQuotaCommandArgs(t *testing.T) {
	legacy := []string{"-p", "/usage", "--output-format", "json"}
	standalone := []string{"usage", "--json"}
	for _, tt := range []struct {
		version string
		want    []string
	}{
		{version: "1.1.10"},
		{version: "1.1.11", want: legacy},
		{version: "1.5.20", want: legacy},
		{version: "1.5.21", want: legacy},
		{version: "1.5.22", want: standalone},
		{version: "v2.0.0\n", want: standalone},
		{version: "unknown"},
		{version: "1.5.x"},
	} {
		t.Run(strings.TrimSpace(tt.version), func(t *testing.T) {
			got, err := quotaCommandArgs(tt.version)
			if (err != nil) != (tt.want == nil) || !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, %v; want %v", got, err, tt.want)
			}
		})
	}
}

func TestGroupForModel(t *testing.T) {
	limits := fixtureLimits(t)
	tests := map[string]string{
		"gemini-3.8-flash-high":    "Gemini Models",
		"gemini-3.8-flash":         "Gemini Models",
		"gemini-4-hydrogen-xhigh":  "Gemini Models",
		"gemini-4-hydrogen-max":    "Gemini Models",
		"gemini-4-hydrogen":        "Gemini Models",
		"claude-sonnet-4-6":        "Claude and GPT models",
		"claude-opus-4-6-thinking": "Claude and GPT models",
		"gpt-oss-120b-medium":      "Claude and GPT models",
	}
	for model, want := range tests {
		group := limits.groupForModel(model)
		if group == nil || group.Name != want {
			t.Errorf("groupForModel(%q) = %v, want %q", model, group, want)
		}
	}
	if group := limits.groupForModel(""); group != nil {
		t.Errorf("default model should not map to a group, got %q", group.Name)
	}
	if group := limits.groupForModel("gemini-3.80-pro"); group != nil {
		t.Errorf("prefix match must respect slug boundaries, got %q", group.Name)
	}
}

func TestBucketExhausted(t *testing.T) {
	limits := fixtureLimits(t)
	now := time.Now()
	weekly, fiveHour := limits.Groups[1].Buckets[0], limits.Groups[1].Buckets[1]
	if !weekly.exhausted(now) {
		t.Fatal("0% weekly bucket should be exhausted")
	}
	if fiveHour.exhausted(now) {
		t.Fatal("disabled bucket must never count as exhausted")
	}
	if weekly.exhausted(time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("bucket past its reset time must not count as exhausted")
	}
}

func TestCheckModelLimitsEnforcement(t *testing.T) {
	stubLimits(t, fixtureLimits(t), nil)
	cfg := DefaultConfig()
	if _, _, err := CurrentLimits(cfg, false); err != nil {
		t.Fatalf("currentLimits: %v", err)
	}

	if err := checkModelLimits(cfg, "claude-sonnet-4-6"); err != nil {
		t.Fatalf("enforcement is opt-in, got %v", err)
	}
	cfg.EnforceLimits = true
	err := checkModelLimits(cfg, "claude-sonnet-4-6")
	pe := AsError(err)
	if err == nil || pe.HTTPStatus != http.StatusTooManyRequests || !pe.Retryable || pe.Code != "agy_quota_exhausted" {
		t.Fatalf("expected retryable 429, got %#v", pe)
	}
	if pe.RetryAfterSeconds <= 0 {
		t.Fatalf("expected retry-after until the bucket resets, got %d", pe.RetryAfterSeconds)
	}
	if !strings.Contains(pe.Message, "Claude and GPT models") || !strings.Contains(pe.Message, "2099-11-19T02:31:24Z") || !strings.Contains(pe.Message, "weekly limit for") {
		t.Fatalf("message should name the group and reset time: %q", pe.Message)
	}
	if err := checkModelLimits(cfg, "gemini-3.8-flash"); err != nil {
		t.Fatalf("gemini group has quota left, got %v", err)
	}
}

func TestLimitHeaders(t *testing.T) {
	stubLimits(t, fixtureLimits(t), nil)
	cfg := DefaultConfig()
	_, _, _ = CurrentLimits(cfg, false)

	h := limitHeaders(cfg, "gemini-3.8-flash-low")
	if h.Get("X-AGY-Limit-Group") != "Gemini Models" {
		t.Fatalf("unexpected headers: %#v", h)
	}
	if h.Get("X-AGY-Limit-Weekly-Remaining") != "92.6%" || h.Get("X-AGY-Limit-5h-Remaining") != "99.7%" {
		t.Fatalf("unexpected remaining headers: %#v", h)
	}
	if h.Get("X-AGY-Limit-Weekly-Reset") != "2099-11-21T06:20:27Z" {
		t.Fatalf("unexpected reset header: %#v", h)
	}
	if got := limitHeaders(cfg, "claude-sonnet-4-6").Get("X-AGY-Limit-5h-Remaining"); got != "disabled" {
		t.Fatalf("disabled bucket header = %q", got)
	}

	cfg.LimitsTracking = false
	if h := limitHeaders(cfg, "gemini-3.8-flash"); h != nil {
		t.Fatalf("tracking disabled should emit no headers: %#v", h)
	}
}

func TestLimitsCacheRefresh(t *testing.T) {
	calls := stubLimits(t, fixtureLimits(t), nil)
	cfg := DefaultConfig()
	_, _, _ = CurrentLimits(cfg, false)
	_, _, _ = CurrentLimits(cfg, false)
	if *calls != 1 {
		t.Fatalf("fresh cache should not refetch, calls = %d", *calls)
	}
	markLimitsStale()
	_, _, _ = CurrentLimits(cfg, false)
	if *calls != 2 {
		t.Fatalf("stale cache should refetch, calls = %d", *calls)
	}
}

func TestClassifyAgyErrorStructured(t *testing.T) {
	stderr := "error: Individual quota reached. Resets in 84h11m49s.\n" +
		`AGY_ERROR: {"short_error":"RESOURCE_EXHAUSTED (code 429): Individual quota reached.","status":"RESOURCE_EXHAUSTED","error_code":429,"code_kind":"http","retryable":true}` + "\n"
	pe := AsError(classifyAgyError(errors.New("Individual quota reached. Resets in 84h11m49s."), stderr))
	if pe.Code != "agy_rate_limit" || pe.HTTPStatus != http.StatusTooManyRequests || !pe.Retryable {
		t.Fatalf("unexpected error: %#v", pe)
	}
	if strings.Contains(pe.Message, "AGY_ERROR") {
		t.Fatalf("structured line leaked into message: %q", pe.Message)
	}
	if strings.Count(pe.Message, "Individual quota reached") != 1 {
		t.Fatalf("duplicated message: %q", pe.Message)
	}

	timeout := `AGY_ERROR: {"short_error":"request deadline exceeded","status":"DEADLINE_EXCEEDED","retryable":false}`
	if pe := AsError(classifyAgyError(errors.New("request deadline exceeded"), timeout)); pe.HTTPStatus != http.StatusGatewayTimeout {
		t.Fatalf("timeout status = %d", pe.HTTPStatus)
	}
}

func TestClassifyAgyErrorUnknownModel(t *testing.T) {
	msg := `invalid model selection (--model "nope" --effort ""): model nope is not recognized as a known model or custom model in settings`
	if pe := AsError(classifyAgyError(errors.New(msg), "")); pe.HTTPStatus != http.StatusNotFound {
		t.Fatalf("unknown model status = %d (%s)", pe.HTTPStatus, pe.Code)
	}
}

func TestParsePluginConfigLimits(t *testing.T) {
	cfg, err := ParseConfig([]byte("limits_tracking: false\nlimits-refresh-interval: 5m\nenforce_limits: true\n"))
	if err != nil {
		t.Fatalf("parsePluginConfig: %v", err)
	}
	if cfg.LimitsTracking || cfg.LimitsRefreshInterval != "5m" || !cfg.EnforceLimits {
		t.Fatalf("unexpected cfg: %#v", cfg)
	}
	if _, err := ParseConfig([]byte("limits_refresh_interval: 1s\n")); err == nil {
		t.Fatal("expected error for too-short refresh interval")
	}
	if def := DefaultConfig(); !def.LimitsTracking || def.EnforceLimits {
		t.Fatalf("unexpected defaults: %#v", def)
	}
}

func TestLimitsCacheFailureAndRecovery(t *testing.T) {
	cfg := DefaultConfig()
	initial := fixtureLimits(t)
	stubLimits(t, initial, nil)
	good, successAt, err := CurrentLimits(cfg, false)
	if err != nil || successAt.IsZero() || good == nil {
		t.Fatalf("initial lookup: %v, %v", successAt, err)
	}
	failure := errors.New("loadCodeAssist: EOF")
	attempts := 0
	fetchLimitsFunc = func(Config) (Limits, error) {
		attempts++
		return Limits{}, failure
	}
	for _, force := range []bool{true, false} {
		history, at, err := CurrentLimits(cfg, force)
		if !errors.Is(err, failure) || history == nil || at != successAt || history.Groups[0].Name != good.Groups[0].Name {
			t.Fatalf("last good observation lost: %v, %v, %v", at, successAt, err)
		}
	}
	if attempts != 1 {
		t.Fatalf("passive read retried failure: %d attempts", attempts)
	}
	if h := limitHeaders(cfg, "gemini-4-hydrogen"); len(h) != 0 {
		t.Fatalf("published failed quota as current: %v", h)
	}
	cfg.EnforceLimits = true
	if e := checkModelLimits(cfg, "claude-sonnet-4-6"); e == nil || AsError(e).HTTPStatus != 429 {
		t.Fatalf("unexpired exhausted window should still be enforced: %v", e)
	}
	other := cfg
	other.AccountHome = "/accounts/other"
	if snapshot, at, err := CurrentLimits(other, true); !errors.Is(err, failure) || snapshot != nil || !at.IsZero() {
		t.Fatalf("unexpected history on first failure: %v, %v, %v", snapshot, at, err)
	}
	fetchLimitsFunc = func(Config) (Limits, error) {
		updated := initial
		updated.Description = "updated"
		return updated, nil
	}
	updated, at, err := CurrentLimits(cfg, true)
	if err != nil || updated == nil || updated.Description != "updated" || at.Before(successAt) {
		t.Fatalf("forced refresh did not recover: %v, %v, %v", updated, at, err)
	}
}

func TestLimitsCacheExpiredWindow(t *testing.T) {
	cfg := DefaultConfig()
	cfg.LimitsRefreshInterval = "5m"
	limits := fixtureLimits(t)
	reset := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	limits.Groups[0].Buckets[1].ResetTime = reset.Format(time.RFC3339)
	failure := errors.New("EOF")
	attempts := stubLimits(t, Limits{}, failure)
	// Seed the cache as it was just before the five-hour window ended.
	cache := limitsCacheFor(cfg)
	cache.store(cfg, limits, nil, time.Now().Add(-2*time.Minute))
	if !cache.nextRefresh.Equal(reset) {
		t.Fatalf("next refresh = %v, want five-hour reset", cache.nextRefresh)
	}
	for range 2 {
		cached, _, err := CurrentLimits(cfg, false)
		if !errors.Is(err, failure) || cached == nil {
			t.Fatalf("expected a refresh error and historical report: %v", err)
		}
		buckets := cached.Groups[0].Buckets
		if buckets[1].RemainingFraction != nil || buckets[1].ResetTime == "" || buckets[0].RemainingFraction == nil {
			t.Fatalf("invalid expired and weekly values: %+v", buckets)
		}
	}
	if *attempts != 1 || limits.Groups[0].Buckets[1].RemainingFraction == nil {
		t.Fatalf("retried a failed refresh %d times or mutated the snapshot", *attempts)
	}
}

func TestLimitsRejectInvalidRefresh(t *testing.T) {
	for _, tt := range []struct {
		name string
		edit func(*agyLimitBucket)
	}{
		{"missing remaining", func(b *agyLimitBucket) { b.RemainingFraction = nil }},
		{"expired", func(b *agyLimitBucket) { b.ResetTime = "2000-01-01T00:00:00Z" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := DefaultConfig()
			bad := fixtureLimits(t)
			tt.edit(&bad.Groups[0].Buckets[1])
			calls := stubLimits(t, bad, nil)
			for range 2 {
				if limits, at, err := CurrentLimits(cfg, false); err == nil || limits != nil || !at.IsZero() {
					t.Fatalf("invalid report accepted: %v, %v, %v", limits, at, err)
				}
			}
			if *calls != 1 {
				t.Fatalf("invalid report retried immediately: %d calls", *calls)
			}
		})
	}
}

func TestLimitsRefreshCoalescesPerAccount(t *testing.T) {
	cfg := DefaultConfig()
	initial := fixtureLimits(t)
	stubLimits(t, initial, nil)
	if _, _, err := CurrentLimits(cfg, false); err != nil {
		t.Fatal(err)
	}
	markLimitsStale()
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	fetchLimitsFunc = func(account Config) (Limits, error) {
		if account.AccountHome == cfg.AccountHome {
			if calls.Add(1) == 1 {
				close(started)
			}
			<-release
		}
		updated := initial
		updated.Description = "updated " + account.AccountHome
		return updated, nil
	}
	// Generation starts a refresh but continues with the last observation.
	previous := cachedLimits(cfg)
	<-started
	cache := limitsCacheFor(cfg)
	_, pending := cache.lookup(cfg, true)
	if pending == nil {
		close(release)
		t.Fatal("missing background refresh")
	}
	defer func() {
		close(release)
		<-pending.done
		if pending.result.err != nil || pending.result.limits == nil || pending.result.limits.Description != "updated "+cfg.AccountHome || calls.Load() != 1 {
			t.Errorf("shared result = %+v, calls = %d", pending.result, calls.Load())
		}
	}()
	if previous.limits == nil || previous.limits.Description != initial.Description {
		t.Fatal("generation lost its cached report")
	}
	for _, force := range []bool{true, false, true} {
		if _, join := cache.lookup(cfg, force); join != pending {
			t.Fatal("started a second CLI command for the same account")
		}
	}
	other := cfg
	other.AccountHome = "/accounts/other"
	if result, _, err := CurrentLimits(other, true); err != nil || result == nil || result.Description != "updated "+other.AccountHome {
		t.Fatalf("other account did not refresh independently: %v, %v", result, err)
	}
}
