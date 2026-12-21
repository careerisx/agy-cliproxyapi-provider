// mcp-relay is installed as nc in the private PATH of one agy process.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/careerisx/agy-cliproxyapi-provider/internal/mcpgate"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "deny" {
		fmt.Println(`{"decision":"deny","reason":"Only the client can execute tools."}`)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "gate" {
		gate(os.Stdin, os.Stdout)
		return
	}
	conn := connect(5 * time.Second)
	if conn == nil {
		os.Exit(1)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Time{})
	go func() { _, _ = io.Copy(conn, os.Stdin); _ = conn.CloseWrite() }()
	_, _ = io.Copy(os.Stdout, conn)
}

func connect(timeout time.Duration) *net.TCPConn {
	address := os.Getenv("CPA_AGY_RELAY_MCP_ADDR")
	key := os.Getenv("CPA_AGY_RELAY_MCP_TOKEN")
	if key == "" || !strings.HasPrefix(address, "127.0.0.1:") {
		return nil
	}
	deadline := time.Now().Add(timeout)
	conn, err := net.DialTimeout("tcp4", address, timeout)
	if err != nil {
		return nil
	}
	_ = conn.SetDeadline(deadline)
	if _, err := fmt.Fprintln(conn, key); err != nil {
		conn.Close()
		return nil
	}
	return conn.(*net.TCPConn)
}

func gate(in io.Reader, out io.Writer) {
	// Never forward hook arguments, workspace paths, or user input to the bridge.
	var hook mcpgate.Hook
	allowed := false
	if json.NewDecoder(io.LimitReader(in, 16<<20)).Decode(&hook) == nil {
		allowed = strings.HasPrefix(hook.ToolCall.Name, mcpgate.Prefix)
		if hook.Valid() {
			reportHook(hook)
		}
	}
	decision := map[string]string{"decision": "allow"}
	if !allowed {
		decision["decision"] = "deny"
		decision["reason"] = "Use the matching client function from ide-tools. If none fits, explain what is missing. Do not retry this tool."
	}
	_ = json.NewEncoder(out).Encode(decision)
}

// Wait only for the local receipt, never for another tool or model. Reporting
// is optional and cannot change the permission decision.
func reportHook(hook mcpgate.Hook) {
	conn := connect(100 * time.Millisecond)
	if conn == nil {
		return
	}
	defer conn.Close()
	msg := map[string]any{"jsonrpc": "2.0", "method": mcpgate.Method, "id": 1, "params": hook}
	if json.NewEncoder(conn).Encode(msg) == nil {
		_ = json.NewDecoder(io.LimitReader(conn, 1024)).Decode(&struct{}{})
	}
}
