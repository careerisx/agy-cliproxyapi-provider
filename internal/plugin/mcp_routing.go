package plugin

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/careerisx/agy-cliproxyapi-provider/internal/agy"
)

const mcpRoutingHeader = "X-Agy-Relay-Mcp-Call"

func pickMCPAccount(id string, candidates []schedulerCandidate) (schedulerResponse, error) {
	owner, ok := agy.MCPResultOwner(strings.SplitN(id, ",", agy.MaxMCPBatchCalls+1))
	if !ok {
		return schedulerResponse{}, agy.NewError(agy.CodeRequestScoped, "native MCP tool call is no longer waiting", http.StatusConflict)
	}
	for _, c := range candidates {
		if c.ID == owner && strings.EqualFold(c.Provider, agy.ProviderID) {
			return schedulerResponse{Handled: true, AuthID: c.ID}, nil
		}
	}
	return schedulerResponse{}, agy.OwnerUnavailable()
}

// The host's scheduler has no body. Carry the outstanding native call through
// the interceptor so account rotation does not strand the second HTTP request.
func nativeResultID(body []byte) string {
	if !bytes.Contains(body, []byte(agy.MCPCallPrefix)) {
		return ""
	}
	var envelope struct {
		Input    json.RawMessage
		Messages []json.RawMessage
		Contents []struct {
			Parts []struct {
				FunctionResponse struct {
					ID     string
					CallID string `json:"call_id"`
				}
			}
		}
	}
	if json.Unmarshal(body, &envelope) != nil {
		return ""
	}
	messages := envelope.Messages
	if len(envelope.Input) > 0 {
		if json.Unmarshal(envelope.Input, &messages) != nil {
			return ""
		}
	}
	var ids []string
	if len(messages) == 0 && len(envelope.Contents) > 0 {
		for _, part := range envelope.Contents[len(envelope.Contents)-1].Parts {
			reply := part.FunctionResponse
			id := reply.ID
			if id == "" {
				id = reply.CallID
			}
			ids = append(ids, id)
		}
	} else {
		for i := len(messages) - 1; i >= 0; i-- {
			var m struct {
				Type, Role string
				CallID     string `json:"call_id"`
				ToolCallID string `json:"tool_call_id"`
				Content    json.RawMessage
			}
			if json.Unmarshal(messages[i], &m) != nil {
				break
			}
			switch {
			case m.Type == "function_call_output" || m.Type == "custom_tool_call_output" || m.Type == "tool_search_output":
				ids = append(ids, m.CallID)
			case m.Role == "tool":
				ids = append(ids, m.ToolCallID)
			case m.Role == "user" && i == len(messages)-1:
				var parts []struct {
					Type      string
					ToolUseID string `json:"tool_use_id"`
				}
				if json.Unmarshal(m.Content, &parts) != nil {
					return ""
				}
				for _, part := range parts {
					if part.Type != "tool_result" {
						return ""
					}
					ids = append(ids, part.ToolUseID)
				}
				return nativeRoutingValue(ids)
			default:
				return nativeRoutingValue(ids)
			}
		}
	}
	return nativeRoutingValue(ids)
}

// Only relay-generated hex identifiers can enter the internal header. Mixed
// or incomplete batches are rejected before delivery, never partly claimed.
func nativeRoutingValue(ids []string) string {
	if len(ids) == 0 || !slices.ContainsFunc(ids, validMCPCallID) {
		return ""
	}
	for _, id := range ids {
		if len(ids) > agy.MaxMCPBatchCalls || !validMCPCallID(id) {
			return agy.MCPCallPrefix + "invalid"
		}
	}
	return strings.Join(ids, ",")
}

func validMCPCallID(id string) bool {
	suffix, ok := strings.CutPrefix(id, agy.MCPCallPrefix)
	if !ok || len(suffix) != 32 {
		return false
	}
	_, err := hex.DecodeString(suffix)
	return err == nil
}
