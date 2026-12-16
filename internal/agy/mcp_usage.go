package agy

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Keep the cursor on the parked turn across HTTP requests. Newer agy versions
// send cumulative turnUsage. Older versions only expose the compact transcript.
type mcpTurnUsage struct {
	live     *acpSink
	path     string
	before   int
	handoffs int
	reported agyUsage
}

func startMCPUsage(home, sid string, resumed bool) mcpTurnUsage {
	u := mcpTurnUsage{before: -1}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" || sid == "." || !filepath.IsLocal(sid) || filepath.Base(sid) != sid {
		return u
	}
	u.path = filepath.Join(StateDir(home), "brain", sid, ".system_generated", "logs", "transcript.jsonl")
	if resumed {
		// Record the restored session boundary before sending any new input.
		if snapshot, ok := u.snapshot(); ok {
			u.before = snapshot.lastStep
		} else {
			u.path = ""
		}
	}
	return u
}

type mcpUsageSnapshot struct {
	lastStep int
	calls    int
	usage    agyUsage
}

func (u *mcpTurnUsage) snapshot() (mcpUsageSnapshot, bool) {
	s := mcpUsageSnapshot{lastStep: -1}
	stat, err := os.Lstat(u.path)
	if err != nil || !stat.Mode().IsRegular() {
		return s, false
	}
	f, err := os.Open(u.path)
	if err != nil {
		return s, false
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 8192), 4<<20)
	var currentPrompt bool
	for scan.Scan() {
		// The compact transcript may be rewritten. Use step indices, never
		// byte offsets, and decode only the accounting fields and tool names.
		var row struct {
			Index                *int `json:"step_index"`
			Type, Source, Status string
			Input                int                     `json:"input_tokens"`
			Cache                int                     `json:"cache_read_tokens"`
			Output               int                     `json:"output_tokens"`
			Calls                []struct{ Name string } `json:"tool_calls"`
		}
		if json.Unmarshal(scan.Bytes(), &row) != nil || row.Index == nil || *row.Index <= s.lastStep {
			return s, false
		}
		s.lastStep = *row.Index
		if s.lastStep <= u.before {
			continue
		}
		if row.Type == "USER_INPUT" {
			// ACP prefix seeding may have generated earlier replies. The live
			// session/prompt owns only the generations after its user input.
			s.usage = agyUsage{}
			s.calls = 0
			currentPrompt = true
		}
		if !currentPrompt || row.Type != "PLANNER_RESPONSE" || row.Source != "MODEL" || row.Status != "DONE" {
			continue
		}
		if row.Input < 0 || row.Cache < 0 || row.Output < 0 {
			return s, false
		}
		s.usage.InputTokens += row.Input + row.Cache
		s.usage.CacheReadTokens += row.Cache
		s.usage.OutputTokens += row.Output
		for _, call := range row.Calls {
			if strings.HasPrefix(call.Name, "mcp_ide-tools_") {
				s.calls++
			}
		}
	}
	s.usage.TotalTokens = s.usage.InputTokens + s.usage.OutputTokens
	return s, scan.Err() == nil
}

func (u *mcpTurnUsage) atCall(ctx context.Context) agyUsage {
	u.handoffs++
	if u.live != nil {
		// agy sends usage before requesting permission for the tool. Multiple
		// calls from the same generation see the same cumulative snapshot.
		total := u.live.turnUsage.Load()
		if total == nil {
			return agyUsage{}
		}
		delta := remainingMCPUsage(*total, u.reported)
		delta.ThinkingTokens = total.ThinkingTokens - u.reported.ThinkingTokens
		u.reported = *total
		return delta
	}
	// On older versions the transcript write can race the MCP RPC. If the
	// file is unavailable, outstanding usage stays in the final ACP aggregate.
	if u.path == "" {
		return agyUsage{}
	}
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	tick := time.NewTicker(30 * time.Millisecond)
	defer tick.Stop()
	for {
		if snapshot, ok := u.snapshot(); ok && snapshot.calls >= u.handoffs {
			delta := remainingMCPUsage(snapshot.usage, u.reported)
			u.reported.InputTokens += delta.InputTokens
			u.reported.OutputTokens += delta.OutputTokens
			u.reported.CacheReadTokens += delta.CacheReadTokens
			return delta
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return agyUsage{}
		}
	}
}

func remainingMCPUsage(total, reported agyUsage) agyUsage {
	// Subtract cached and uncached input independently so an incomplete
	// snapshot cannot turn a cache read into a second uncached charge.
	cache := max(0, total.CacheReadTokens-reported.CacheReadTokens)
	uncached := max(0, (total.InputTokens-total.CacheReadTokens)-(reported.InputTokens-reported.CacheReadTokens))
	out := max(0, total.OutputTokens-reported.OutputTokens)
	return agyUsage{InputTokens: uncached + cache, CacheReadTokens: cache, OutputTokens: out, TotalTokens: uncached + cache + out}
}

func (u *mcpTurnUsage) finish(result *agyResult) {
	total := result.Usage
	if u.live != nil {
		// The last update may be the only complete count if the prompt
		// response omits usage or its reasoning breakdown.
		if latest := u.live.turnUsage.Load(); latest != nil && latest.TotalTokens >= total.TotalTokens {
			total = *latest
			result.unknownReasoning = false
		}
		result.Usage = remainingMCPUsage(total, u.reported)
		remaining := total.ThinkingTokens - u.reported.ThinkingTokens
		if !result.unknownReasoning && remaining >= 0 && remaining <= result.Usage.OutputTokens {
			result.Usage.ThinkingTokens = remaining
		} else {
			result.unknownReasoning = result.Usage.OutputTokens > 0
		}
		return
	}
	if u.handoffs == 0 {
		return
	}
	fromACP := total.TotalTokens > 0
	if fromACP && u.reported.OutputTokens == 0 && u.reported.InputTokens == 0 {
		return // Nothing was attributed earlier. Preserve the full ACP breakdown.
	}
	if !fromACP && u.path != "" {
		if snapshot, ok := u.snapshot(); ok {
			total = snapshot.usage
		}
	}
	result.Usage = remainingMCPUsage(total, u.reported)
	// agy's transcript includes reasoning in output tokens without breaking
	// out the subset. A turn-wide thinking count cannot be split retroactively.
	result.unknownReasoning = result.Usage.OutputTokens > 0 && (!fromACP || u.reported.OutputTokens > 0 && total.ThinkingTokens > 0)
	if fromACP && u.reported.OutputTokens == 0 {
		result.Usage.ThinkingTokens = total.ThinkingTokens
	}
}
