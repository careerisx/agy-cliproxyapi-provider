// Package mcpgate defines the small, argument-free message shared between
// the pre-tool hook process and its local MCP bridge.
package mcpgate

const (
	Method     = "relay/gate"
	Prefix     = "mcp_ide-tools_"
	MaxIDBytes = 128
)

type Tool struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Hook struct {
	Step     int  `json:"stepIdx"`
	ToolCall Tool `json:"toolCall"`
}

func (h Hook) Valid() bool {
	return h.Step > 0 && len(h.ToolCall.ID) > 0 && len(h.ToolCall.ID) <= MaxIDBytes &&
		len(h.ToolCall.Name) > 0 && len(h.ToolCall.Name) <= 128
}
